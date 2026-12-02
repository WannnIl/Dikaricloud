package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Layouts follow the Windows SDK cfapi.h x64 ABI. Windows owns callback
// arguments until the callback returns; workers copy identity bytes and keys.
var cloudDLL = windows.NewLazySystemDLL("cldapi.dll")
var (
	cfConnect    = cloudDLL.NewProc("CfConnectSyncRoot")
	cfDisconnect = cloudDLL.NewProc("CfDisconnectSyncRoot")
	cfExecute    = cloudDLL.NewProc("CfExecute")
	cfReport     = cloudDLL.NewProc("CfReportProviderProgress")
	cfCreate     = cloudDLL.NewProc("CfCreatePlaceholders")
	cfOpen       = cloudDLL.NewProc("CfOpenFileWithOplock")
	cfClose      = cloudDLL.NewProc("CfCloseHandle")
	cfGetState   = cloudDLL.NewProc("CfGetPlaceholderStateFromAttributeTag")
	cfGetInfo    = cloudDLL.NewProc("CfGetPlaceholderInfo")
	cfUpdate     = cloudDLL.NewProc("CfUpdatePlaceholder")
	cfConvert    = cloudDLL.NewProc("CfConvertToPlaceholder")
	cfPin        = cloudDLL.NewProc("CfSetPinState")
	cfHydrate    = cloudDLL.NewProc("CfHydratePlaceholder")
	cfDehydrate  = cloudDLL.NewProc("CfDehydratePlaceholder")
	cfRevert     = cloudDLL.NewProc("CfRevertPlaceholder")
)

//go:uintptrescapes
func cloudCall(p *windows.LazyProc, args ...uintptr) error {
	if e := p.Find(); e != nil {
		return e
	}
	r, _, _ := p.Call(args...)
	if int32(r) >= 0 {
		return nil
	}
	if uint32(r)>>16 == 0x8007 {
		return fmt.Errorf("%s: %w", p.Name, windows.Errno(r&65535))
	}
	return fmt.Errorf("%s: HRESULT 0x%08x", p.Name, uint32(r))
}

type cfCallbackInfo struct {
	Size                  uint32
	Connection            int64
	Context               uintptr
	VolumeGUID, VolumeDOS *uint16
	Serial                uint32
	RootID                int64
	RootIdentity          uintptr
	RootIdentityLength    uint32
	FileID, FileSize      int64
	Identity              *byte
	IdentityLength        uint32
	Path                  *uint16
	Transfer              int64
	Priority              uint8
	Correlation           uintptr
	Process               *cfMutationProcessInfo
	Request               int64
}
type cfFetchParams struct {
	Size, Padding, Flags, Reserved uint32
	Offset, Length                 int64
}
type cfOperation struct {
	Size, Type           uint32
	Connection, Transfer int64
	Correlation, Status  uintptr
	Request              int64
}
type cfData struct {
	Size, Padding, Flags uint32
	Status               windows.NTStatus
	Buffer               *byte
	Offset, Length       int64
}
type cloudRange struct{ start, end int64 }

// Both FETCH_DATA and CANCEL_FETCH_DATA can specify CF_EOF or a final
// allocation unit extending past the logical file size.
func callbackRange(offset, length, size int64) (cloudRange, bool) {
	if offset < 0 || offset >= size || (length <= 0 && length != -1) {
		return cloudRange{}, false
	}
	if length == -1 || length > size-offset {
		length = size - offset
	}
	return cloudRange{offset, offset + length}, true
}

type cloudRequest struct {
	op      cfOperation
	cancel  context.CancelCauseFunc
	mu      sync.Mutex
	pending []cloudRange
}

// All published slices are immutable. A worker can issue native calls from a
// snapshot without holding a Go mutex across a call into the filter.
func (r *cloudRequest) outstanding() []cloudRange {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.pending
}

func (r *cloudRequest) discard(span cloudRange) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	var next []cloudRange
	for _, part := range r.pending {
		if span.end <= part.start || span.start >= part.end {
			next = append(next, part)
			continue
		}
		if part.start < span.start {
			next = append(next, cloudRange{part.start, span.start})
		}
		if part.end > span.end {
			next = append(next, cloudRange{span.end, part.end})
		}
	}
	r.pending = next
	return len(next) == 0
}

