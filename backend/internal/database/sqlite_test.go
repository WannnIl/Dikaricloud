package database

import (
	"bytes"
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

func TestDatabaseCommitsAreDurable(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "drive.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var mode int
	if err := db.QueryRow("PRAGMA synchronous").Scan(&mode); err != nil || mode != 2 {
		t.Fatalf("expected synchronous=FULL (2), got %d: %v", mode, err)
	}
}

func TestSharePasswordCiphertextMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var legacyColumns int
	const ciphertextColumns = "SELECT COUNT(*) FROM pragma_table_info('shares') WHERE name = 'password_ciphertext'"
	if err := db.QueryRow(ciphertextColumns).Scan(&legacyColumns); err != nil {
		t.Fatal(err)
	}
	if legacyColumns != 0 {
		t.Fatal("new databases must omit the reversible password column")
	}

	// Recreate the previous schema and seed a protected share through that schema.
	legacyValue := []byte("legacy-reversible-password-fixture")
	_, err = db.Exec(`
		ALTER TABLE shares ADD COLUMN password_ciphertext BLOB;
		DELETE FROM schema_migrations WHERE version = '013_remove_share_password_ciphertext.sql';
		INSERT INTO users(id, username, email, display_name, password_hash, created_at, updated_at)
		VALUES ('owner', 'owner', 'owner@example.test', 'Owner', 'account-hash', 'created', 'updated');
		INSERT INTO nodes(id, user_id, name, type, rel_path, created_at, updated_at)
		VALUES ('folder', 'owner', 'Album', 'FOLDER', 'Album', 'created', 'updated');
		INSERT INTO shares(id, token, node_id, creator_id, password_hash, password_ciphertext, download_count, created_at, updated_at)
		VALUES ('share', 'public-token', 'folder', 'owner', 'legacy-hash', ?, 2, 'created', 'updated');
	`, legacyValue)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	oldDB, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(oldDB, legacyValue) {
		t.Fatalf("fixture did not retain the old reversible value in the database file: %v", err)
	}

	upgraded, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.Close()
	if err := upgraded.QueryRow(ciphertextColumns).Scan(&legacyColumns); err != nil || legacyColumns != 0 {
		t.Fatalf("upgraded database still has the reversible password column: count=%d err=%v", legacyColumns, err)
	}
	newDB, err := os.ReadFile(path)
	if err != nil || bytes.Contains(newDB, legacyValue) {
		t.Fatalf("database file still has the old reversible value after startup: %v", err)
	}
	var hash, token string
	var count int
	err = upgraded.QueryRow("SELECT password_hash, token, download_count FROM shares WHERE id = 'share'").Scan(&hash, &token, &count)
	if err != nil || hash != "legacy-hash" || token != "public-token" || count != 2 {
		t.Fatalf("migration did not preserve access to the existing share: err=%v", err)
	}
}
