package shares

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dikaricloud/backend/internal/config"
	"dikaricloud/backend/internal/database"
	"dikaricloud/backend/internal/modules/nodes"
	"dikaricloud/backend/internal/modules/trash"
	"dikaricloud/backend/internal/storage"
)

func testDrive(t *testing.T) (*Service, *sql.DB, *config.Config) {
	t.Helper()
	cfg := &config.Config{ConfigDir: t.TempDir(), DataDir: t.TempDir()}
	if err := config.EnsureDirectories(cfg); err != nil {
		t.Fatal(err)
	}
	db, err := database.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, user := range []string{"owner", "recipient"} {
		if _, err := db.Exec(`INSERT INTO users (id, username, email, display_name, password_hash, created_at, updated_at)
			VALUES (?, ?, ?, ?, 'unused', '', '')`, user, user, user+"@test.invalid", user); err != nil {
			t.Fatal(err)
		}
	}
	return NewService(db, cfg, nodes.NewService(db, cfg, nil)), db, cfg
}

func TestUnicodeSubtreeOperations(t *testing.T) {
	s, _, cfg := testDrive(t)
	ctx := context.Background()
	createFolder := func(parent *string, name string) *nodes.Node {
		t.Helper()
		n, err := s.nodesSvc.CreateFolder(ctx, "owner", parent, name)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	folder := createFolder(nil, "写真🌱")
	sub := createFolder(&folder.ID, "studié")
	doc, err := s.nodesSvc.CreateTextFile(ctx, "owner", &sub.ID, "catatan.txt", "isi")
	if err != nil {
		t.Fatal(err)
	}
	found, _, err := s.nodesSvc.ListNodes(ctx, nodes.ListParams{UserID: "owner", ParentID: folder.ID, Query: "catatan"})
	if err != nil || len(found.Items) != 1 || found.Items[0].ID != doc.ID {
		t.Fatalf("search under Unicode folder: %v %v", found, err)
	}
	if _, err := s.nodesSvc.RenameNode(ctx, "owner", folder.ID, "Résumé"); err != nil {
		t.Fatal(err)
	}
	dest := createFolder(nil, "目标")
	if _, err := s.nodesSvc.MoveNodes(ctx, "owner", []string{folder.ID}, &dest.ID); err != nil {
		t.Fatal(err)
	}
	tr := trash.NewService(s.db, cfg, s.nodesSvc, nil)
	defer tr.Stop()
	if _, err := tr.TrashNodes(ctx, "owner", []string{folder.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.nodesSvc.GetActiveNode(ctx, "owner", doc.ID); !errors.Is(err, nodes.ErrNodeNotFound) {
		t.Fatalf("trashed descendant still active: %v", err)
	}
	items, err := tr.ListTrash(ctx, "owner")
	if err != nil || len(items) != 1 || items[0].SizeBytes != 3 {
		t.Fatalf("trash sizes: %v %v", items, err)
	}
	createFolder(&dest.ID, "Résumé")
	if _, err := tr.RestoreNodes(ctx, "owner", []string{folder.ID}); err != nil {
		t.Fatal(err)
	}
	restored, err := s.nodesSvc.GetActiveNode(ctx, "owner", doc.ID)
	if err != nil || restored.RelPath != "目标/Résumé (Restored)/studié/catatan.txt" {
		t.Fatalf("restored path: %v %v", restored, err)
	}
	onDisk, err := storage.ResolveUserFile(cfg.DataDir, "owner", restored.RelPath)
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(onDisk); err != nil || string(raw) != "isi" {
		t.Fatalf("restored bytes: %q, %v", raw, err)
	}
}

func TestDownloadReservationsHonorLimitAcrossWorkers(t *testing.T) {
	s, _, _ := testDrive(t)
	ctx := context.Background()
	doc, err := s.nodesSvc.CreateTextFile(ctx, "owner", nil, "doc.txt", "isi")
	if err != nil {
		t.Fatal(err)
	}
	link, err := s.CreateShare(ctx, "owner", CreateShareInput{NodeID: doc.ID, MaxDownloads: 1})
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := s.ResolvePublicShare(ctx, link.Token)
	if err != nil {
		t.Fatal(err)
	}
	ready := make(chan struct{})
	results := make(chan error, 4)
	for i := 0; i < cap(results); i++ {
		go func(start bool) {
			<-ready
			results <- s.reserveDownload(ctx, resolved, start)
		}(i%2 == 0)
	}
	close(ready)
	var accepted int
	for i := 0; i < cap(results); i++ {
		err := <-results
		if err == nil {
			accepted++
		} else if !errors.Is(err, ErrShareDownloadLimit) {
			t.Fatal(err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted %d reservations for a limit of 1", accepted)
	}
}

func TestSharedUploadRechecksEditorAtCommit(t *testing.T) {
	s, db, cfg := testDrive(t)
	ctx := context.Background()
	root, err := s.nodesSvc.CreateFolder(ctx, "owner", nil, "Tim")
	if err != nil {
		t.Fatal(err)
	}
	grant, err := s.CreateInternalShare(ctx, "owner", CreateInternalShareInput{NodeID: root.ID, RecipientUsername: "recipient", Permission: "EDITOR"})
	if err != nil {
		t.Fatal(err)
	}
	reader, writer := io.Pipe()
	result := make(chan error, 1)
	go func() {
		_, _, _, err := s.UploadSharedFile(ctx, "recipient", grant.ID, root.ID, "catatan.txt", reader, 3)
		reader.CloseWithError(err)
		result <- err
	}()
	if _, err := io.WriteString(writer, "isi"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE user_shares SET permission = 'VIEWER' WHERE id = ?", grant.ID); err != nil {
		t.Fatal(err)
	}
	writer.Close()
	if err := <-result; !errors.Is(err, ErrInternalShareDenied) {
		t.Fatalf("expected stale editor grant to be refused: %v", err)
	}
	var used int64
	if err := db.QueryRow("SELECT used_bytes FROM users WHERE id = 'owner'").Scan(&used); err != nil || used != 0 {
		t.Fatalf("usage after rollback: %d, %v", used, err)
	}
	for _, dir := range []string{cfg.UploadsDir(), filepath.Join(cfg.UsersDir(), "owner", "files", "Tim")} {
		files, err := os.ReadDir(dir)
		if err != nil || len(files) != 0 {
			t.Fatalf("unexpected files after rollback: %v %v", files, err)
		}
	}
}

func TestQuotaFailurePreservesTextAndUsage(t *testing.T) {
	s, db, cfg := testDrive(t)
	ctx := context.Background()
	file, err := s.nodesSvc.CreateTextFile(ctx, "owner", nil, "catatan.txt", "isi")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE users SET quota_bytes = 4 WHERE id = 'owner'"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.nodesSvc.UpdateTextContent(ctx, "owner", file.ID, strings.Repeat("a", 5)); !errors.Is(err, nodes.ErrQuotaExceeded) {
		t.Fatalf("unexpected quota result: %v", err)
	}
	var used int64
	if err := db.QueryRow("SELECT used_bytes FROM users WHERE id = 'owner'").Scan(&used); err != nil || used != 3 {
		t.Fatalf("expected original usage, got %d %v", used, err)
	}
	stored, err := os.ReadFile(filepath.Join(cfg.UsersDir(), "owner", "files", "catatan.txt"))
	if err != nil || string(stored) != "isi" {
		t.Fatalf("original content changed: %q %v", stored, err)
	}
}

func TestCopyReportsCommittedItemsWhenQuotaChanges(t *testing.T) {
	s, db, _ := testDrive(t)
	ctx := context.Background()
	folder, err := s.nodesSvc.CreateFolder(ctx, "owner", nil, "Sumber")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.nodesSvc.CreateTextFile(ctx, "owner", &folder.ID, "catatan.txt", "isi"); err != nil {
		t.Fatal(err)
	}
	// Simulate a quota reduction between the initial check and the first file copy.
	if _, err := db.Exec(`CREATE TRIGGER reduce_quota AFTER INSERT ON nodes WHEN NEW.name = 'Sumber (Copy)'
		BEGIN UPDATE users SET quota_bytes = used_bytes WHERE id = NEW.user_id; END`); err != nil {
		t.Fatal(err)
	}
	_, err = s.nodesSvc.CopyNodes(ctx, "owner", []string{folder.ID}, nil)
	if !errors.Is(err, nodes.ErrQuotaExceeded) || !strings.Contains(err.Error(), "1 item sudah tersimpan") {
		t.Fatalf("expected partial copy and retained quota error, got %v", err)
	}
	var used, copies int
	err = db.QueryRow(`SELECT used_bytes, (SELECT COUNT(*) FROM nodes WHERE name = 'Sumber (Copy)')
		FROM users WHERE id = 'owner'`).Scan(&used, &copies)
	if err != nil || used != 3 || copies != 1 {
		t.Fatalf("after partial copy: usage %d, saved roots %d, error %v", used, copies, err)
	}
}
