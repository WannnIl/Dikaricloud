CREATE TABLE sync_manifest_revisions (
    user_id TEXT NOT NULL PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    revision BLOB NOT NULL
) WITHOUT ROWID;

INSERT INTO sync_manifest_revisions (user_id, revision)
    SELECT id, randomblob(16) FROM users;

CREATE TRIGGER nodes_manifest_insert
AFTER INSERT ON nodes WHEN NEW.is_trashed = 0
BEGIN
    INSERT INTO sync_manifest_revisions (user_id, revision) VALUES (NEW.user_id, randomblob(16))
    ON CONFLICT(user_id) DO UPDATE SET revision = excluded.revision;
END;

CREATE TRIGGER nodes_manifest_delete
AFTER DELETE ON nodes
WHEN OLD.is_trashed = 0 AND EXISTS (SELECT 1 FROM users WHERE id = OLD.user_id)
BEGIN
    INSERT INTO sync_manifest_revisions (user_id, revision) VALUES (OLD.user_id, randomblob(16))
    ON CONFLICT(user_id) DO UPDATE SET revision = excluded.revision;
END;

-- Filling an absent legacy hash without a content update does not change the
-- manifest: every served version of that entry already includes its digest.
CREATE TRIGGER nodes_manifest_update
AFTER UPDATE OF id, user_id, rel_path, type, size_bytes, sha256, is_trashed ON nodes
WHEN (NEW.is_trashed = 0 OR OLD.is_trashed = 0) AND (
    NEW.id <> OLD.id OR NEW.user_id <> OLD.user_id OR NEW.rel_path <> OLD.rel_path
    OR NEW.type <> OLD.type OR NEW.size_bytes <> OLD.size_bytes OR NEW.is_trashed <> OLD.is_trashed
    OR (NEW.sha256 <> OLD.sha256 AND (OLD.sha256 <> '' OR NEW.updated_at <> OLD.updated_at))
)
BEGIN
    INSERT INTO sync_manifest_revisions (user_id, revision)
        SELECT id, randomblob(16) FROM users WHERE id IN (OLD.user_id, NEW.user_id)
    ON CONFLICT(user_id) DO UPDATE SET revision = excluded.revision;
END;
