package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"dikaricloud/backend/internal/config"
	"dikaricloud/backend/internal/server"
)

// This exercises reads from a normal Windows file handle. A fake server reports
// a 1 TiB object but never serves it, so an eager mirror cannot pass this test.
func TestStreamExplorerReadPinFree(t *testing.T) {
	if os.Getenv("DIKARI_TEST_CLOUD_FILES") != "1" {
		t.Skip("requires Cloud Files in the Windows user session")
	}
	payload := bytes.Repeat([]byte("Dikaricloud test\n"), 4096)
	sum := fmt.Sprintf("%x", sha256.Sum256(payload))
	var downloads, unwanted atomic.Int32
	var corrupt, offline atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if offline.Load() {
			http.Error(w, "offline", http.StatusServiceUnavailable)
			return
		}
		switch r.URL.Path {
		case "/api/v1/nodes/sync-manifest":
			json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"items": []node{
				{ID: "library", RelPath: "Library", Type: "FOLDER"},
				{ID: "paper", RelPath: "Library/report.txt", Type: "FILE", SizeBytes: int64(len(payload)), SHA256: sum},
				{ID: "archive", RelPath: "archive.bin", Type: "FILE", SizeBytes: 1 << 40, SHA256: strings.Repeat("a", 64)},
			}}})
		case "/api/v1/nodes/paper/download":
			downloads.Add(1)
			if corrupt.Load() {
				w.Write(bytes.Repeat([]byte("x"), len(payload)))
			} else {
				w.Write(payload)
			}
		default:
			unwanted.Add(1)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	c, err := newClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	c.token = "test-session"
	root := filepath.Join(t.TempDir(), "Stream")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := removeExplorerStreamRoot(root); err != nil {
			t.Error(err)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	mounted := make(chan string, 1)
	ctx = context.WithValue(ctx, readyCallback{}, func(location string) { mounted <- location })
	end := make(chan error, 1)
	go func() { end <- runStream(ctx, c, root, "user", "", "auto", time.Hour, 8<<20) }()
	defer func() {
		cancel()
		select {
		case <-end:
		case <-time.After(15 * time.Second):
			t.Error("provider did not disconnect")
		}
	}()
	var drive string
	select {
	case drive = <-mounted:
	case err := <-end:
		end <- err
		t.Fatalf("mount: %v", err)
	case <-ctx.Done():
		t.Fatal("mount timed out")
	}
	if len(drive) != 2 || drive[1] != ':' {
		t.Fatalf("no assigned drive letter: %q", drive)
	}
	file := filepath.Join(drive+"\\", "Library", "report.txt")
	for {
		// Both placeholders must be visible with no reads of either object.
		if _, e := os.Lstat(file); e == nil {
			if s, e := os.Lstat(filepath.Join(root, "archive.bin")); e == nil && s.Size() == 1<<40 {
				break
			}
		}
		select {
		case e := <-end:
			end <- e
			t.Fatalf("provider stopped: %v", e)
		case <-ctx.Done():
			t.Fatal("manifest was not projected")
		case <-time.After(100 * time.Millisecond):
		}
	}
	if state, e := inspectCloudFile(file); e != nil || !state.Placeholder || !state.Partial || state.OnDisk != 0 {
		t.Fatalf("unexpected initial state: %+v (%v)", state, e)
	}
	if s, e := inspectCloudFile(filepath.Join(root, "archive.bin")); e != nil || !s.Placeholder || !s.Partial || s.OnDisk != 0 {
		t.Fatalf("1 TiB archive allocated local data: %+v (%v)", s, e)
	}
	if downloads.Load() != 0 || unwanted.Load() != 0 {
		t.Fatal("enumeration fetched content")
	}
	got, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("normal Explorer-compatible read failed: %v", err)
	}
	if err := applyStreamItemAction(ctx, file, "pin"); err != nil {
		t.Fatal(err)
	}
	n := downloads.Load()
	if n == 0 {
		t.Fatal("read did not fetch data")
	}
	if s, e := inspectCloudFile(file); e != nil || !s.Pinned || s.Partial {
		t.Fatalf("pin state: %+v (%v)", s, e)
	}
	offline.Store(true)
	if got, e := os.ReadFile(file); e != nil || !bytes.Equal(got, payload) || downloads.Load() != n {
		t.Fatal("pinned read needed the server")
	}
	offline.Store(false)
	if e := applyStreamItemAction(ctx, file, "free"); e != nil {
		t.Fatal(e)
	}
	if s, e := inspectCloudFile(file); e != nil || !s.Partial || s.OnDisk != 0 {
		t.Fatalf("free did not dehydrate: %+v (%v)", s, e)
	}
	corrupt.Store(true)
	if got, e := os.ReadFile(file); e == nil || len(got) != 0 {
		t.Fatal("corrupt payload was delivered")
	}
	if unwanted.Load() != 0 {
		t.Fatal("other cloud files were fetched or mutated")
	}
}

