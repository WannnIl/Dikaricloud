package database

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOpenDatabaseWithURLCharacters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "drive #50%.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}
