package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"dikaricloud/backend/internal/config"
	"dikaricloud/backend/internal/server"
)

// Explorer and other applications run outside the provider process; Cloud Files
// can suppress notifications caused by operations performed by the provider.
func TestStreamExplorerMutationProcess(t *testing.T) {
	src := os.Getenv("DIKARI_TEST_MUTATION_SOURCE")
	if src == "" {
		t.Skip("subprocess helper")
	}
	var err error
	if dst := os.Getenv("DIKARI_TEST_MUTATION_DEST"); dst != "" {
		err = os.Rename(src, dst)
	} else {
		err = os.Remove(src)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestStreamNativeMoveAndOfflineTrash(t *testing.T) {
	if os.Getenv("DIKARI_TEST_CLOUD_FILES") != "1" {
		t.Skip("requires Cloud Files in the Windows user session")
	}
	tmp := t.TempDir()
	cfg := &config.Config{ConfigDir: filepath.Join(tmp, "config"), DataDir: filepath.Join(tmp, "data"), FrontendDistDir: filepath.Join(tmp, "dist"),
		AppSecret: "stream-mutation-test-only-secret", CookieName: "mutation-test", SessionTTL: time.Hour, UploadSessionTTL: time.Hour, ChunkSizeBytes: 256 << 10, MaxChunkSizeBytes: 4 << 20, ThumbnailWorkers: 1,
		LoginRateLimitPerMin: 10, InitialAdminUser: "fixture", InitialAdminEmail: "fixture@example.test", InitialAdminPassword: "Fixture-Only-123!"}
	app, err := server.NewApp(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	var offline, holdSync atomic.Bool
	router := app.Router()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if offline.Load() || (holdSync.Load() && (r.URL.Path == "/api/v1/nodes/sync-manifest" || strings.HasPrefix(r.URL.Path, "/api/v1/uploads/"))) {
			http.Error(w, "offline", 503)
			return
		}
		router.ServeHTTP(w, r)
	}))
	defer ts.Close()
	c, err := newClient(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Second)
	defer cancel()
	uid, err := c.login(ctx, cfg.InitialAdminUser, cfg.InitialAdminPassword, func() (string, error) { return "", fmt.Errorf("unexpected 2FA") })
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(tmp, "stream")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	defer removeExplorerStreamRoot(root)
	var doc, folder node
	if err := c.json(ctx, "POST", "/nodes/files", map[string]string{"name": "original.txt", "content": "keep me"}, &doc); err != nil {
		t.Fatal(err)
	}
	if err := c.json(ctx, "POST", "/nodes/folders", map[string]string{"name": "To"}, &folder); err != nil {
		t.Fatal(err)
	}
	var stop context.CancelFunc
	var done chan error
	start := func() {
		var worker context.Context
		worker, stop = context.WithCancel(ctx)
		done = make(chan error, 1)
		go func() { done <- runStream(worker, c, root, uid, "", "off", 400*time.Millisecond, 64<<20) }()
	}
	shutdown := func() {
		if stop == nil {
			return
		}
		stop()
		select {
		case e := <-done:
			if e != nil && !errors.Is(e, context.Canceled) {
				t.Error(e)
			}
		case <-time.After(10 * time.Second):
			t.Error("provider did not stop")
		}
		stop = nil
	}
	start()
	defer shutdown()
	until := func(label string, ok func() bool) {
		t.Helper()
		deadline := time.After(12 * time.Second)
		for !ok() {
			select {
			case err := <-done:
				done <- err
				t.Fatalf("%s: provider exited %v", label, err)
			case <-deadline:
				t.Fatalf("%s: timed out", label)
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	child := func(src, dst string) {
		t.Helper()
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestStreamExplorerMutationProcess$")
		cmd.Env = append(os.Environ(), "DIKARI_TEST_MUTATION_SOURCE="+filepath.Join(root, src), "DIKARI_TEST_MUTATION_DEST="+dst)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("local mutation: %s %v", b, err)
		}
	}
	until("initial projection", func() bool {
		s, e := inspectCloudFile(filepath.Join(root, "original.txt"))
		return e == nil && s.Placeholder && s.Partial
	})
	child("original.txt", filepath.Join(root, "To", "Renamed.txt"))
	until("same server ID at the new path", func() bool {
		var n node
		return c.json(ctx, "GET", "/nodes/"+doc.ID, nil, &n) == nil && n.RelPath == "To/Renamed.txt" && n.SHA256 == doc.SHA256
	})
	child("To", filepath.Join(root, "Moved"))
	until("folder carries tracked children", func() bool {
		var n node
		return c.json(ctx, "GET", "/nodes/"+doc.ID, nil, &n) == nil && n.RelPath == "Moved/Renamed.txt"
	})
	offline.Store(true)
	child(filepath.Join("Moved", "Renamed.txt"), "")
	until("durable delete notification", func() bool {
		m, _ := filepath.Glob(filepath.Join(root, privateDir, "deleted-*.json"))
		return len(m) > 0
	})
	shutdown()
	offline.Store(false)
	start()
	until("server Trash after provider restart", func() bool {
		var count int
		return app.DB.QueryRow("SELECT count(*) FROM nodes WHERE id=? AND is_trashed=1 AND trash_root_item=1", doc.ID).Scan(&count) == nil && count == 1
	})
	if err := c.json(ctx, "POST", "/trash/restore", map[string][]string{"nodeIds": {doc.ID}}, nil); err != nil {
		t.Fatal(err)
	}
	until("restored placeholder", func() bool {
		s, e := inspectCloudFile(filepath.Join(root, "Moved", "Renamed.txt"))
		return e == nil && s.Placeholder
	})
	localDoc := filepath.Join(root, "Moved", "Renamed.txt")
	if err := applyStreamItemAction(ctx, localDoc, "pin"); err != nil {
		t.Fatal(err)
	}
	if err := c.json(ctx, "PATCH", "/nodes/"+folder.ID, map[string]string{"name": "FromServer"}, nil); err != nil {
		t.Fatal(err)
	}
	pinned := filepath.Join(root, "FromServer", "Renamed.txt")
	until("server folder rename retains its pinned file", func() bool {
		cs, err := inspectCloudFile(pinned)
		return err == nil && cs.Pinned && !cs.Partial
	})
	if err := c.json(ctx, "PATCH", "/nodes/"+doc.ID, map[string]string{"name": "original-pinned.txt"}, nil); err != nil {
		t.Fatal(err)
	}
	pinned = filepath.Join(root, "FromServer", "original-pinned.txt")
	until("server file rename retains its pin", func() bool {
		cs, err := inspectCloudFile(pinned)
		return err == nil && cs.Pinned && !cs.Partial
	})
	offline.Store(true)
	if contents, err := os.ReadFile(pinned); err != nil || string(contents) != "keep me" {
		t.Fatalf("remote rename lost cached bytes: %q (%v)", contents, err)
	}

	offline.Store(false)
	holdSync.Store(true)
	const offlineEdit = "keep my local edits after the server renames this file"
	if err := os.WriteFile(pinned, []byte(offlineEdit), 0600); err != nil {
		t.Fatal(err)
	}
	if err := c.json(ctx, "PATCH", "/nodes/"+doc.ID, map[string]string{"name": "edited-and-renamed.txt"}, nil); err != nil {
		t.Fatal(err)
	}
	holdSync.Store(false)
	const editedName = "FromServer/edited-and-renamed.txt"
	until("local edit reaches renamed file with the same ID", func() bool {
		var n node
		return c.json(ctx, "GET", "/nodes/"+doc.ID, nil, &n) == nil && n.RelPath == editedName &&
			n.SHA256 == fmt.Sprintf("%x", sha256.Sum256([]byte(offlineEdit)))
	})
	newLocal := filepath.Join(root, filepath.FromSlash(editedName))
	if contents, err := os.ReadFile(newLocal); err != nil || string(contents) != offlineEdit {
		t.Fatalf("remote rename lost dirty bytes: %q (%v)", contents, err)
	}
	if cs, err := inspectCloudFile(newLocal); err != nil || !cs.Pinned {
		t.Fatalf("remote rename did not preserve pin: %+v (%v)", cs, err)
	}
	if err := c.json(ctx, "POST", "/nodes/trash", map[string][]string{"nodeIds": {folder.ID}}, nil); err != nil {
		t.Fatal(err)
	}
	until("retire remotely trashed empty directory after its children", func() bool {
		_, err := os.Lstat(filepath.Join(root, "FromServer"))
		return os.IsNotExist(err)
	})

	// Both server operations occur between passes, so the same NTFS directory
	// must adopt its new identity before a subsequent Explorer delete is recorded.
	var original, replacement node
	if err := c.json(ctx, "POST", "/nodes/folders", map[string]string{"name": "Recreated"}, &original); err != nil {
		t.Fatal(err)
	}
	folderPath := filepath.Join(root, "Recreated")
	hasIdentity := func(n node) bool {
		s, err := inspectCloudFile(folderPath)
		return err == nil && string(s.Identity) == string(streamID(streamRecord(n)))
	}
	until("original folder identity", func() bool { return hasIdentity(original) })
	shutdown()
	if err := c.json(ctx, "POST", "/nodes/trash", map[string][]string{"nodeIds": {original.ID}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.json(ctx, "POST", "/nodes/folders", map[string]string{"name": "Recreated"}, &replacement); err != nil {
		t.Fatal(err)
	}
	start()
	until("replacement folder identity", func() bool { return hasIdentity(replacement) })
	child("Recreated", "")
	until("replacement folder deleted from Explorer", func() bool {
		var trashed bool
		return app.DB.QueryRow("SELECT is_trashed FROM nodes WHERE id=?", replacement.ID).Scan(&trashed) == nil && trashed
	})
}
