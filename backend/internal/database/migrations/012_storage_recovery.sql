-- Existing JPEGs were generated from a mutable path. Rebuild them from an indexed revision.
UPDATE nodes SET thumb_status='PENDING' WHERE type='FILE' AND thumb_status='READY';

-- Keep a durable removal request until both the physical content and the catalog are clean.
CREATE TABLE pending_trash_purges (
    node_id TEXT PRIMARY KEY REFERENCES nodes(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE
);
