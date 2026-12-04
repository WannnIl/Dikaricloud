package storage

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"dikaricloud/backend/internal/database"
)

func TestRecoverInterruptedFileMove(t *testing.T) {
	for _, committed := range []bool{false, true} {
		name := "rollback"
		if committed {
			name = "keep committed"
		}
		t.Run(name, func(t *testing.T) {
			data := t.TempDir()
			db, err := database.Open(filepath.Join(t.TempDir(), "catalog.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			dir := filepath.Join(data, ".moves")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			key := "intent-test.json"
			raw, err := json.Marshal(fileMove{"before", "after"})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, key), raw, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(data, "after"), []byte("content"), 0600); err != nil {
				t.Fatal(err)
			}
			if committed {
				if _, err := db.Exec("INSERT INTO completed_file_moves VALUES(?)", key); err != nil {
					t.Fatal(err)
				}
			}
			if err := RecoverFileMoves(context.Background(), db, data); err != nil {
				t.Fatal(err)
			}
			want := "before"
			if committed {
				want = "after"
			}
			if raw, err := os.ReadFile(filepath.Join(data, want)); err != nil || string(raw) != "content" {
				t.Fatalf("content %q: %v", raw, err)
			}
			if err := RecoverFileMoves(context.Background(), db, data); err != nil {
				t.Fatal(err)
			}
		})
	}
}
