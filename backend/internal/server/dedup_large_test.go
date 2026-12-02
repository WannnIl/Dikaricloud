package server_test

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// Simultaneous first uploads of large identical files must converge without
// keeping the database writer busy while the second candidate is verified.
func TestConcurrentLargeUploadDedup(t *testing.T) {
	app, ts := setupTestApp(t)
	app.Cfg.SmartDedupEnabled = true
	app.Cfg.ChunkSizeBytes = 4 << 20
	client := newClient(t)
	_, b := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]string{"identifier": "admin", "password": "AdminStrongPass123!"}, nil)
	owner := b["data"].(map[string]any)["user"].(map[string]any)["id"].(string)
	if _, err := app.DB.Exec("UPDATE users SET quota_bytes=0 WHERE id=?", owner); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(app.Cfg.UsersDir(), owner, "files")
	probe := filepath.Join(dir, "probe")
	if err := os.WriteFile(probe, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(probe, probe+".link"); err != nil {
		t.Skip("volume does not support links")
	}
	payload := bytes.Repeat([]byte("ab"), (2<<20)/2+1)
	t.Run("uploads", func(t *testing.T) {
		for _, name := range []string{"one.bin", "two.bin"} {
			t.Run(name, func(t *testing.T) { t.Parallel(); uploadSmallFile(t, client, ts.URL, name, payload) })
		}
	})
	a, err := os.Stat(filepath.Join(dir, "one.bin"))
	if err != nil {
		t.Fatal(err)
	}
	bInfo, err := os.Stat(filepath.Join(dir, "two.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(a, bInfo) {
		t.Fatal("large uploads were published as separate inodes")
	}
}