type fetchCloudBytes func(context.Context, []byte, int64, int64, func(int64, []byte) error) error
type cloudConnection struct {
	ctx      context.Context
	cancel   context.CancelFunc
	key      int64
	token    uintptr
	fetch    fetchCloudBytes
	mu       sync.Mutex
	requests map[*cloudRequest]struct{}
	wg       sync.WaitGroup
}

var cloudClients sync.Map
var cloudToken atomic.Uint64

type cfRegistration struct {
	Kind     uint32
	Callback uintptr
}

var cfCallbacks = [...]cfRegistration{
	{0, windows.NewCallback(cloudFetchCallback)},
	{2, windows.NewCallback(cloudCancelCallback)},
	{10, windows.NewCallback(cloudDeletedCallback)},
	{12, windows.NewCallback(cloudRenamedCallback)},
	{0xffffffff, 0},
}

func startCloud(ctx context.Context, root string, fetch fetchCloudBytes) (*cloudConnection, error) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		return nil, errors.New("Files On-Demand memerlukan klien 64-bit")
	}
	p, e := windows.UTF16PtrFromString(root)
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithCancel(ctx)
	c := &cloudConnection{ctx: ctx, cancel: cancel, token: uintptr(cloudToken.Add(1)), fetch: fetch, requests: make(map[*cloudRequest]struct{})}
	cloudClients.Store(c.token, c)
	const requireProcessInfo = 2
	const requireFullFilePath = 4
	if e = cloudCall(cfConnect, uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&cfCallbacks[0])), c.token, requireProcessInfo|requireFullFilePath, uintptr(unsafe.Pointer(&c.key))); e != nil {
		cloudClients.Delete(c.token)
		cancel()
		return nil, e
	}
	return c, nil
}
func (c *cloudConnection) close() error {
	c.mu.Lock()
	c.cancel()
	c.mu.Unlock()
	c.wg.Wait()
	e := cloudCall(cfDisconnect, uintptr(c.key))
	cloudClients.Delete(c.token)
	return e
}

type cloudProgressKey struct{}

func cloudProgress(ctx context.Context, done, total int64) {
	if fn, ok := ctx.Value(cloudProgressKey{}).(func(int64, int64)); ok {
		fn(done, total)
	}
}
func (op *cfOperation) transfer(offset, length int64, data []byte, status windows.NTStatus) error {
	p := cfData{Offset: offset, Length: length, Status: status, Buffer: unsafe.SliceData(data)}
	p.Size = uint32(unsafe.Sizeof(p))
	e := cloudCall(cfExecute, uintptr(unsafe.Pointer(op)), uintptr(unsafe.Pointer(&p)))
	runtime.KeepAlive(data)
	return e
}

// RequestKey is a trailing field and may be absent on older platforms.
func callbackOperation(i *cfCallbackInfo) (cfOperation, bool) {
	var op cfOperation
	if i == nil || uintptr(i.Size) < unsafe.Offsetof(i.Transfer)+unsafe.Sizeof(i.Transfer) {
		return op, false
	}
	op.Connection = i.Connection
	op.Transfer = i.Transfer
	op.Size = uint32(unsafe.Sizeof(op))
	if uintptr(i.Size) >= unsafe.Offsetof(i.Request)+unsafe.Sizeof(i.Request) {
		op.Request = i.Request
	}
	return op, true
}

func cloudFetchCallback(i *cfCallbackInfo, p *cfFetchParams) uintptr {
	op, ok := callbackOperation(i)
	if !ok || p == nil || uintptr(p.Size) < unsafe.Sizeof(*p) {
		return 0
	}
	size := i.FileSize
	span, ok := callbackRange(p.Offset, p.Length, size)
	if !ok {
		return 0
	}
	entry, ok := cloudClients.Load(i.Context)
	if !ok {
		_ = op.transfer(span.start, span.end-span.start, nil, windows.STATUS_CLOUD_FILE_PROVIDER_NOT_RUNNING)
		return 0
	}
	if i.IdentityLength == 0 || i.IdentityLength > 4096 || i.Identity == nil {
		_ = op.transfer(span.start, span.end-span.start, nil, windows.STATUS_CLOUD_FILE_INVALID_REQUEST)
		return 0
	}
	c := entry.(*cloudConnection)
	id := bytes.Clone(unsafe.Slice(i.Identity, i.IdentityLength))
	ctx, cancel := context.WithCancelCause(c.ctx)
	req := &cloudRequest{op: op, cancel: cancel, pending: []cloudRange{span}}
	c.mu.Lock()
	if c.ctx.Err() != nil {
		c.mu.Unlock()
		cancel(context.Canceled)
		_ = op.transfer(span.start, span.end-span.start, nil, windows.STATUS_CLOUD_FILE_PROVIDER_NOT_RUNNING)
		return 0
	}
	c.requests[req] = struct{}{}
	c.wg.Add(1)
	c.mu.Unlock()
	go c.serveFetch(ctx, req, id, span, size)
	return 0
}

