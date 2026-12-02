CREATE INDEX IF NOT EXISTS idx_active_file_content
    ON nodes(sha256, size_bytes)
    WHERE type = 'FILE' AND is_trashed = 0 AND sha256 != '';
