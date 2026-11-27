-- 002_security_and_performance.sql
ALTER TABLE users ADD COLUMN totp_secret TEXT;
ALTER TABLE users ADD COLUMN totp_enabled INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN totp_recovery_hashes TEXT NOT NULL DEFAULT '[]';
ALTER TABLE users ADD COLUMN failed_login_attempts INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN locked_until TEXT;

ALTER TABLE nodes ADD COLUMN sha256 TEXT NOT NULL DEFAULT '';
ALTER TABLE nodes ADD COLUMN is_starred INTEGER NOT NULL DEFAULT 0;

CREATE INDEX IF NOT EXISTS idx_nodes_sha256
    ON nodes(user_id, is_trashed, sha256)
    WHERE type = 'FILE' AND sha256 != '';

CREATE INDEX IF NOT EXISTS idx_nodes_starred
    ON nodes(user_id, is_trashed, is_starred)
    WHERE is_starred = 1;

ALTER TABLE shares ADD COLUMN max_downloads INTEGER NOT NULL DEFAULT 0;
ALTER TABLE shares ADD COLUMN download_count INTEGER NOT NULL DEFAULT 0;