type cloudDownloadProgress struct {
	mu          sync.Mutex
	done, total int64
	last        time.Time
}

func (p *cloudDownloadProgress) update(done, total int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if total > 0 && done >= 0 && done <= total && (p.last.IsZero() || done > p.done) {
		p.done, p.total, p.last = done, total, time.Now()
	}
}

func (p *cloudDownloadProgress) monitor(ctx context.Context, ticks <-chan time.Time, report func(int64, int64), cancel context.CancelCauseFunc) {
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticks:
			p.mu.Lock()
			done, total, last := p.done, p.total, p.last
			p.mu.Unlock()
			// Queued requests need a heartbeat as well. Start measuring network
			// inactivity only when verification has begun reading the revision.
			if !last.IsZero() && now.Sub(last) >= 2*time.Minute {
				cancel(context.DeadlineExceeded)
				return
			}
			report(total, done)
		}
	}
}

func (c *cloudConnection) serveFetch(ctx context.Context, req *cloudRequest, id []byte, span cloudRange, size int64) {
	defer c.wg.Done()
	defer func() {
		c.mu.Lock()
		delete(c.requests, req)
		c.mu.Unlock()
	}()
	progress := cloudDownloadProgress{total: size}
	ctx = context.WithValue(ctx, cloudProgressKey{}, progress.update)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		progress.monitor(ctx, ticker.C, func(total, done int64) {
			_ = cloudCall(cfReport, uintptr(req.op.Connection), uintptr(req.op.Transfer), uintptr(total), uintptr(done))
		}, req.cancel)
	}()
	defer func() {
		req.cancel(context.Canceled)
		<-finished
	}()
	next := span.start
	err := c.fetch(ctx, id, span.start, span.end-span.start, func(offset int64, b []byte) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if offset != next || len(b) == 0 || int64(len(b)) > span.end-offset {
			return errors.New("invalid provider range")
		}
		end := offset + int64(len(b))
		for _, part := range req.outstanding() {
			start, stop := max(part.start, offset), min(part.end, end)
			if start < stop {
				if err := req.op.transfer(start, stop-start, b[start-offset:stop-offset], 0); err != nil {
					return err
				}
				req.discard(cloudRange{start, stop})
				progress.mu.Lock()
				progress.last = time.Now()
				progress.mu.Unlock()
			}
		}
		next = end
		return nil
	})
	if cause := context.Cause(ctx); cause != nil {
		err = cause
	}
	for _, part := range req.outstanding() {
		_ = req.op.transfer(part.start, part.end-part.start, nil, cloudFetchStatus(err))
	}
}

func cloudFetchStatus(err error) windows.NTStatus {
	var api *apiError
	var network net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return windows.STATUS_CLOUD_FILE_REQUEST_TIMEOUT
	case errors.Is(err, context.Canceled):
		return windows.STATUS_CLOUD_FILE_REQUEST_CANCELED
	case errors.As(err, &api):
		switch api.status {
		case 401:
			return windows.STATUS_CLOUD_FILE_AUTHENTICATION_FAILED
		case 403:
			return windows.STATUS_CLOUD_FILE_ACCESS_DENIED
		case 429, 502, 503, 504:
			return windows.STATUS_CLOUD_FILE_NETWORK_UNAVAILABLE
		}
	case errors.As(err, &network):
		if network.Timeout() {
			return windows.STATUS_CLOUD_FILE_REQUEST_TIMEOUT
		}
		return windows.STATUS_CLOUD_FILE_NETWORK_UNAVAILABLE
	}
	return windows.STATUS_CLOUD_FILE_UNSUCCESSFUL
}

