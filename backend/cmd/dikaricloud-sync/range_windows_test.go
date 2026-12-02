package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"dikaricloud/backend/internal/pkg/streamblock"
	"golang.org/x/sys/windows"
)

func TestExplorerSeekWithConflictingSiblings(t *testing.T) {
	if os.Getenv("DIKARI_TEST_CLOUD_FILES") != "1" {
		t.Skip("requires Windows Cloud Files")
	}
	const size = 64 << 20
	block := bytes.Repeat([]byte{0x72}, streamblock.Size)
	digest := sha256.Sum256(block)
	whole := sha256.New()
	for i := 0; i < size/len(block); i++ {
		whole.Write(block)
	}
	version := fmt.Sprintf("%x", whole.Sum(nil))
	var transmitted, fullDownloads atomic.Int64
	const localContents = "laporan dari perangkat"
	localNode := node{ID: "local", Type: "FILE", RelPath: "laporan.txt", SizeBytes: int64(len(localContents)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(localContents)))}
	var repaired, corrupt, uploaded, chunkOK atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/nodes/sync-manifest":
			items := []node{{ID: "video", Type: "FILE", RelPath: "large.bin", SizeBytes: size, SHA256: version}, {ID: "one", Type: "FOLDER", RelPath: "Foto"}}
			if uploaded.Load() {
				items = append(items, localNode)
			}
			if !repaired.Load() {
				items = append(items, node{ID: "two", Type: "FOLDER", RelPath: "foto"}, node{ID: "child", Type: "FILE", RelPath: "foto/child", SizeBytes: size, SHA256: version}, node{ID: "invalid", Type: "FILE", RelPath: "COM1.txt", SizeBytes: size, SHA256: version})
			}
			json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"items": items}})
		case "/api/v1/uploads/init":
			json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"uploadId": "fixture-upload", "chunkSize": 4194304, "totalChunks": 1}})
		case "/api/v1/uploads/fixture-upload/chunks/0":
			b, err := io.ReadAll(io.LimitReader(r.Body, 1024))
			chunkOK.Store(err == nil && string(b) == localContents)
		case "/api/v1/uploads/fixture-upload/sync-complete":
			var in struct{ ExpectedPath, SHA256 string }
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil || !chunkOK.Load() || in.ExpectedPath != localNode.RelPath || in.SHA256 != localNode.SHA256 {
				http.Error(w, "incorrect upload", 400)
				return
			}
			uploaded.Store(true)
			json.NewEncoder(w).Encode(map[string]any{"data": localNode})
		case "/api/v1/nodes/video/sync-blocks":
			count, err := strconv.Atoi(r.URL.Query().Get("count"))
			if err != nil || count < 1 || count > 16 {
				http.Error(w, "count", 400)
				return
			}
			w.Header().Set("ETag", strconv.Quote(version))
			w.Header().Set("Content-Length", strconv.Itoa(count*(len(block)+32)))
			for i := 0; i < count; i++ {
				expected := digest
				if corrupt.Load() {
					expected[0] ^= 1
				}
				transmitted.Add(int64(len(block) + 32))
				w.Write(expected[:])
				w.Write(block)
			}
		default:
			fullDownloads.Add(1)
			http.Error(w, "unexpected", 400)
		}
	}))
	defer server.Close()
	c, err := newClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(profile, "Dikaricloud-Range-Test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	issues := make(chan string, 8)
	ctx = context.WithValue(ctx, syncResultCallback{}, func(loc string, err error) {
		select {
		case issues <- scanStatus(loc, err):
		default:
		}
	})
	end := make(chan error, 1)
	go func() { end <- runStream(ctx, c, root, "fixture", "", "off", 250*time.Millisecond, size) }()
	defer func() {
		cancel()
		if err := <-end; err != nil {
			t.Error(err)
		}
		if err := removeExplorerStreamRoot(root); err != nil {
			t.Error(err)
		}
	}()
	select {
	case issue := <-issues:
		if !strings.Contains(issue, "dilewati") {
			t.Fatal(issue)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := os.Lstat(filepath.Join(root, "Foto")); !os.IsNotExist(err) {
		t.Fatalf("ambiguous folder was projected: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, localNode.RelPath), []byte(localContents), 0600); err != nil {
		t.Fatal(err)
	}
	for !uploaded.Load() {
		select {
		case <-ctx.Done():
			t.Fatal("unrelated local file did not upload while names conflicted")
		case <-time.After(100 * time.Millisecond):
		}
	}
	wide, _ := windows.UTF16PtrFromString(root)
	var info [4096]byte
	var written uint32
	if err := cloudCall(cloudDLL.NewProc("CfGetSyncRootInfoByPath"), uintptr(unsafe.Pointer(wide)), 1, uintptr(unsafe.Pointer(&info)), uintptr(len(info)), uintptr(unsafe.Pointer(&written))); err != nil {
		t.Fatal(err)
	}
	if policy := binary.LittleEndian.Uint16(info[8:]); policy != 1 {
		t.Fatalf("hydration policy %d", policy)
	}
	name := filepath.Join(root, "large.bin")
	metadata, err := readStreamItemMetadata(root, name)
	if err != nil || !metadata.Partial || metadata.OnDisk != 0 {
		t.Fatalf("online-only status: %+v %v", metadata, err)
	}
	playURL, err := streamPlaybackURL(server.URL, root, name)
	if err != nil || playURL != server.URL+"/drive?video=video" || transmitted.Load() != 0 || fullDownloads.Load() != 0 {
		t.Fatalf("playback link opened file contents or failed: url=%q err=%v bytes=%d", playURL, err, transmitted.Load())
	}
	r := record{ID: "video", Hash: version, Size: size}
	svc := streamCatalog{client: c, allowed: map[string]record{"video": r}, slots: make(chan struct{}, 1)}
	const seek = size - 32768
	var result bytes.Buffer
	get := func() error {
		return svc.fetch(ctx, streamID(r), seek, 4096, func(off int64, b []byte) error {
			if off != seek {
				t.Fatal("incorrect offset")
			}
			_, e := result.Write(b)
			return e
		})
	}
	if err := get(); err != nil || !bytes.Equal(result.Bytes(), block[:4096]) {
		t.Fatalf("range callback: %v", err)
	}
	got := transmitted.Load()
	if got != streamblock.Size+sha256.Size || fullDownloads.Load() != 0 {
		t.Fatalf("unexpected block transfer %d", got)
	}
	t.Logf("Provider 4096-byte tail request: %d response bytes for %d-byte object", got, size)
	corrupt.Store(true)
	result.Reset()
	if err := get(); err == nil || result.Len() != 0 {
		t.Fatal("accepted damaged block")
	}
	corrupt.Store(false)
	before := transmitted.Load()
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4096)
	_, err = f.ReadAt(buf, seek)
	f.Close()
	if err != nil || !bytes.Equal(buf, block[:len(buf)]) {
		t.Fatalf("Win32 file read: %v", err)
	}
	t.Logf("Windows open + tail read: %d response bytes", transmitted.Load()-before)
	repaired.Store(true)
	for {
		if _, err := os.Stat(filepath.Join(root, "Foto")); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("resolved path was not projected")
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func TestNameConflictsProtectTrackedMovesAndLeaveSiblings(t *testing.T) {
	remote := map[string]node{
		"Albums": {ID: "root"}, "Albums/Foto": {ID: "a"}, "Albums/foto": {ID: "b"},
		"Albums/foto/1.jpg": {ID: "child"}, "Albums/healthy": {ID: "ok"},
		"Archive": {ID: "moved"}, "Link": {ID: "link"}, "Link/kid": {ID: "kid"},
		"Case": {ID: "case"},
	}
	tracked := map[string]record{"Albums/Foto/old": {ID: "moved"}}
	local := map[string]fs.FileInfo{"case": nil}
	identity := map[string]record{"case": {ID: "case"}}
	blocked, guards, err := streamNameConflicts(remote, local, tracked, identity, map[string]bool{"Link": true})
	if err == nil || !guards["Albums"] {
		t.Fatal("failed to protect the parent of an ambiguous subtree")
	}
	for _, name := range []string{"Albums/Foto", "Albums/foto", "Albums/foto/1.jpg", "Albums/Foto/old", "Archive", "Link", "Link/kid"} {
		if !blocked[name] {
			t.Errorf("unprotected path %q", name)
		}
	}
	for _, name := range []string{"Albums", "Albums/healthy", "case", "Case"} {
		if blocked[name] {
			t.Errorf("unrelated or unambiguous path blocked: %q", name)
		}
	}
}
