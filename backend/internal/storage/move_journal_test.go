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
			raw, err := json.Marshal(fileMove{Source: "before", Destination: "after"})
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

func TestRecoverInterruptedFileReplacement(t *testing.T) {
	for _, completedIncoming := range []bool{false, true} {
		root := t.TempDir()
		db, err := database.Open(filepath.Join(t.TempDir(), "catalog.db"))
		if err != nil {
			t.Fatal(err)
		}

		contents := map[string]string{"backup": "old destination"}
		if completedIncoming {
			contents["destination"] = "new source"
		} else {
			contents["source"] = "new source"
		}
		for name, body := range contents {
			if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
		}
		dir := filepath.Join(root, ".moves")
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		intent, err := json.Marshal(fileMove{Source: "source", Destination: "destination", Backup: "backup"})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "intent-test.json"), intent, 0600); err != nil {
			t.Fatal(err)
		}
		if err := RecoverFileMoves(context.Background(), db, root); err != nil {
			t.Fatal(err)
		}
		db.Close()
		for name, want := range map[string]string{"source": "new source", "destination": "old destination"} {
			raw, err := os.ReadFile(filepath.Join(root, name))
			if err != nil || string(raw) != want {
				t.Fatalf("%s: %q %v", name, raw, err)
			}
		}
	}
}

func TestRecoverInterruptedFileRevision(t *testing.T) {
	for _, test := range []struct {
		name                                                 string
		committed, stagedSource, visibleRevision, keepSource bool
	}{
		{name: "before installing", stagedSource: true, keepSource: true},
		{name: "after rename", visibleRevision: true, keepSource: true},
		{name: "after linking", stagedSource: true, visibleRevision: true, keepSource: true},
		{name: "after committing", committed: true, stagedSource: true, visibleRevision: true, keepSource: true},
		{name: "discard text draft", visibleRevision: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			db, err := database.Open(filepath.Join(t.TempDir(), "catalog.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			contents := map[string]string{"backup": "old revision"}
			if test.stagedSource {
				contents["source"] = "new revision"
			}
			if test.visibleRevision {
				contents["destination"] = "new revision"
			}
			for name, body := range contents {
				if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			dir := filepath.Join(root, ".moves")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			intent := fileMove{Source: "source", Destination: "destination", Backup: "backup", Revision: true, KeepSource: test.keepSource}
			raw, err := json.Marshal(intent)
			if err != nil {
				t.Fatal(err)
			}
			key := "intent-revision.json"
			if err := os.WriteFile(filepath.Join(dir, key), raw, 0600); err != nil {
				t.Fatal(err)
			}
			if test.committed {
				if _, err := db.Exec("INSERT INTO completed_file_moves VALUES(?)", key); err != nil {
					t.Fatal(err)
				}
			}
			if err := RecoverFileMoves(context.Background(), db, root); err != nil {
				t.Fatal(err)
			}
			want := "old revision"
			if test.committed {
				want = "new revision"
			}
			if raw, err := os.ReadFile(filepath.Join(root, "destination")); err != nil || string(raw) != want {
				t.Fatalf("destination %q: %v", raw, err)
			}
			raw, err = os.ReadFile(filepath.Join(root, "source"))
			if test.keepSource && !test.committed {
				if err != nil || string(raw) != "new revision" {
					t.Fatalf("source %q: %v", raw, err)
				}
			} else if !os.IsNotExist(err) {
				t.Fatalf("source was not cleaned: %v", err)
			}
			if _, err := os.Stat(filepath.Join(root, "backup")); !os.IsNotExist(err) {
				t.Fatalf("backup was not cleaned: %v", err)
			}
		})
	}
}
