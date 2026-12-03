package shares

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// A trigger changes access at the first database write, after request-time checks.
// Each operation must recheck its authority while holding that same writer lock.
func TestEditorWritesRequireCurrentGrant(t *testing.T) {
	for _, op := range []string{"folder", "text", "edit"} {
		t.Run(op, func(t *testing.T) {
			s, db, cfg := testDrive(t)
			ctx := context.Background()
			root, err := s.nodesSvc.CreateFolder(ctx, "owner", nil, "Bersama")
			if err != nil {
				t.Fatal(err)
			}
			doc, err := s.nodesSvc.CreateTextFile(ctx, "owner", &root.ID, "lama.txt", "isi awal")
			if err != nil {
				t.Fatal(err)
			}
			grant, err := s.CreateInternalShare(ctx, "owner", CreateInternalShareInput{NodeID: root.ID, RecipientUsername: "recipient", Permission: "EDITOR"})
			if err != nil {
				t.Fatal(err)
			}
			event := map[string]string{"folder": "AFTER INSERT ON nodes", "edit": "AFTER UPDATE OF size_bytes ON nodes", "text": "AFTER UPDATE OF used_bytes ON users"}[op]
			if _, err := db.Exec("CREATE TRIGGER revoke_editor " + event + " BEGIN UPDATE user_shares SET permission='VIEWER'; END"); err != nil {
				t.Fatal(err)
			}
			switch op {
			case "folder":
				_, _, err = s.CreateSharedSubfolder(ctx, "recipient", grant.ID, root.ID, "Baru")
			case "text":
				_, _, err = s.CreateSharedTextFile(ctx, "recipient", grant.ID, root.ID, "baru.txt", "isi baru")
			case "edit":
				_, _, err = s.UpdateSharedTextContent(ctx, "recipient", grant.ID, doc.ID, "edit", nil)
			}
			if !errors.Is(err, ErrInternalShareDenied) {
				t.Fatalf("write after revocation: %v", err)
			}
			base := filepath.Join(cfg.UsersDir(), "owner", "files", "Bersama")
			entries, err := os.ReadDir(base)
			if err != nil || len(entries) != 1 {
				t.Fatalf("unexpected directory contents: %v %v", entries, err)
			}
			content, err := os.ReadFile(filepath.Join(base, "lama.txt"))
			if err != nil || string(content) != "isi awal" {
				t.Fatalf("existing file changed: %q %v", content, err)
			}
		})
	}
}
