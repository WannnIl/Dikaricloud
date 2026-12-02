CREATE TABLE sync_block_pages (
    node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    revision TEXT NOT NULL,
    page INTEGER NOT NULL,
    hashes BLOB NOT NULL,
    PRIMARY KEY (node_id, page)
) WITHOUT ROWID;

CREATE TRIGGER clear_obsolete_sync_blocks
AFTER UPDATE OF sha256 ON nodes
WHEN OLD.sha256 IS NOT NEW.sha256
BEGIN
    DELETE FROM sync_block_pages WHERE node_id = NEW.id;
END;