func cloudCancelCallback(i *cfCallbackInfo, p *cfFetchParams) uintptr {
	op, ok := callbackOperation(i)
	if !ok || p == nil || uintptr(p.Size) < unsafe.Sizeof(*p) {
		return 0
	}
	span, valid := callbackRange(p.Offset, p.Length, i.FileSize)
	if !valid {
		return 0
	}
	// Keep boundary pages if the cancellation covers only part of them.
	// TRANSFER_DATA requires aligned ranges except for the tail at EOF.
	if rem := span.start % 4096; rem != 0 {
		gap := 4096 - rem
		if gap >= span.end-span.start {
			return 0
		}
		span.start += gap
	}
	if span.end != i.FileSize {
		span.end -= span.end % 4096
	}
	if v, ok := cloudClients.Load(i.Context); ok && span.start < span.end {
		c := v.(*cloudConnection)
		c.mu.Lock()
		for req := range c.requests {
			if req.op.Transfer == op.Transfer && req.op.Request == op.Request && req.discard(span) {
				req.cancel(context.Canceled)
			}
		}
		c.mu.Unlock()
	}
	return 0
}

type cfMetadata struct {
	Created, Access, Write, Change int64
	Attr, Pad                      uint32
	Size                           int64
}
type cfFile struct {
	Name               *uint16
	Meta               cfMetadata
	Identity           *byte
	Len, Flags, Result uint32
	USN                int64
}

func createCloudPlaceholder(abs string, folder bool, size int64, id []byte) error {
	dir, err := windows.UTF16PtrFromString(filepath.Dir(abs))
	if err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(filepath.Base(abs))
	if err != nil {
		return err
	}
	stamp := time.Now().UnixNano()
	ft := windows.NsecToFiletime(stamp)
	t := int64(uint64(ft.HighDateTime)<<32 | uint64(ft.LowDateTime))
	info := cfFile{Name: name, Meta: cfMetadata{Created: t, Access: t, Write: t, Change: t, Attr: windows.FILE_ATTRIBUTE_NORMAL, Size: size}, Identity: unsafe.SliceData(id), Len: uint32(len(id)), Flags: 2}
	if folder {
		info.Meta.Attr = windows.FILE_ATTRIBUTE_DIRECTORY
		info.Flags |= 1
	}
	var n uint32
	err = cloudCall(cfCreate, uintptr(unsafe.Pointer(dir)), uintptr(unsafe.Pointer(&info)), 1, 1, uintptr(unsafe.Pointer(&n)))
	runtime.KeepAlive(id)
	if err != nil {
		return err
	}
	if int32(info.Result) < 0 || n != 1 {
		return fmt.Errorf("create placeholder %#x", info.Result)
	}
	return nil
}

type cloudFileState struct {
	Placeholder, InSync, Pinned, Unpinned, Partial bool
	OnDisk                                         int64
	Identity                                       []byte
}

