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
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestExplorerFolderPinAndInheritance(t *testing.T) {
	if os.Getenv("DIKARI_TEST_CLOUD_FILES") != "1" {
		t.Skip("requires the Windows Cloud Files platform")
	}
	body := []byte("offline folder content")
	sum := fmt.Sprintf("%x", sha256.Sum256(body))
	var addChild, offline atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if offline.Load() {
			http.Error(w, "offline", 503)
			return
		}
		switch r.URL.Path {
		case "/api/v1/nodes/sync-manifest":
			items := []node{
				{ID: "folder", RelPath: "Family", Type: "FOLDER"},
				{ID: "first", RelPath: "Family/first.txt", Type: "FILE", SizeBytes: int64(len(body)), SHA256: sum},
			}
			if addChild.Load() {
				items = append(items, node{ID: "nested", RelPath: "Family/New", Type: "FOLDER"},
					node{ID: "second", RelPath: "Family/New/second.txt", Type: "FILE", SizeBytes: int64(len(body)), SHA256: sum})
			}
			json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"items": items}})
		case "/api/v1/nodes/first/download", "/api/v1/nodes/second/download":
			w.Write(body)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := newClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	// Temp and AppData are excluded from parts of the Explorer namespace.
	root, err := os.MkdirTemp(home, "Dikaricloud-Explorer-Test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(func() {
		if err := removeExplorerStreamRoot(root); err != nil {
			t.Error(err)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	end := make(chan error, 1)
	go func() { end <- runStream(ctx, client, root, "user", "", "off", 150*time.Millisecond, 4<<20) }()
	defer func() {
		cancel()
		select {
		case <-end:
		case <-time.After(10 * time.Second):
			t.Error("provider did not stop")
		}
	}()
	folder := filepath.Join(root, "Family")
	first := filepath.Join(folder, "first.txt")
	second := filepath.Join(folder, "New", "second.txt")
	waitFor := func(file string, pinned bool) {
		t.Helper()
		for {
			state, err := inspectCloudFile(file)
			if err == nil && state.Placeholder && state.Pinned == pinned && state.Partial != pinned {
				return
			}
			select {
			case e := <-end:
				end <- e
				t.Fatalf("provider stopped: %v", e)
			case <-ctx.Done():
				t.Fatalf("%s expected pinned=%t, got %+v (%v)", file, pinned, state, err)
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	waitFor(first, false)
	systemDir, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	lookup := exec.CommandContext(ctx, filepath.Join(systemDir, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-Command",
		`$ErrorActionPreference='Stop'; $manager = [Windows.Storage.Provider.StorageProviderSyncRootManager, Windows.Storage.Provider, ContentType=WindowsRuntime]; $sid=[Security.Principal.WindowsIdentity]::GetCurrent().User.Value; $root = $manager::GetSyncRootInformationForId(('Dikaricloud!'+$sid+'!'+$env:DIKARI_TEST_HASH)); if ($root.Path.Path -ne $env:DIKARI_TEST_ROOT -or -not $root.AllowPinning) { exit 1 }; $s=New-Object -ComObject Shell.Application; $s.Namespace($env:DIKARI_TEST_ROOT).ParseName('Family').Verbs() | ForEach-Object { Write-Output $_.Name }`)
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.ToUpper(filepath.Clean(root)))))
	lookup.Env = append(os.Environ(), "DIKARI_TEST_ROOT="+root, "DIKARI_TEST_HASH="+hash)
	if out, err := lookup.CombinedOutput(); err != nil {
		t.Fatalf("Explorer registration disallows pinning: %s (%v)", out, err)
	} else {
		t.Logf("verbs %s", out)
	}
	// Native recursive folder pin, as requested by Explorer. New remote items
	// must later inherit the same intent without invoking the Dikaricloud CLI.
	if err := withCloud(folder, 0, func(h uintptr) error { return cloudCall(cfPin, h, 1, 1, 0) }); err != nil {
		t.Fatal(err)
	}
	waitFor(first, true)
	addChild.Store(true)
	waitFor(second, true)
	offline.Store(true)
	if got, err := os.ReadFile(second); err != nil || !bytes.Equal(got, body) {
		t.Fatalf("new pinned child was unavailable offline: %v", err)
	}
	offline.Store(false)
	if err := withCloud(first, 0, func(h uintptr) error { _, err := checkedStreamItem(h, second); return err }); err == nil {
		t.Fatal("accepted handle for a different path")
	}
	if err := applyStreamItemAction(ctx, folder, "free"); err != nil {
		t.Fatal(err)
	}
	waitFor(first, false)
	waitFor(second, false)
}
