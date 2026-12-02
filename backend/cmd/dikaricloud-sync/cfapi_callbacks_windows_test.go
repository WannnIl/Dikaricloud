package main

import (
	"bytes"
	"context"
	"errors"
	"math"
	"slices"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestCloudFilesCallbackABI(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("the provider requires 64-bit Windows")
	}
	var info cfCallbackInfo
	var param cfFetchParams
	var data cfData
	var op cfOperation
	for _, field := range []struct {
		name      string
		got, want uintptr
	}{
		{"CF_CALLBACK_INFO", unsafe.Sizeof(info), 152},
		{"FileIdentity", unsafe.Offsetof(info.Identity), 88},
		{"NormalizedPath", unsafe.Offsetof(info.Path), 104},
		{"TransferKey", unsafe.Offsetof(info.Transfer), 112},
		{"RequestKey", unsafe.Offsetof(info.Request), 144},
		{"RequiredFileOffset/Cancel.FileOffset", unsafe.Offsetof(param.Offset), 16},
		{"RequiredLength/Cancel.Length", unsafe.Offsetof(param.Length), 24},
		{"CF_OPERATION_INFO", unsafe.Sizeof(op), 48},
		{"Operation.RequestKey", unsafe.Offsetof(op.Request), 40},
		{"TransferData.ParamSize", unsafe.Sizeof(data), 40},
		{"CompletionStatus", unsafe.Offsetof(data.Status), 12},
		{"Buffer", unsafe.Offsetof(data.Buffer), 16},
		{"Offset", unsafe.Offsetof(data.Offset), 24},
		{"CALLBACK_REGISTRATION", unsafe.Sizeof(cfRegistration{}), 16},
		{"PLACEHOLDER_CREATE_INFO", unsafe.Sizeof(cfFile{}), 88},
	} {
		if field.got != field.want {
			t.Errorf("%s = %d, want %d", field.name, field.got, field.want)
		}
	}
	info.Size = uint32(unsafe.Offsetof(info.Request))
	info.Request = 123
	if op, ok := callbackOperation(&info); !ok || op.Request != 0 {
		t.Fatal("read a trailing request key outside the reported structure")
	}
	if span, ok := callbackRange(math.MaxInt64-8191, 8192, math.MaxInt64); !ok || span.end != math.MaxInt64 {
		t.Fatal("final allocation unit did not safely clamp to EOF")
	}
}

func TestCloudFetchRetainsIdentityAndCancelsOnlyOutstandingRanges(t *testing.T) {
	const page = 4096
	const size = 3*page - 37
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	gate := make(chan struct{})
	received := make(chan []byte, 1)
	c := &cloudConnection{ctx: ctx, token: uintptr(cloudToken.Add(1)), requests: make(map[*cloudRequest]struct{})}
	c.fetch = func(ctx context.Context, id []byte, off, length int64, emit func(int64, []byte) error) error {
		<-gate
		received <- id
		if off != 0 || length != size {
			t.Errorf("fetch asked for %d + %d", off, length)
		}
		<-ctx.Done()
		return ctx.Err()
	}
	cloudClients.Store(c.token, c)
	defer cloudClients.Delete(c.token)
	id := []byte("revision A")
	info := cfCallbackInfo{Context: c.token, FileSize: size, Identity: &id[0], IdentityLength: uint32(len(id)), Transfer: 11, Request: 7}
	info.Size = uint32(unsafe.Sizeof(info))
	params := cfFetchParams{Length: -1}
	params.Size = uint32(unsafe.Sizeof(params))
	cloudFetchCallback(&info, &params)
	c.mu.Lock()
	var req *cloudRequest
	for r := range c.requests {
		req = r
	}
	c.mu.Unlock()
	id[len(id)-1] = 'B'
	close(gate)
	if req == nil {
		t.Fatal("fetch did not register a worker")
	}
	defer func() {
		req.discard(cloudRange{0, size})
		req.cancel(context.Canceled)
		c.wg.Wait()
	}()
	select {
	case got := <-received:
		if !bytes.Equal(got, []byte("revision A")) {
			t.Fatalf("worker retained Windows-owned identity: %q", got)
		}
	case <-ctx.Done():
		t.Fatal("worker did not start")
	}
	info.Request++
	cloudCancelCallback(&info, &params)
	if !slices.Equal(req.outstanding(), []cloudRange{{0, size}}) {
		t.Fatal("cancel for a different request discarded a needed range")
	}
	info.Request--
	params.Offset, params.Length = page, page
	cloudCancelCallback(&info, &params)
	if !slices.Equal(req.outstanding(), []cloudRange{{0, page}, {2 * page, size}}) {
		t.Fatal("partial cancellation discarded the wrong bytes")
	}
	params.Offset = 0
	cloudCancelCallback(&info, &params)
	params.Offset, params.Length = 2*page, -1
	cloudCancelCallback(&info, &params)
	done := make(chan struct{})
	go func() { c.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("full cancellation left the fetch running")
	}
}

func TestCloudDownloadHeartbeat(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(context.Canceled)
	ticks := make(chan time.Time, 1)
	reports := make(chan [2]int64, 1)
	p := cloudDownloadProgress{total: 100}
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		p.monitor(ctx, ticks, func(total, done int64) { reports <- [2]int64{total, done} }, cancel)
	}()
	report := func(now time.Time, done int64) {
		t.Helper()
		ticks <- now
		select {
		case got := <-reports:
			if got != [2]int64{100, done} {
				t.Fatalf("reported total/completed %v", got)
			}
		case <-time.After(time.Second):
			t.Fatal("missing CFAPI heartbeat")
		}
	}
	report(time.Now().Add(3*time.Minute), 0) // Queued behind another download.
	p.update(0, 100)
	p.update(60, 100)
	report(time.Now().Add(20*time.Second), 60)
	ticks <- time.Now().Add(3 * time.Minute)
	select {
	case <-exited:
		if !errors.Is(context.Cause(ctx), context.DeadlineExceeded) {
			t.Fatal("stalled connection did not get a timeout")
		}
	case <-time.After(time.Second):
		t.Fatal("monitor did not stop the stalled download")
	}
}

func TestCloudFetchFailureStatus(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want windows.NTStatus
	}{
		{context.Canceled, windows.STATUS_CLOUD_FILE_REQUEST_CANCELED},
		{context.DeadlineExceeded, windows.STATUS_CLOUD_FILE_REQUEST_TIMEOUT},
		{&apiError{status: 401}, windows.STATUS_CLOUD_FILE_AUTHENTICATION_FAILED},
		{&apiError{status: 403}, windows.STATUS_CLOUD_FILE_ACCESS_DENIED},
		{&apiError{status: 503}, windows.STATUS_CLOUD_FILE_NETWORK_UNAVAILABLE},
		{errors.New("integrity check failed"), windows.STATUS_CLOUD_FILE_UNSUCCESSFUL},
		{nil, windows.STATUS_CLOUD_FILE_UNSUCCESSFUL},
	} {
		if got := cloudFetchStatus(tc.err); got != tc.want {
			t.Errorf("%v returned %#x, want %#x", tc.err, got, tc.want)
		}
	}
}