func inspectCloudFile(abs string) (cloudFileState, error) {
	var s cloudFileState
	p, e := windows.UTF16PtrFromString(abs)
	if e != nil {
		return s, e
	}
	h, e := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES, 7, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return s, e
	}
	defer windows.CloseHandle(h)
	return inspectCloudHandle(h)
}
func inspectCloudHandle(h windows.Handle) (cloudFileState, error) {
	var s cloudFileState
	var e error
	var tag [2]uint32
	if e = windows.GetFileInformationByHandleEx(h, windows.FileAttributeTagInfo, (*byte)(unsafe.Pointer(&tag)), 8); e != nil {
		return s, e
	}
	if e = cfGetState.Find(); e != nil {
		return s, e
	}
	rawFlags, _, _ := cfGetState.Call(uintptr(tag[0]), uintptr(tag[1]))
	flags := uint32(rawFlags)
	if flags&1 == 0 || flags == 0xffffffff {
		return s, nil
	}
	var buf struct {
		Disk, Valid, Modified, Props int64
		Pin, Sync                    uint32
		File, Root                   int64
		Len                          uint32
		ID                           [4096]byte
	}
	var n uint32
	e = cloudCall(cfGetInfo, uintptr(h), 1, uintptr(unsafe.Pointer(&buf)), unsafe.Sizeof(buf), uintptr(unsafe.Pointer(&n)))
	if e != nil {
		return s, e
	}
	if buf.Len > uint32(len(buf.ID)) || uint64(unsafe.Offsetof(buf.ID))+uint64(buf.Len) > uint64(n) {
		return s, errors.New("identitas placeholder tidak lengkap")
	}
	return cloudFileState{true, buf.Sync == 1, buf.Pin == 1, buf.Pin == 2, flags&0x10 != 0, buf.Disk, bytes.Clone(buf.ID[:buf.Len])}, nil
}
func withCloud(abs string, flags uintptr, f func(uintptr) error) error {
	p, err := windows.UTF16PtrFromString(abs)
	if err != nil {
		return err
	}
	var h uintptr
	for attempt := 0; ; attempt++ {
		err = cloudCall(cfOpen, uintptr(unsafe.Pointer(p)), flags, uintptr(unsafe.Pointer(&h)))
		if err == nil {
			break
		}
		if attempt >= 4 || !errors.Is(err, windows.ERROR_CANNOT_BREAK_OPLOCK) {
			return err
		}
		time.Sleep(time.Duration(1<<attempt) * 40 * time.Millisecond)
	}
	defer cfClose.Call(h)
	return f(h)
}
func setCloudPin(abs string, pin bool) error {
	mode := uintptr(2)
	if pin {
		mode = 1
	}
	return withCloud(abs, 2, func(h uintptr) error { return cloudCall(cfPin, h, mode, 0, 0) })
}
func hydrateCloudFile(abs string) error {
	return withCloud(abs, 0, func(h uintptr) error { return cloudCall(cfHydrate, h, 0, ^uintptr(0), 0, 0) })
}
func dehydrateCloudFile(abs string) error {
	return withCloud(abs, 3, func(h uintptr) error { return cloudCall(cfDehydrate, h, 0, ^uintptr(0), 0, 0) })
}
func convertCloudFile(abs string, id []byte) error {
	return withCloud(abs, 3, func(h uintptr) error {
		return cloudCall(cfConvert, h, uintptr(unsafe.Pointer(unsafe.SliceData(id))), uintptr(len(id)), 1, 0, 0)
	})
}
func updateCloudPlaceholder(abs string, size int64, id []byte, dehydrate bool) error {
	flags := uintptr(2)
	if dehydrate {
		flags |= 5
	}
	meta := cfMetadata{Size: size}
	return withCloud(abs, 3, func(h uintptr) error {
		return cloudCall(cfUpdate, h, uintptr(unsafe.Pointer(&meta)), uintptr(unsafe.Pointer(unsafe.SliceData(id))), uintptr(len(id)), 0, 0, flags, 0, 0)
	})
}

func acknowledgeStreamUpload(h windows.Handle, id []byte, placeholder bool) error {
	var err error
	if placeholder {
		err = cloudCall(cfUpdate, uintptr(h), 0, uintptr(unsafe.Pointer(unsafe.SliceData(id))), uintptr(len(id)), 0, 0, 2, 0, 0)
	} else {
		err = cloudCall(cfConvert, uintptr(h), uintptr(unsafe.Pointer(unsafe.SliceData(id))), uintptr(len(id)), 1, 0, 0)
	}
	runtime.KeepAlive(id)
	return err
}

// Hold the actual leaf handle while checking its identity and requesting removal.
// A non-empty directory or a concurrently open writer remains intact.
func removeRetiredPlaceholder(abs string, expected record) error {
	p, e := windows.UTF16PtrFromString(abs)
	if e != nil {
		return e
	}
	h, e := windows.CreateFile(p, windows.DELETE|windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if e != nil {
		return e
	}
	defer windows.CloseHandle(h)
	state, e := inspectCloudHandle(h)
	if e != nil {
		return e
	}
	if !state.Placeholder || (!expected.Folder && !state.InSync) || !bytes.Equal(state.Identity, streamID(expected)) {
		return errConflict
	}
	remove := byte(1)
	return windows.SetFileInformationByHandle(h, windows.FileDispositionInfo, &remove, 1)
}
