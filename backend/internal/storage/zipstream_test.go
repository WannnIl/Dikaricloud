package storage

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestZipSlotLimit(t *testing.T) {
	var slots []func()
	for i := 0; i < 3; i++ {
		release, err := AcquireZipSlot(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		slots = append(slots, release)
	}
	if release, err := AcquireZipSlot(context.Background()); !errors.Is(err, ErrArchiveBusy) {
		if release != nil {
			release()
		}
		t.Fatalf("expected busy archive slots, got %v", err)
	}
	slots[0]()
	slots[0]()
	release, err := AcquireZipSlot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if len(zipStreamSlots) != 3 {
		t.Fatal("releasing a slot twice affected another download")
	}
}

type deadlineRecorder struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
}

func (r *deadlineRecorder) SetWriteDeadline(deadline time.Time) error {
	r.deadlines = append(r.deadlines, deadline)
	return nil
}

func TestStreamZipRenewsAndClearsWriteDeadline(t *testing.T) {
	data := bytes.Repeat([]byte("test"), 128*1024)
	path := filepath.Join(t.TempDir(), "video.mp4")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	start := time.Now()
	if err := StreamZip(context.Background(), w, []ZipEntry{{Open: func() (*os.File, error) { return os.Open(path) }, ArchiveName: "video.mp4"}}); err != nil {
		t.Fatal(err)
	}
	d := w.deadlines
	if len(d) < 5 || !d[len(d)-1].IsZero() {
		t.Fatal("expected renewed per-chunk deadlines followed by a cleared deadline")
	}
	for _, deadline := range d[:len(d)-1] {
		if deadline.Before(start.Add(zipChunkWriteTimeout)) {
			t.Fatal("premature write deadline")
		}
	}
	z, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil || len(z.File) != 1 {
		t.Fatalf("invalid archive: %v", err)
	}
	f, err := z.File[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	got, err := io.ReadAll(f)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("archive contents changed: %v", err)
	}
}
