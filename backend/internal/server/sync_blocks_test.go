package server_test

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"dikaricloud/backend/internal/pkg/streamblock"
)

func TestVerifiedBlocksBoundToRevision(t *testing.T) {
	app, ts := setupTestApp(t)
	app.Cfg.ChunkSizeBytes = 16 << 20
	app.Cfg.MaxChunkSizeBytes = 16 << 20
	c := newClient(t)
	_, login := doJSON(t, c, "POST", ts.URL+"/api/v1/auth/login", map[string]string{"identifier": "admin", "password": "AdminStrongPass123!"}, nil)
	owner := login["data"].(map[string]any)["user"].(map[string]any)["id"].(string)
	if _, err := app.DB.Exec("UPDATE users SET quota_bytes=0 WHERE id=?", owner); err != nil {
		t.Fatal(err)
	}
	data := bytes.Repeat([]byte("abcdefgh"), streamblock.Threshold/8)
	data = append(data, 0x41, 0x42)
	id := uploadSmallFile(t, c, ts.URL, "blocks.bin", data)
	revision := fmt.Sprintf("%x", sha256.Sum256(data))
	target := ts.URL + "/api/v1/nodes/" + id + "/sync-blocks?start=8&count=1&revision="
	check := func() {
		t.Helper()
		res, err := c.Get(target + revision)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		sum := sha256.Sum256(data[streamblock.Threshold:])
		if err != nil || res.StatusCode != 200 || !bytes.Equal(b, append(sum[:], 0x41, 0x42)) {
			t.Fatalf("block response %d, length %d, error %v", res.StatusCode, len(b), err)
		}
	}
	var pages int
	if err := app.DB.QueryRow("SELECT count(*) FROM sync_block_pages WHERE node_id=?", id).Scan(&pages); err != nil || pages != 1 {
		t.Fatalf("upload index: %d %v", pages, err)
	}
	check()
	if _, err := app.DB.Exec("DELETE FROM sync_block_pages WHERE node_id=?", id); err != nil {
		t.Fatal(err)
	}
	check() // old files are backfilled against the original checksum
	res, err := c.Get(target + "stale")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 409 {
		t.Fatal(res.Status)
	}
	// Restored disk data may no longer match the SQLite revision.
	f, err := os.OpenFile(filepath.Join(app.Cfg.UsersDir(), owner, "files", "blocks.bin"), os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteAt([]byte("xx"), streamblock.Threshold)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	res, err = c.Get(target + revision)
	if err == nil {
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode == http.StatusOK && len(b) > 0 {
			t.Fatal("server sent corrupted data")
		}
	}

	if _, err := app.DB.Exec("UPDATE nodes SET sha256=?, size_bytes=2 WHERE id=?", fmt.Sprintf("%x", sha256.Sum256([]byte("ok"))), id); err != nil {
		t.Fatal(err)
	}
	if err := app.DB.QueryRow("SELECT count(*) FROM sync_block_pages WHERE node_id=?", id).Scan(&pages); err != nil || pages != 0 {
		t.Fatalf("obsolete index survived a revision change: %d %v", pages, err)
	}
}
