ALTER TABLE upload_sessions ADD COLUMN staged_bytes INTEGER CHECK (staged_bytes BETWEEN 0 AND total_size);

-- A folder or account deletion can cascade before the upload worker sees it.
CREATE TABLE upload_staging_cleanup (upload_id TEXT PRIMARY KEY) WITHOUT ROWID;

CREATE TRIGGER queue_upload_staging_cleanup
AFTER DELETE ON upload_sessions
BEGIN
    INSERT OR IGNORE INTO upload_staging_cleanup (upload_id) VALUES (OLD.id);
END;
