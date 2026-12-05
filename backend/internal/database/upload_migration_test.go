package database

import (
	"path/filepath"
	"testing"
)

func TestUpgradeRetiresOnlyPreviouslyAcknowledgedUploadSessions(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "upload-upgrade.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`
		DELETE FROM schema_migrations WHERE version='020_durable_upload_chunks.sql';
		INSERT INTO users(id,username,email,display_name,password_hash,created_at,updated_at)
		VALUES ('owner','owner','owner@example.test','Owner','fixture','created','updated');
		INSERT INTO nodes(id,user_id,name,type,rel_path,created_at,updated_at)
		VALUES ('published','owner','Published.txt','FILE','Published.txt','created','updated');
		INSERT INTO upload_receipts(user_id,request_key,fingerprint,node_id,expires_at)
		VALUES ('owner','chunk-published','digest','published','2099-01-01');
		INSERT INTO upload_sessions(id,user_id,file_name,total_size,chunk_size,total_chunks,uploaded_bitmap,temp_path,expires_at,created_at,updated_at,staged_bytes) VALUES
		  ('previous','owner','Previous.txt',6,3,2,'01','previous','2099-01-01','created','updated',3),
		  ('pristine','owner','Pristine.txt',6,3,2,'00','pristine','2099-01-01','created','updated',0);
	`)
	if err != nil {
		t.Fatal(err)
	}
	if err := Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	var session, pending, published string
	var count int
	if err := db.QueryRow("SELECT COUNT(*), COALESCE(MIN(id),'') FROM upload_sessions").Scan(&count, &session); err != nil || count != 1 || session != "pristine" {
		t.Fatalf("remaining sessions = %d, %q, %v", count, session, err)
	}
	if err := db.QueryRow("SELECT upload_id FROM upload_staging_cleanup").Scan(&pending); err != nil || pending != "previous" {
		t.Fatalf("queued for cleanup = %q, %v", pending, err)
	}
	if err := db.QueryRow("SELECT r.node_id FROM upload_receipts r JOIN nodes n ON n.id=r.node_id").Scan(&published); err != nil || published != "published" {
		t.Fatalf("published receipt = %q, %v", published, err)
	}
}
