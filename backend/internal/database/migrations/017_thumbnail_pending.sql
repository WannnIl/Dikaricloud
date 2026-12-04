-- Older servers discarded queued thumbnails by returning them to NONE on overflow.
UPDATE nodes SET thumb_status='PENDING'
WHERE type='FILE' AND thumb_status='NONE'
  AND (mime_type IN ('image/jpeg', 'image/png', 'image/webp', 'image/gif', 'image/bmp') OR mime_type LIKE 'video/%');

-- Rows with the same status are ordered by rowid, which permits bounded queue reads.
CREATE INDEX idx_nodes_pending_thumbnails ON nodes(thumb_status)
WHERE type='FILE' AND thumb_status='PENDING';
