CREATE TABLE upload_receipts (
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    request_key TEXT NOT NULL,
    fingerprint TEXT NOT NULL,
    node_id TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    PRIMARY KEY (user_id, request_key)
);
CREATE INDEX idx_upload_receipts_expiry ON upload_receipts(expires_at);
