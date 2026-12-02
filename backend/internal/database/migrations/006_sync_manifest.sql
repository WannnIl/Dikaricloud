CREATE INDEX IF NOT EXISTS idx_nodes_sync_manifest
    ON nodes(user_id, id) WHERE is_trashed = 0;
