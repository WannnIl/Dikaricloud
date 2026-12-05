CREATE TABLE redeemed_preview_downloads (
    grant_hash TEXT PRIMARY KEY,
    share_id TEXT NOT NULL REFERENCES shares(id) ON DELETE CASCADE,
    expires_at INTEGER NOT NULL
) WITHOUT ROWID;

CREATE INDEX idx_redeemed_preview_downloads_expiry ON redeemed_preview_downloads(expires_at);
CREATE INDEX idx_redeemed_preview_downloads_share ON redeemed_preview_downloads(share_id);
