package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"dikaricloud/backend/internal/pkg/streamblock"
)

func TestMirrorTracksWritesWithPreservedModificationTime(t *testing.T) {
	d, err := openDisk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	const name = "backup.txt"
	write := func(contents string) {
		t.Helper()
		if err := d.r.WriteFile(name, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	info := func() os.FileInfo {
		t.Helper()
		i, err := d.r.Lstat(name)
		if err != nil {
			t.Fatal(err)
		}
		return i
	}
	write("aaaa")
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	c, err := newClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	n := node{ID: "test", SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("aaaa"))), SizeBytes: 4}
	old, err := syncFile(context.Background(), c, d, name, name, "", info(), n, record{})
	if err != nil {
		t.Fatal(err)
	}
	original := info().ModTime()
	write("bbbb")
	if err := d.r.Chtimes(name, original, original); err != nil {
		t.Fatal(err)
	}
	if !info().ModTime().Equal(original) {
		t.Fatal("test did not preserve the modification time")
	}
	n.SHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte("cccc")))
	if _, err := syncFile(context.Background(), c, d, name, name, "", info(), n, old); !errors.Is(err, errConflict) {
		t.Fatalf("both revisions changed, want conflict that preserves the local file, got %v", err)
	}
}

func TestMirrorOnlyStopsForAuthorizationOrMissingRoot(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"item disappears", &apiError{status: 404}, false},
		{"item access changes", &apiError{status: 403}, false},
		{"session revoked", &apiError{status: 401}, true},
		{"root disappears", fmt.Errorf("%w: %w", errMirrorInventory, &apiError{status: 404}), true},
		{"root forbidden", fmt.Errorf("%w: %w", errMirrorInventory, &apiError{status: 403}), true},
		{"restart", fmt.Errorf("%w: %w", errMirrorInventory, &apiError{status: 503}), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if mirrorSyncTerminal(tc.err) != tc.want {
				t.Fatalf("wrong terminal status for %v", tc.err)
			}
		})
	}
}

func TestBlockFetchTimesOutWaitingForIndex(t *testing.T) {
	hash := fmt.Sprintf("%064x", 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(streamblock.Size+sha256.Size))
		w.Header().Set("ETag", strconv.Quote(hash))
		w.Header().Set("X-Dikaricloud-Indexing", "1")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	c, err := newClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s := streamCatalog{client: c}
	supported, err := s.readBlocks(ctx, record{ID: "legacy", Hash: hash, Size: streamblock.Size}, 0, 1, 200*time.Millisecond, func(int64, []byte) error {
		t.Error("unverified block was delivered")
		return nil
	})
	if !supported || !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
		t.Fatalf("waiting for index should time out before parent: supported=%v err=%v parent=%v", supported, err, ctx.Err())
	}
}
