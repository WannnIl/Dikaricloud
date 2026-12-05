package uploads

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"dikaricloud/backend/internal/config"
	"dikaricloud/backend/internal/database"
	"dikaricloud/backend/internal/modules/nodes"
	"dikaricloud/backend/internal/storage"
)

func stagingFixture(t *testing.T) (*Service, string) {
	t.Helper()
	cfg := &config.Config{
		DataDir: t.TempDir(), ConfigDir: t.TempDir(),
		ChunkSizeBytes: 256 << 10, MaxChunkSizeBytes: 256 << 10, UploadSessionTTL: time.Hour,
	}
	if err := config.EnsureDirectories(cfg); err != nil {
		t.Fatal(err)
	}
	db, err := database.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`INSERT INTO users (id, username, email, display_name, password_hash, role, created_at, updated_at)
		VALUES ('owner','owner','owner@example.test','Owner','unused','USER','test','test')`); err != nil {
		t.Fatal(err)
	}
	return &Service{db: db, cfg: cfg, nodesSvc: nodes.NewService(db, cfg, nil)}, "owner"
}

func TestStagingTracksAcknowledgedBytesAndUsesActiveDataDir(t *testing.T) {
	s, owner := stagingFixture(t)
	ctx := context.Background()
	const chunkSize = 256 << 10
	const tailSize = 5
	session, err := s.InitUpload(ctx, InitInput{UserID: owner, FileName: "test.bin", TotalSize: 2*chunkSize + tailSize})
	if err != nil {
		t.Fatal(err)
	}
	otherFile := filepath.Join(t.TempDir(), "previous-data.part")
	if err = os.WriteFile(otherFile, []byte("unchanged"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE upload_sessions SET temp_path=? WHERE id=?", otherFile, session.UploadID); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ index, size, staged int }{{2, tailSize, tailSize}, {0, chunkSize, chunkSize + tailSize}, {2, tailSize, chunkSize + tailSize}} {
		if _, err = s.WriteChunk(ctx, owner, session.UploadID, c.index, make([]byte, c.size), "", false); err != nil {
			t.Fatal(err)
		}
		var staged int
		if err = s.db.QueryRow("SELECT staged_bytes FROM upload_sessions WHERE id=?", session.UploadID).Scan(&staged); err != nil || staged != c.staged {
			t.Fatalf("staged bytes %d, want %d, err=%v", staged, c.staged, err)
		}
	}
	if ok, err := s.CancelUpload(ctx, owner, session.UploadID); !ok || err != nil {
		t.Fatalf("cancel: ok=%v err=%v", ok, err)
	}
	body, err := os.ReadFile(otherFile)
	if string(body) != "unchanged" || err != nil {
		t.Fatalf("previous data directory modified: %q, %v", body, err)
	}
	if _, err = os.Stat(filepath.Join(s.cfg.UploadsDir(), session.UploadID+".part")); !os.IsNotExist(err) {
		t.Fatalf("active staging file was not removed: %v", err)
	}
}

func TestStagingCleanupSurvivesCascadeDelete(t *testing.T) {
	s, owner := stagingFixture(t)
	ctx := context.Background()
	session, err := s.InitUpload(ctx, InitInput{UserID: owner, FileName: "test.bin", TotalSize: 3})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.WriteChunk(ctx, owner, session.UploadID, 0, []byte("abc"), "", true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO nodes(id,user_id,name,type,rel_path,created_at,updated_at)
		VALUES ('folder','owner','Folder','FOLDER','Folder','test','test');
		UPDATE upload_sessions SET target_parent_id='folder';
		DELETE FROM nodes WHERE id='folder'`); err != nil {
		t.Fatal(err)
	}
	var sessionID string
	if err := s.db.QueryRow("SELECT id FROM upload_sessions").Scan(&sessionID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("session should already be gone: %v", err)
	}
	s.cleanExpiredUploads()
	if _, err := os.Stat(filepath.Join(s.cfg.UploadsDir(), session.UploadID+".part")); !os.IsNotExist(err) {
		t.Fatalf("cascaded staging file was not removed: %v", err)
	}
}

func TestLegacyStagedReservationIsRebuilt(t *testing.T) {
	s, owner := stagingFixture(t)
	ctx := context.Background()
	const chunkSize = 256 << 10
	session, err := s.InitUpload(ctx, InitInput{UserID: owner, FileName: "legacy.bin", TotalSize: 2*chunkSize + 9})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE upload_sessions SET uploaded_bitmap='06', staged_bytes=NULL WHERE id=?", session.UploadID); err != nil {
		t.Fatal(err)
	}
	if err := s.backfillStagedBytes(ctx); err != nil {
		t.Fatal(err)
	}
	var staged int
	if err := s.db.QueryRow("SELECT staged_bytes FROM upload_sessions WHERE id=?", session.UploadID).Scan(&staged); err != nil || staged != chunkSize+9 {
		t.Fatalf("legacy staged bytes=%d err=%v", staged, err)
	}
}

func TestNewUploadUsesRemainingPhysicalReservation(t *testing.T) {
	s, owner := stagingFixture(t)
	ctx := context.Background()
	disk, err := storage.GetDiskUsage(s.cfg.UploadsDir())
	if err != nil {
		t.Fatal(err)
	}
	budget := int64(disk.FreeBytes) - nodes.UploadDiskMargin
	const size = 8 << 20
	if budget < 2*size {
		t.Skip("requires a little free disk capacity")
	}
	session, err := s.InitUpload(ctx, InitInput{UserID: owner, FileName: "active.bin", TotalSize: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE upload_sessions SET total_size=?, staged_bytes=? WHERE id=?", budget-size/2, size, session.UploadID); err != nil {
		t.Fatal(err)
	}
	n := nodes.NewService(s.db, s.cfg, nil)
	available, err := n.AvailableUploadBytes(ctx, owner)
	if err != nil || available < size {
		t.Fatalf("available bytes=%d, expected at least %d, %v", available, size, err)
	}
	if _, err := s.InitUpload(ctx, InitInput{UserID: owner, FileName: "next.bin", TotalSize: size}); err != nil {
		t.Fatal(err)
	}
}

func TestTransientStagingRespectsChunkReservation(t *testing.T) {
	s, owner := stagingFixture(t)
	ctx := context.Background()

	disk, err := storage.GetDiskUsage(s.cfg.UploadsDir())
	if err != nil {
		t.Fatal(err)
	}
	const bytes = 128 << 20
	budget := int64(disk.FreeBytes) - nodes.UploadDiskMargin
	if budget < 4*bytes {
		t.Skip("requires a little free disk capacity")
	}
	session, err := s.InitUpload(ctx, InitInput{UserID: owner, FileName: "chunked.bin", TotalSize: bytes})
	if err != nil {
		t.Fatal(err)
	}
	disk, err = storage.GetDiskUsage(s.cfg.UploadsDir())
	if err != nil {
		t.Fatal(err)
	}
	budget = int64(disk.FreeBytes) - nodes.UploadDiskMargin
	if _, err := s.db.Exec("UPDATE upload_sessions SET total_size=? WHERE id=?", budget-3*bytes, session.UploadID); err != nil {
		t.Fatal(err)
	}
	amount, release, err := s.ReserveStaging(ctx, owner, 2*bytes)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if amount != 2*bytes {
		t.Fatalf("first reservation = %d", amount)
	}
	amount, releaseSecond, err := s.ReserveStaging(ctx, owner, 2*bytes)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseSecond()
	if amount >= 2*bytes {
		t.Fatalf("staging space was reserved twice: second reservation = %d", amount)
	}
	if _, err := s.InitUpload(ctx, InitInput{UserID: owner, FileName: "another.bin", TotalSize: 2 * bytes}); !errors.Is(err, nodes.ErrQuotaExceeded) {
		t.Fatalf("existing staging reservations should count during chunked admission: %v", err)
	}
}

func TestStartupStagingCleanupOnlyRemovesTransientUploads(t *testing.T) {
	s, _ := stagingFixture(t)
	dir := s.cfg.UploadsDir()
	stale := []string{"batch-12345678.part", "shared-11111111-2222-4333-8444-555555555555.part"}
	keep := []string{"11111111-2222-4333-8444-555555555555.part", "shared-note.part", "batch-note.part", "unrelated"}
	for _, name := range append(append([]string{}, stale...), keep...) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "batch-123456789.part"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := RecoverTransientStaging(dir); err != nil {
		t.Fatal(err)
	}
	for _, name := range stale {
		if _, err := os.Stat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("temporary upload %s remains: %v", name, err)
		}
	}
	for _, name := range append(keep, "batch-123456789.part") {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("unrelated path %s removed: %v", name, err)
		}
	}
}
