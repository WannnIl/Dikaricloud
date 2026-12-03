package main

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"testing/fstest"
	"time"
)

type denyReadDir struct {
	fstest.MapFS
	path string
}

func (d denyReadDir) ReadDir(name string) ([]fs.DirEntry, error) {
	if name == d.path {
		return nil, fs.ErrPermission
	}
	return d.MapFS.ReadDir(name)
}

func TestUnreadableSubtreeProtectsContentsAndContinuesSiblings(t *testing.T) {
	root := denyReadDir{fstest.MapFS{"A/locked/data": {}, "Z/ok": {}}, "A/locked"}
	gaps := scanGaps{paths: map[string]bool{}}
	items, err := scanMirrorFiles(root, &gaps)
	if err != nil || !errors.Is(gaps.first, fs.ErrPermission) || !gaps.paths[root.path] || items["Z/ok"] == nil {
		t.Fatalf("scan=%v gaps=%v error=%v", items, gaps, err)
	}
	tracked := map[string]record{"A/locked/data": {ID: "hidden"}}
	remote := map[string]node{"A/locked/data": {ID: "hidden"}, "Z/ok": {ID: "ok"}}
	blocked, guarded, _ := streamNameConflicts(remote, items, tracked, nil, gaps.paths)
	if !blocked["A/locked/data"] || !guarded["A"] || blocked["Z/ok"] {
		t.Fatalf("blocked=%v guarded=%v", blocked, guarded)
	}
	root.path = "."
	if _, err := scanMirrorFiles(root, &gaps); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("unreadable root must abort: %v", err)
	}
}

func TestMirrorCancelsStalledBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "8")
		w.Write([]byte("xx"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	c, err := newClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	d, err := openDisk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	err = c.downloadWithIdleTimeout(ctx, d, "stalled", node{ID: "fixture", SizeBytes: 8}, "", 200*time.Millisecond)
	if err == nil || ctx.Err() != nil {
		t.Fatalf("idle transfer did not stop independently: %v (parent %v)", err, ctx.Err())
	}
	if _, err := d.r.Lstat("stalled"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("incomplete transfer published: %v", err)
	}
}
