package media

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"dikaricloud/backend/internal/config"
	"dikaricloud/backend/internal/database"
	"dikaricloud/backend/internal/storage"
)

func TestThumbnailQueueRetainsOverflowAndProcessesEachRevisionOnce(t *testing.T) {
	cfg := &config.Config{ConfigDir: t.TempDir(), DataDir: t.TempDir(), ThumbnailWorkers: 1}
	if err := config.EnsureDirectories(cfg); err != nil {
		t.Fatal(err)
	}
	if err := storage.EnsureUserDirs(cfg.DataDir, "owner"); err != nil {
		t.Fatal(err)
	}
	db, err := database.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO users (id,username,email,display_name,password_hash,created_at,updated_at)
		VALUES ('owner','owner','owner@example.test','Owner','unused','','');
		CREATE TABLE test_thumbnail_publications (node_id TEXT PRIMARY KEY, n INTEGER);
		CREATE TRIGGER test_count_thumbnail AFTER UPDATE OF thumb_status ON nodes WHEN NEW.thumb_status='READY'
		BEGIN
			INSERT INTO test_thumbnail_publications VALUES (NEW.id, 1)
			ON CONFLICT(node_id) DO UPDATE SET n=n+1;
		END;`); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	sum := fmt.Sprintf("%x", sha256.Sum256(buf.Bytes()))
	add := func(i int) Job {
		t.Helper()
		name := fmt.Sprintf("photo-%d.png", i)
		p := filepath.Join(cfg.UsersDir(), "owner", "files", name)
		if err := os.WriteFile(p, buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO nodes (id,user_id,name,type,rel_path,mime_type,extension,sha256,created_at,updated_at)
			VALUES (?, 'owner', ?, 'FILE', ?, 'image/png', '.png', ?, '', '')`, name, name, name, sum); err != nil {
			t.Fatal(err)
		}
		return Job{NodeID: name, UserID: "owner", Revision: sum, MimeType: "image/png", Ext: ".png"}
	}
	queued := &ThumbnailService{db: db, jobs: make(chan Job, 1)}
	queued.jobs <- Job{}
	overflow := add(1)
	if !queued.Enqueue(overflow) {
		t.Fatal("a full in-memory queue discarded the pending thumbnail")
	}
	const backlog = 80
	for i := 2; i <= backlog; i++ {
		if !queued.Enqueue(add(i)) {
			t.Fatalf("backlog item %d was discarded", i)
		}
	}
	running := NewThumbnailService(db, cfg)
	defer running.Stop()
	live := add(backlog + 1)
	running.Enqueue(live)
	running.Enqueue(live)
	deadline := time.Now().Add(15 * time.Second)
	for {
		var ready, duplicates int
		if err := db.QueryRow("SELECT COUNT(*), COALESCE(SUM(n-1), 0) FROM test_thumbnail_publications").Scan(&ready, &duplicates); err != nil {
			t.Fatal(err)
		}
		if ready == backlog+1 {
			if duplicates != 0 {
				t.Fatalf("published %d duplicate thumbnails", duplicates)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected every thumbnail to finish, got %d", ready)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
