package nodes

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"dikaricloud/backend/internal/media"
	"dikaricloud/backend/internal/pkg/id"
	"dikaricloud/backend/internal/storage"
)

// Stage a shared subtree before publishing it in one move. A failed child leaves
// no destination folder, so a retry can copy the whole selected root safely.
func (s *Service) copySharedFolder(ctx context.Context, userID string, source CopySource, parentID *string, parentRel string) (*Node, error) {
	root := source.Node
	name, err := s.FindUniqueSiblingName(ctx, userID, parentID, root.Name, "Copy")
	if err != nil {
		return nil, err
	}
	rel := name
	if parentRel != "" {
		rel = parentRel + "/" + name
	}
	destination, err := storage.ResolveUserFile(s.cfg.DataDir, userID, rel)
	if err != nil {
		return nil, err
	}

	rows, err := s.db.QueryContext(ctx, `WITH RECURSIVE tree(id) AS (
		SELECT id FROM nodes WHERE user_id=?1 AND id=?2 AND rel_path=?3 AND is_trashed=0
		UNION ALL
		SELECT n.id FROM nodes n JOIN tree ON n.parent_id=tree.id WHERE n.user_id=?1 AND n.is_trashed=0
	) SELECT n.id,n.parent_id,n.name,n.type,n.rel_path,n.size_bytes,n.mime_type,n.extension,n.sha256,n.thumb_status
	FROM tree JOIN nodes n ON n.id=tree.id ORDER BY length(n.rel_path), n.id`, root.UserID, root.ID, root.RelPath)
	if err != nil {
		return nil, err
	}
	var entries []Node
	var totalBytes int64
	for rows.Next() {
		var n Node
		err = rows.Scan(&n.ID, &n.ParentID, &n.Name, &n.Type, &n.RelPath, &n.SizeBytes, &n.MimeType, &n.Extension, &n.SHA256, &n.ThumbStatus)
		if err != nil {
			rows.Close()
			return nil, err
		}
		entries = append(entries, n)
		totalBytes += n.SizeBytes
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 || entries[0].ID != root.ID {
		return nil, ErrNodeChanged
	}

	rootID := id.NewUUID()
	stage := filepath.Join(s.cfg.UploadsDir(), "shared-copy-"+rootID)
	if err := os.Mkdir(stage, 0o750); err != nil {
		return nil, err
	}
	journalOwnsStage := false
	defer func() {
		if !journalOwnsStage {
			_ = os.RemoveAll(stage)
		}
	}()

	for _, n := range entries[1:] {
		suffix, ok := strings.CutPrefix(n.RelPath, root.RelPath+"/")
		if !ok || !filepath.IsLocal(filepath.FromSlash(suffix)) || filepath.ToSlash(filepath.Clean(suffix)) != suffix {
			return nil, ErrNodeChanged
		}
		p := filepath.Join(stage, filepath.FromSlash(suffix))
		if n.Type == "FOLDER" {
			if err := os.Mkdir(p, 0o750); err != nil {
				return nil, err
			}
			continue
		}
		f, err := storage.OpenIndexedFile(ctx, s.db, s.cfg.DataDir, root.UserID, n.ID, n.SHA256, n.RelPath, source.ReadGuard)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNodeChanged
		}
		if err != nil {
			return nil, err
		}
		if err := errors.Join(storage.CopyOpenedFile(f, p), f.Close()); err != nil {
			return nil, err
		}
	}
	if err := storage.SyncStagedTree(stage); err != nil {
		return nil, err
	}

	tx, err := s.db.BeginTx(context.WithoutCancel(ctx), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := ChargeQuota(ctx, tx, userID, totalBytes); err != nil {
		return nil, err
	}
	if err := recheckCopyReadGuard(tx, source); err != nil {
		return nil, err
	}
	if parentID != nil {
		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT 1 FROM nodes
			WHERE id=? AND user_id=? AND rel_path=? AND type='FOLDER' AND is_trashed=0`, parentID, userID, parentRel).Scan(&exists); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, ErrNodeChanged
			}
			return nil, err
		}
	}
	if err := checkSiblingConflict(ctx, tx, userID, parentID, name, ""); err != nil {
		return nil, err
	}

	now := time.Now().UTC().Format(time.RFC3339)
	ids := map[string]string{root.ID: rootID}
	var thumbnails []media.Job
	for _, n := range entries {
		newID, newName, newParent := rootID, name, parentID
		dstRel := rel + strings.TrimPrefix(n.RelPath, root.RelPath)
		if n.ID != root.ID {
			if n.ParentID == nil || ids[*n.ParentID] == "" {
				return nil, ErrNodeChanged
			}
			idOfParent := ids[*n.ParentID]
			newID, newName, newParent = id.NewUUID(), n.Name, &idOfParent
			ids[n.ID] = newID
		}

		result, err := tx.ExecContext(ctx, `INSERT INTO nodes
			(id,user_id,parent_id,name,type,rel_path,size_bytes,mime_type,extension,sha256,created_at,updated_at)
			SELECT ?,?,?,?,?,?,?,?,?,?,?,? FROM nodes
			WHERE id=? AND user_id=? AND is_trashed=0 AND rel_path=? AND size_bytes=? AND sha256=?`,
			newID, userID, newParent, newName, n.Type, dstRel, n.SizeBytes, n.MimeType, n.Extension, n.SHA256, now, now,
			n.ID, root.UserID, n.RelPath, n.SizeBytes, n.SHA256)
		if err != nil {
			return nil, err
		}
		if count, err := result.RowsAffected(); err != nil || count != 1 {
			return nil, errors.Join(ErrNodeChanged, err)
		}
		if s.thumbs != nil && n.Type == "FILE" && (n.ThumbStatus == "READY" || n.ThumbStatus == "PENDING") {
			thumbnails = append(thumbnails, media.Job{NodeID: newID, UserID: userID, Revision: n.SHA256, MimeType: n.MimeType, Ext: n.Extension})
		}
	}

	copied, err := getActiveNode(ctx, tx, userID, rootID)
	if err != nil {
		return nil, err
	}
	journalOwnsStage = true
	if err := storage.CommitStagedTree(ctx, s.db, tx, s.cfg.DataDir, stage, destination); err != nil {
		return nil, err
	}
	for _, job := range thumbnails {
		s.thumbs.Enqueue(job)
	}
	return copied, nil
}
