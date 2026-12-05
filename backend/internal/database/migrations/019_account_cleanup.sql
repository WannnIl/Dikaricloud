
CREATE TABLE pending_account_cleanup (
    seq INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('user', 'thumb', 'upload')),
    entry_id TEXT NOT NULL
);

CREATE INDEX idx_pending_account_cleanup_user ON pending_account_cleanup(user_id);
