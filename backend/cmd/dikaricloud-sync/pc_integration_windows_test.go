package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"dikaricloud/backend/internal/config"
	"dikaricloud/backend/internal/server"
)

// Exercise two independent PC roots against the real authenticated API and storage.
func TestTwoPCsAgainstServer(t *testing.T) {
	tmp := t.TempDir()
	cfg := &config.Config{
		ConfigDir: filepath.Join(tmp, "config"), DataDir: filepath.Join(tmp, "data"),
		FrontendDistDir: filepath.Join(tmp, "dist"), AppSecret: "local-integration-test-only-secret",
		CookieName: "dikaricloud_session", SessionTTL: time.Hour, UploadSessionTTL: time.Hour,
		ChunkSizeBytes: 256 << 10, MaxChunkSizeBytes: 4 << 20, ThumbnailWorkers: 1, LoginRateLimitPerMin: 10,
		InitialAdminUser: "admin", InitialAdminEmail: "admin@example.test", InitialAdminPassword: "PC-Sync-Test-846!",
	}
	app, err := server.NewApp(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	ts := httptest.NewServer(app.Router())
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	connect := func(root string) (*client, func() error) {
		t.Helper()
		c, err := newClient(ts.URL)
		if err != nil {
			t.Fatal(err)
		}
		id, err := c.login(ctx, "admin", cfg.InitialAdminPassword, func() (string, error) { t.Fatal("unexpected 2FA challenge"); return "", nil })
		if err != nil {
			t.Fatal(err)
		}
		d, err := openDisk(root)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.close)
		s, err := d.load(c.base, id, "")
		if err != nil {
			t.Fatal(err)
		}
		return c, func() error { return syncPass(ctx, c, d, s) }
	}
	a, b := filepath.Join(tmp, "A"), filepath.Join(tmp, "B")
	ca, passA := connect(a)
	_, passB := connect(b)
	write := func(dir, name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(dir, name, want string) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(got) != want {
			t.Fatalf("%s: got %q, want %q: %v", name, got, want, err)
		}
	}
	pass := func(f func() error) {
		t.Helper()
		if err := f(); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(a, "dokumen", "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	write(a, filepath.Join("dokumen", "sub", "nested.txt"), "nested")
	write(a, "catatan.txt", "versi awal")
	write(a, "kosong.txt", "")
	pass(passA)
	pass(passB)
	check(b, "catatan.txt", "versi awal")
	check(b, "kosong.txt", "")
	check(b, filepath.Join("dokumen", "sub", "nested.txt"), "nested")
	write(b, "catatan.txt", "revisi dari komputer B")
	pass(passB)
	pass(passA)
	check(a, "catatan.txt", "revisi dari komputer B")
	write(a, "catatan.txt", "revisi lokal A")
	write(b, "catatan.txt", "versi B yang berbeda")
	pass(passA)
	write(b, "lanjut.txt", "independen")
	if err := passB(); err == nil {
		t.Fatal("expected conflict")
	}
	pass(passA)
	check(a, "lanjut.txt", "independen")
	check(a, "catatan.txt", "revisi lokal A")
	check(b, "catatan.txt", "versi B yang berbeda")
	write(b, "catatan.txt", "revisi lokal A")
	pass(passB)
	if err := os.Remove(filepath.Join(b, "catatan.txt")); err != nil {
		t.Fatal(err)
	}
	pass(passB)
	pass(passA)
	pass(passA)
	check(a, "lanjut.txt", "independen")
	check(a, "catatan.txt", "revisi lokal A")
	if _, err := os.Stat(filepath.Join(b, "catatan.txt")); !os.IsNotExist(err) {
		t.Fatalf("deleted local file unexpectedly recreated: %v", err)
	}
	if err := ca.json(ctx, http.MethodPost, "/auth/logout", nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := passA(); err == nil {
		t.Fatal("revoked client still able to sync")
	}
}