func TestStreamUpdatesAndCacheAgainstServer(t *testing.T) {
	if os.Getenv("DIKARI_TEST_CLOUD_FILES") != "1" {
		t.Skip("requires the Windows Cloud Files platform")
	}
	tmp := t.TempDir()
	cfg := &config.Config{ConfigDir: filepath.Join(tmp, "cfg"), DataDir: filepath.Join(tmp, "data"), FrontendDistDir: filepath.Join(tmp, "dist"), AppSecret: "stream-integration-test-only-secret",
		CookieName: "stream-test", SessionTTL: time.Hour, UploadSessionTTL: time.Hour, ChunkSizeBytes: 256 << 10, MaxChunkSizeBytes: 4 << 20, ThumbnailWorkers: 1, LoginRateLimitPerMin: 10,
		InitialAdminUser: "streamtest", InitialAdminEmail: "stream@example.test", InitialAdminPassword: "Stream-Test-86!"}
	app, err := server.NewApp(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	var badRevision atomic.Bool
	router := app.Router()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if badRevision.Load() && strings.HasSuffix(r.URL.Path, "/download") {
			_, _ = w.Write([]byte("incomplete"))
			return
		}
		router.ServeHTTP(w, r)
	}))
	defer ts.Close()
	c, err := newClient(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	uid, err := c.login(ctx, cfg.InitialAdminUser, cfg.InitialAdminPassword, func() (string, error) { return "", fmt.Errorf("unexpected 2FA") })
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(tmp, "files")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := removeExplorerStreamRoot(root); err != nil {
			t.Error(err)
		}
	}()
	create := func(name, content string) node {
		t.Helper()
		var n node
		if e := c.json(ctx, "POST", "/nodes/files", map[string]string{"name": name, "content": content}, &n); e != nil {
			t.Fatal(e)
		}
		return n
	}
	doc := create("doc.txt", "server original")
	bulk := strings.Repeat("d", 2<<20)
	create("bulk.txt", bulk)
	failedUpdate := make(chan error, 1)
	ctx = context.WithValue(ctx, syncResultCallback{}, func(_ string, err error) {
		if err != nil && badRevision.Load() {
			select {
			case failedUpdate <- err:
			default:
			}
		}
	})
	done := make(chan error, 1)
	go func() { done <- runStream(ctx, c, root, uid, "", "off", 400*time.Millisecond, 1<<20) }()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			t.Error("stop timed out")
		}
	}()
	until := func(name string, ok func() bool) {
		t.Helper()
		deadline := time.After(28 * time.Second)
		for !ok() {
			select {
			case e := <-done:
				done <- e
				t.Fatalf("%s: worker exited: %v", name, e)
			case <-deadline:
				t.Fatalf("timeout: %s", name)
			case <-time.After(140 * time.Millisecond):
			}
		}
	}
	local := filepath.Join(root, "doc.txt")
	until("project doc.txt", func() bool { s, e := inspectCloudFile(local); return e == nil && s.Placeholder && s.Partial })
	if e := applyStreamItemAction(ctx, local, "pin"); e != nil {
		t.Fatal(e)
	}
	big := filepath.Join(root, "bulk.txt")
	if contents, e := os.ReadFile(big); e != nil || string(contents) != bulk {
		t.Fatalf("bulk read: length=%d err=%v", len(contents), e)
	}
	until("evict clean unpinned cache", func() bool { s, e := inspectCloudFile(big); return e == nil && s.Partial && s.OnDisk == 0 })
	if s, e := inspectCloudFile(local); e != nil || !s.Pinned || s.Partial {
		t.Fatalf("pinned file was evicted: %+v %v", s, e)
	}
	badRevision.Store(true)
	const newRemote = "server changed the file"
	if e := c.json(ctx, "PUT", "/nodes/"+doc.ID+"/content", map[string]string{"content": newRemote}, nil); e != nil {
		t.Fatal(e)
	}
	select {
	case <-failedUpdate:
	case <-ctx.Done():
		t.Fatal("damaged pinned update was never detected")
	}
	if before, err := os.ReadFile(local); err != nil || string(before) != "server original" {
		t.Fatalf("old offline revision lost: %q %v", before, err)
	}
	if cs, err := inspectCloudFile(local); err != nil || !cs.Pinned || cs.Partial {
		t.Fatalf("old offline revision lost its pin: %+v %v", cs, err)
	}
	badRevision.Store(false)
	until("remote edit arrives", func() bool { b, e := os.ReadFile(local); return e == nil && string(b) == newRemote })
	const localEdit = "edited at the PC"
	if e := os.WriteFile(local, []byte(localEdit), 0600); e != nil {
		t.Fatal(e)
	}
	until("local edit reaches server", func() bool {
		var n node
		e := c.json(ctx, "GET", "/nodes/"+doc.ID, nil, &n)
		return e == nil && n.SHA256 == fmt.Sprintf("%x", sha256.Sum256([]byte(localEdit)))
	})

	if e := c.json(ctx, "POST", "/nodes/trash", map[string][]string{"nodeIds": {doc.ID}}, nil); e != nil {
		t.Fatal(e)
	}
	until("server Trash retires only clean placeholder", func() bool { _, err := os.Lstat(local); return os.IsNotExist(err) })
	newFolder := filepath.Join(root, "Lokal")
	if e := os.Mkdir(newFolder, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(newFolder, "baru.txt"), []byte("baru"), 0600); e != nil {
		t.Fatal(e)
	}
	until("local folder and file uploaded", func() bool {
		items, _, e := c.inventory(ctx, "")
		cs, localErr := inspectCloudFile(filepath.Join(newFolder, "baru.txt"))
		return e == nil && items["Lokal/baru.txt"].SizeBytes == 4 && localErr == nil && cs.InSync && cs.Placeholder
	})
}

func TestStreamCleanupAfterInterruptedDownload(t *testing.T) {
	d, err := openModeDisk(filepath.Join(t.TempDir(), "stream"), "stream")
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	orphan := randomName("fetch-")
	keep := []string{privateDir + "/fetch-not-a-digest", randomName("index-")}
	for _, p := range append(keep, orphan) {
		if err := d.r.WriteFile(p, []byte("partial"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := cleanupStreamStaging(d); err != nil {
		t.Fatal(err)
	}
	if _, err := d.r.Stat(orphan); !os.IsNotExist(err) {
		t.Fatalf("orphan still present: %v", err)
	}
	for _, p := range keep {
		if _, err := d.r.Stat(p); err != nil {
			t.Fatalf("unexpected cleanup %q: %v", p, err)
		}
	}
}
