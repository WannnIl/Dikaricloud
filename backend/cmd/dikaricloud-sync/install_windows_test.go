package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func isolatedInstall(t *testing.T) installation {
	t.Helper()
	return installation{
		dir: t.TempDir(), eventBase: fmt.Sprintf("Local\\Dikaricloud.Test.%d.%d", os.Getpid(), time.Now().UnixNano()),
	}
}

func TestInstalledSessionEncryption(t *testing.T) {
	i := isolatedInstall(t)
	cfg := installedConfig{Server: "https://drive.invalid", User: "sari", Mode: "stream", CacheBytes: 192 << 20, UserID: "u-123", Token: "top-secret-test-token", Dir: t.TempDir(), Drive: "off"}
	if err := i.save(cfg); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(i.dir, sessionFile)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, plain := range []string{cfg.Token, cfg.Server, cfg.Dir} {
		if bytes.Contains(data, []byte(plain)) {
			t.Fatalf("session metadata exposed in %s", sessionFile)
		}
	}
	saved, err := i.load()
	if err != nil || saved != cfg {
		t.Fatalf("unable to restore config: %v", err)
	}
	data[len(data)-1] ^= 0xff
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = i.load(); err == nil {
		t.Fatal("tampered session accepted")
	}
}

func TestInstalledAgentLifecycle(t *testing.T) {
	i := isolatedInstall(t)
	first := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-only" || r.URL.Path != "/api/v1/nodes/sync-manifest" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		select {
		case first <- struct{}{}:
		default:
		}
		io.WriteString(w, "{\"data\":{\"items\":[]}}")
	}))
	defer srv.Close()
	cfg := installedConfig{Server: srv.URL, User: "sari", UserID: "1", Token: "test-only", Dir: t.TempDir(), Drive: "off"}
	if err := i.save(cfg); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	end := make(chan error, 1)
	go func() { end <- i.run(ctx, `Software\DikaricloudSyncTests\UnusedMenu`) }()
	select {
	case <-first:
	case err := <-end:
		t.Fatalf("agent exited early: %v", err)
	case <-ctx.Done():
		t.Fatal("agent failed to scan")
	}
	if active, err := i.running(); err != nil || !active {
		t.Fatalf("agent is missing: %v", err)
	}
	if err := i.run(ctx, `Software\DikaricloudSyncTests\UnusedMenu`); err != nil {
		t.Fatalf("duplicate launch: %v", err)
	}
	if err := i.stop(); err != nil {
		t.Fatal(err)
	}
	if err := <-end; err != nil {
		t.Fatal(err)
	}
	if active, err := i.running(); err != nil || active {
		t.Fatalf("agent still active: %v", err)
	}
	if !strings.Contains(i.statusText(), "dihentikan") {
		t.Fatalf("status after stop: %q", i.statusText())
	}
}

func TestInstalledAgentRevoked(t *testing.T) {
	i := isolatedInstall(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, "{\"error\":{\"code\":\"private-server-value\"}}")
	}))
	defer srv.Close()
	cfg := installedConfig{Server: srv.URL, UserID: "1", Token: "test-only", Dir: t.TempDir(), Drive: "off"}
	if err := i.save(cfg); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var problem *apiError
	if err := i.run(ctx, `Software\DikaricloudSyncTests\UnusedMenu`); !errors.As(err, &problem) || problem.status != 401 {
		t.Fatalf("expected expired session: %v", err)
	}
	if got := i.statusText(); !strings.Contains(got, "masuk kembali") || strings.Contains(got, "private-server-value") {
		t.Fatalf("revocation status: %q", got)
	}
}

func TestInstalledRunRegistration(t *testing.T) {
	i := isolatedInstall(t)
	// All values live beneath a disposable, unrelated HKCU test key. Windows
	// never sees them as a startup command or an Installed Apps entry.
	sandboxKey := fmt.Sprintf("Software\\DikaricloudSyncTest-%d-%d", os.Getpid(), time.Now().UnixNano())
	base, _, err := registry.CreateKey(registry.CURRENT_USER, sandboxKey, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		registry.DeleteKey(base, "TestRun")
		registry.DeleteKey(base, "TestApp")
		base.Close()
		registry.DeleteKey(registry.CURRENT_USER, sandboxKey)
	})
	const menu = "TestVideoMenu"
	t.Cleanup(func() { _ = i.playbackMenu(base, menu, "", "") })
	if err := i.playbackMenu(base, menu, `C:\Drive`, "R:"); err != nil {
		t.Fatal(err)
	}
	verb, err := registry.OpenKey(base, menu, registry.QUERY_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	scope, _, err := verb.GetStringValue("AppliesTo")
	verb.Close()
	if err != nil || !strings.Contains(scope, `System.Kind:=video`) || !strings.Contains(scope, `C:\Drive\`) || !strings.Contains(scope, `R:\`) {
		t.Fatalf("unexpected Explorer scope: %q %v", scope, err)
	}
	command, err := registry.OpenKey(base, menu+`\command`, registry.QUERY_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	value, _, err := command.GetStringValue("")
	command.Close()
	if err != nil || value != `"`+i.exe()+`" play-explorer "%1"` {
		t.Fatalf("invalid Explorer action: %q %v", value, err)
	}
	if err = i.playbackMenu(base, menu, "", ""); err != nil {
		t.Fatal(err)
	}
	if key, err := registry.OpenKey(base, menu, registry.READ); !errors.Is(err, registry.ErrNotExist) {
		key.Close()
		t.Fatalf("Explorer menu was not removed: %v", err)
	}
	if err = i.registerAt(true, base, "TestRun", "TestApp"); err != nil {
		t.Fatal(err)
	}
	k, err := registry.OpenKey(base, "TestRun", registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	v, _, err := k.GetStringValue(runName)
	if err != nil || v != windows.ComposeCommandLine([]string{i.exe(), "agent"}) {
		t.Fatalf("invalid run command: %q (%v)", v, err)
	}
	if err = i.registerAt(false, base, "TestRun", "TestApp"); err != nil {
		t.Fatal(err)
	}
	if _, _, err = k.GetStringValue(runName); !errors.Is(err, registry.ErrNotExist) {
		t.Fatalf("autostart still present: %v", err)
	}
	if err = k.SetStringValue(runName, "different-program"); err != nil {
		t.Fatal(err)
	}
	if err = i.registerAt(false, base, "TestRun", "TestApp"); err != nil {
		t.Fatal(err)
	}
	if got, _, err := k.GetStringValue(runName); err != nil || got != "different-program" {
		t.Fatalf("unrelated startup command changed: %q (%v)", got, err)
	}
}
