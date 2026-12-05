package trash

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"dikaricloud/backend/internal/config"
	"dikaricloud/backend/internal/media"
	"dikaricloud/backend/internal/modules/nodes"
	"dikaricloud/backend/internal/storage"
)

type TrashItem struct {
	ID                string             `json:"id"`
	Name              string             `json:"name"`
	Type              string             `json:"type"`
	SizeBytes         int64              `json:"sizeBytes"`
	MimeType          string             `json:"mimeType"`
	Extension         string             `json:"extension"`
	OrigParentID      *string            `json:"origParentId"`
	OrigPath          string             `json:"origPath"`
	TrashedAt         string             `json:"trashedAt"`
	UpdatedAt         string             `json:"updatedAt"`
	HasThumbnail      bool               `json:"hasThumbnail"`
	IsSafeStream      bool               `json:"isSafeStream"`
	IsTextPreviewable bool               `json:"isTextPreviewable"`
	FolderCover       *nodes.FolderCover `json:"folderCover,omitempty"`
}

type TrashedFile struct {
	ID          string
	Name        string
	MimeType    string
	Extension   string
	ThumbStatus string
	SHA256      string
	DiskPath    string
}

type Service struct {
	db       *sql.DB
	cfg      *config.Config
	nodesSvc *nodes.Service
	thumbs   *media.ThumbnailService
	stopOnce sync.Once
	wg       sync.WaitGroup
	stopCh   chan struct{}
}

func NewService(db *sql.DB, cfg *config.Config, nodesSvc *nodes.Service, thumbs *media.ThumbnailService) *Service {
	svc := &Service{
		db:       db,
		cfg:      cfg,
		nodesSvc: nodesSvc,
		thumbs:   thumbs,
		stopCh:   make(chan struct{}),
	}
	svc.wg.Add(1)
	go svc.autoPurgeLoop()
	return svc
}

func (s *Service) Stop() {
	s.stopOnce.Do(func() {
		close(s.stopCh)
		s.wg.Wait()
	})
}

func (s *Service) TrashNodes(ctx context.Context, userID string, nodeIDs []string) (int, error) {
	if len(nodeIDs) == 0 {
		return 0, nil
	}

	seen := make(map[string]bool, len(nodeIDs))
	targets := make([]nodes.Node, 0, len(nodeIDs))
	for _, rawID := range nodeIDs {
		nid := strings.TrimSpace(rawID)
		if nid == "" || seen[nid] {
			continue
		}
		seen[nid] = true
		n, err := s.nodesSvc.GetActiveNode(ctx, userID, nid)
		if err != nil {
			return 0, err
		}
		targets = append(targets, *n)
	}

	sort.Slice(targets, func(i, j int) bool {
		return strings.Count(targets[i].RelPath, "/") < strings.Count(targets[j].RelPath, "/")
	})

	topTargets := make([]nodes.Node, 0, len(targets))
	for _, cand := range targets {
		covered := false
		for _, kept := range topTargets {
			if kept.Type == "FOLDER" && strings.HasPrefix(cand.RelPath, kept.RelPath+"/") {
				covered = true
				break
			}
		}
		if !covered {
			topTargets = append(topTargets, cand)
		}
	}

	count := 0
	for _, n := range topTargets {
		if err := s.trashNode(ctx, userID, n, nil); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

func (s *Service) TrashDuplicates(ctx context.Context, userID string, copies []nodes.DuplicateCopy) (int, error) {
	count := 0
	for _, c := range copies {
		n, err := s.nodesSvc.GetActiveNode(ctx, userID, c.ID)
		if errors.Is(err, nodes.ErrNodeNotFound) {
			continue
		}
		if err != nil {
			return count, err
		}
		if n.Type != "FILE" || n.SHA256 != c.SHA256 || c.ID == c.KeeperID {
			continue
		}
		if err := s.trashNode(ctx, userID, *n, &c); err != nil {
			if errors.Is(err, nodes.ErrNodeChanged) {
				continue
			}
			return count, err
		}
		count++
	}
	return count, nil
}

func (s *Service) trashNode(ctx context.Context, userID string, n nodes.Node, copy *nodes.DuplicateCopy) error {
	src, err := storage.ResolveUserFile(s.cfg.DataDir, userID, n.RelPath)
	if err != nil {
		return err
	}
	dst, err := storage.ResolveUserTrash(s.cfg.DataDir, userID, n.ID)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(context.WithoutCancel(ctx), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = nodes.MarkTrashed(ctx, tx, userID, n.ID, n.RelPath, n.Type == "FOLDER", time.Now().UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	if copy != nil {
		var valid bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM nodes candidate JOIN nodes keeper ON keeper.user_id=candidate.user_id
    WHERE candidate.id=? AND candidate.user_id=? AND candidate.sha256=? AND keeper.id=? AND keeper.sha256=candidate.sha256
    AND keeper.size_bytes=candidate.size_bytes AND keeper.is_trashed=0 AND keeper.type='FILE')`,
			n.ID, userID, copy.SHA256, copy.KeeperID).Scan(&valid)
		if err != nil {
			return err
		}
		if !valid {
			return nodes.ErrNodeChanged
		}
	}
	return storage.CommitFileMove(ctx, s.db, tx, s.cfg.DataDir, src, dst)
}

func (s *Service) ListTrash(ctx context.Context, userID string) ([]TrashItem, error) {
	rows, err := s.db.QueryContext(ctx, `
		WITH RECURSIVE subtree(root_id, id, file_bytes) AS (
			SELECT id, id, CASE WHEN type = 'FILE' THEN size_bytes ELSE 0 END
			FROM nodes WHERE user_id = ? AND is_trashed = 1 AND trash_root_item = 1
			UNION ALL
			SELECT p.root_id, c.id, CASE WHEN c.type = 'FILE' THEN c.size_bytes ELSE 0 END
			FROM nodes c JOIN subtree p ON c.parent_id = p.id
			WHERE c.user_id = ? AND c.is_trashed = 1 AND c.trash_root_item = 0
		)
		SELECT n.id, n.name, n.type, totals.size_bytes, n.mime_type, n.extension,
		       n.orig_parent_id, COALESCE(n.orig_path, n.name), COALESCE(n.trashed_at, n.updated_at),
		       n.thumb_status, n.updated_at,
		       `+nodes.FolderCoverSelectSQL+`
		FROM (SELECT root_id, SUM(file_bytes) AS size_bytes FROM subtree GROUP BY root_id) totals
		JOIN nodes n ON n.id = totals.root_id
		`+nodes.FolderCoverJoinSQL("n", 1)+`
		ORDER BY n.trashed_at DESC
	`, userID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]TrashItem, 0)
	for rows.Next() {
		var it TrashItem
		var thumbStatus, coverType, coverExt string
		var cover nodes.FolderCover
		if err := rows.Scan(
			&it.ID, &it.Name, &it.Type, &it.SizeBytes, &it.MimeType, &it.Extension,
			&it.OrigParentID, &it.OrigPath, &it.TrashedAt, &thumbStatus, &it.UpdatedAt,
			&cover.ID, &cover.Name, &cover.UpdatedAt, &coverType, &cover.MimeType, &coverExt, &cover.Ready,
		); err != nil {
			return nil, err
		}
		it.HasThumbnail = thumbStatus == "READY"
		if it.Type == "FILE" {
			it.IsSafeStream = storage.IsSafeInlineStreamMime(it.MimeType, it.Extension)
			it.IsTextPreviewable = storage.IsTextPreviewable(it.MimeType, it.Extension)
		}
		it.FolderCover = nodes.FinalizeFolderCover(cover, coverType, coverExt)
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return items, nil
}

func (s *Service) ThumbPath(nodeID, revision string) string {
	return s.thumbs.ThumbPath(nodeID, revision)
}

func (s *Service) ResolveTrashedFile(ctx context.Context, userID, nodeID string) (*TrashedFile, error) {
	var out TrashedFile
	var parentID *string
	var nodeType string
	var rootFlag int
	err := s.db.QueryRowContext(ctx, `
		SELECT id, parent_id, name, type, mime_type, extension, thumb_status, sha256, trash_root_item
		FROM nodes
		WHERE id = ? AND user_id = ? AND is_trashed = 1
	`, strings.TrimSpace(nodeID), userID).Scan(
		&out.ID, &parentID, &out.Name, &nodeType, &out.MimeType, &out.Extension, &out.ThumbStatus, &out.SHA256, &rootFlag,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nodes.ErrNodeNotFound
	}
	if err != nil {
		return nil, err
	}
	if nodeType != "FILE" {
		return nil, nodes.ErrNodeNotFound
	}

	var relTrashPath string
	if rootFlag == 1 {
		relTrashPath = out.ID
	} else {
		segments := []string{out.Name}
		currParent := parentID
		var rootID string
		for guard := 0; guard < 64; guard++ {
			if currParent == nil || *currParent == "" {
				return nil, nodes.ErrNodeNotFound
			}
			var pid string
			var nextParent *string
			var pname string
			var pRoot int
			err := s.db.QueryRowContext(ctx, `
				SELECT id, parent_id, name, trash_root_item
				FROM nodes
				WHERE id = ? AND user_id = ? AND is_trashed = 1
			`, *currParent, userID).Scan(&pid, &nextParent, &pname, &pRoot)
			if err != nil {
				return nil, nodes.ErrNodeNotFound
			}
			if pRoot == 1 {
				rootID = pid
				break
			}
			segments = append(segments, pname)
			currParent = nextParent
		}
		if rootID == "" {
			return nil, nodes.ErrNodeNotFound
		}
		for i, j := 0, len(segments)-1; i < j; i, j = i+1, j-1 {
			segments[i], segments[j] = segments[j], segments[i]
		}
		relTrashPath = rootID + "/" + strings.Join(segments, "/")
	}

	diskPath, err := storage.ResolveUserTrashPath(s.cfg.DataDir, userID, relTrashPath)
	if err != nil {
		return nil, err
	}
	out.DiskPath = diskPath
	return &out, nil
}

func (s *Service) RestoreNodes(ctx context.Context, userID string, nodeIDs []string) ([]nodes.Node, error) {
	restored := make([]nodes.Node, 0, len(nodeIDs))
	now := time.Now().UTC().Format(time.RFC3339)

	for _, rawID := range nodeIDs {
		nid := strings.TrimSpace(rawID)
		if nid == "" {
			continue
		}

		item, err := s.restoreNode(ctx, userID, nid, now)
		if err != nil {
			return nil, err
		}
		if item != nil {
			restored = append(restored, *item)
		}
	}
	return restored, nil
}

func (s *Service) restoreNode(ctx context.Context, userID, nid, now string) (*nodes.Node, error) {
	tx, err := s.db.BeginTx(context.WithoutCancel(ctx), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	// Lock the catalog before choosing a path so moving or trashing the parent cannot race restore.
	var name, nodeType string
	var origParentID *string
	err = tx.QueryRowContext(ctx, `
		UPDATE nodes SET orig_parent_id = orig_parent_id
		WHERE id = ? AND user_id = ? AND is_trashed = 1 AND trash_root_item = 1
		RETURNING name, type, orig_parent_id
	`, nid, userID).Scan(&name, &nodeType, &origParentID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nodes.ErrNodeNotFound
	}
	if err != nil {
		return nil, err
	}

	var dstParentID *string
	var dstParentRel string
	if origParentID != nil {
		err := tx.QueryRowContext(ctx, `SELECT rel_path FROM nodes
			WHERE id=? AND user_id=? AND type='FOLDER' AND is_trashed=0`, *origParentID, userID).Scan(&dstParentRel)
		switch {
		case err == nil:
			dstParentID = origParentID
		case !errors.Is(err, sql.ErrNoRows):
			return nil, err
		}
	}
	finalName, err := nodes.FindUniqueSiblingName(ctx, tx, userID, dstParentID, name, "Restored")
	if err != nil {
		return nil, err
	}

	newRelPath := finalName
	if dstParentRel != "" {
		newRelPath = dstParentRel + "/" + finalName
	}
	trashDisk, err := storage.ResolveUserTrash(s.cfg.DataDir, userID, nid)
	if err != nil {
		return nil, err
	}
	dstDisk, err := storage.ResolveUserFile(s.cfg.DataDir, userID, newRelPath)
	if err != nil {
		return nil, err
	}

	result, err := tx.ExecContext(ctx, `
		UPDATE nodes
		SET parent_id = ?, name = ?, rel_path = ?, is_trashed = 0, trash_root_item = 0,
		    trashed_at = NULL, orig_parent_id = NULL, orig_path = NULL, updated_at = ?
		WHERE id = ? AND user_id = ? AND is_trashed=1 AND trash_root_item=1
		  AND NOT EXISTS (SELECT 1 FROM pending_trash_purges WHERE node_id=nodes.id)
	`, dstParentID, finalName, newRelPath, now, nid, userID)
	if err != nil {
		return nil, err
	}

	if n, e := result.RowsAffected(); e != nil || n != 1 {
		return nil, nodes.ErrNodeChanged
	}
	if nodeType == "FOLDER" {
		_, err = tx.ExecContext(ctx, `
			WITH RECURSIVE subtree(id, new_path) AS (
				SELECT id, ? || '/' || name
				FROM nodes
				WHERE parent_id = ? AND user_id = ? AND is_trashed = 1 AND trash_root_item = 0
				UNION ALL
				SELECT c.id, p.new_path || '/' || c.name
				FROM nodes c
				JOIN subtree p ON c.parent_id = p.id
				WHERE c.user_id = ? AND c.is_trashed = 1 AND c.trash_root_item = 0
			)
			UPDATE nodes
			SET rel_path = s.new_path,
			    is_trashed = 0, trash_root_item = 0, trashed_at = NULL, orig_path = NULL, updated_at = ?
			FROM subtree s WHERE nodes.id = s.id
		`, newRelPath, nid, userID, userID, now)
		if err != nil {
			return nil, err
		}
	}

	if err := storage.CommitFileMove(ctx, s.db, tx, s.cfg.DataDir, trashDisk, dstDisk); err != nil {
		return nil, fmt.Errorf("restore physical file: %w", err)
	}

	item, _ := s.nodesSvc.GetActiveNode(context.WithoutCancel(ctx), userID, nid)
	return item, nil
}

func (s *Service) DeletePermanent(ctx context.Context, userID string, nodeIDs []string, deleteAll bool) (int, int64, error) {
	if deleteAll {
		rows, err := s.db.QueryContext(ctx, `
			SELECT id FROM nodes WHERE user_id = ? AND is_trashed = 1 AND trash_root_item = 1
		`, userID)
		if err != nil {
			return 0, 0, err
		}
		nodeIDs = nil
		for rows.Next() {
			var nid string
			if rows.Scan(&nid) == nil {
				nodeIDs = append(nodeIDs, nid)
			}
		}
		rows.Close()
	}

	deletedCount := 0
	var totalFreedBytes int64

	for _, rawID := range nodeIDs {
		nid := strings.TrimSpace(rawID)
		if nid == "" {
			continue
		}
		freed, ok, err := s.purgeSingleTrashRoot(ctx, userID, nid)
		if err != nil {
			return deletedCount, totalFreedBytes, err
		}
		if ok {
			deletedCount++
			totalFreedBytes += freed
		}
	}

	return deletedCount, totalFreedBytes, nil
}

func (s *Service) purgeSingleTrashRoot(ctx context.Context, userID, rootNodeID string) (int64, bool, error) {
	// The durable claim excludes restore while deletion is in progress. A crash
	// or partial RemoveAll leaves the indexed subtree and quota available to retry.
	_, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO pending_trash_purges(node_id,user_id)
		SELECT id,user_id FROM nodes WHERE id=? AND user_id=? AND is_trashed=1 AND trash_root_item=1`, rootNodeID, userID)
	if err != nil {
		return 0, false, err
	}
	var pending bool
	if err = s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pending_trash_purges WHERE node_id=? AND user_id=?)", rootNodeID, userID).Scan(&pending); err != nil || !pending {
		return 0, false, err
	}
	trashDisk, err := storage.ResolveUserTrash(s.cfg.DataDir, userID, rootNodeID)
	if err != nil {
		return 0, false, err
	}
	if err = os.RemoveAll(trashDisk); err != nil {
		return 0, false, fmt.Errorf("hapus isi Sampah: %w", err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	r, err := tx.ExecContext(ctx, "DELETE FROM pending_trash_purges WHERE node_id=? AND user_id=?", rootNodeID, userID)
	if err != nil {
		return 0, false, err
	}
	if n, e := r.RowsAffected(); e != nil || n != 1 {
		return 0, false, e
	}
	var nodeType string
	var sizeBytes int64
	err = tx.QueryRowContext(ctx, `
		SELECT type, size_bytes
		FROM nodes
		WHERE id = ? AND user_id = ? AND is_trashed = 1 AND trash_root_item = 1
	`, rootNodeID, userID).Scan(&nodeType, &sizeBytes)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}

	thumbIDs := []string{rootNodeID}
	freedBytes := sizeBytes

	if nodeType == "FOLDER" {
		freedBytes = 0
		rows, qErr := tx.QueryContext(ctx, `
			WITH RECURSIVE subtree(id, type, size_bytes) AS (
				SELECT id, type, size_bytes
				FROM nodes
				WHERE parent_id = ? AND user_id = ? AND is_trashed = 1 AND trash_root_item = 0
				UNION ALL
				SELECT c.id, c.type, c.size_bytes
				FROM nodes c
				JOIN subtree p ON c.parent_id = p.id
				WHERE c.user_id = ? AND c.is_trashed = 1 AND c.trash_root_item = 0
			)
			SELECT id, type, size_bytes FROM subtree
		`, rootNodeID, userID, userID)
		if qErr != nil {
			_ = tx.Rollback()
			return 0, false, qErr
		}
		for rows.Next() {
			var cid, ctype string
			var csize int64
			if scanErr := rows.Scan(&cid, &ctype, &csize); scanErr != nil {
				rows.Close()
				_ = tx.Rollback()
				return 0, false, scanErr
			}
			thumbIDs = append(thumbIDs, cid)
			if ctype == "FILE" {
				freedBytes += csize
			}
		}
		if rowsErr := rows.Err(); rowsErr != nil {
			rows.Close()
			_ = tx.Rollback()
			return 0, false, rowsErr
		}
		rows.Close()
	}

	if _, err := tx.ExecContext(ctx, "DELETE FROM nodes WHERE id = ? AND user_id = ?", rootNodeID, userID); err != nil {
		_ = tx.Rollback()
		return 0, false, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := tx.ExecContext(ctx, `
		UPDATE users
		SET used_bytes = CASE WHEN used_bytes > ? THEN used_bytes - ? ELSE 0 END,
		    updated_at = ?
		WHERE id = ?
	`, freedBytes, freedBytes, now, userID); err != nil {
		_ = tx.Rollback()
		return 0, false, err
	}
	if s.thumbs != nil {
		for _, tid := range thumbIDs {
			if err := s.thumbs.DeleteThumb(tid); err != nil {
				return 0, false, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, false, err
	}

	return freedBytes, true, nil
}

func (s *Service) autoPurgeLoop() {
	defer s.wg.Done()
	s.retryPendingPurges()
	retries := time.NewTicker(5 * time.Minute)
	defer retries.Stop()
	ticker := time.NewTicker(6 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopCh:
			return
		case <-retries.C:
			s.retryPendingPurges()
		case <-ticker.C:
			s.runExpiredTrashPurge()
		}
	}
}

func (s *Service) retryPendingPurges() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	s.purgeQuery(ctx, "SELECT user_id,node_id FROM pending_trash_purges")
}

func (s *Service) runExpiredTrashPurge() {
	if s.cfg.TrashRetentionDays <= 0 {
		return
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -s.cfg.TrashRetentionDays).Format(time.RFC3339)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	s.purgeQuery(ctx, `SELECT user_id,id FROM nodes WHERE is_trashed=1 AND trash_root_item=1 AND trashed_at<=?`, cutoff)
}

func (s *Service) purgeQuery(ctx context.Context, query string, args ...any) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return
	}
	type pair struct{ uid, nid string }
	var expired []pair
	for rows.Next() {
		var p pair
		if rows.Scan(&p.uid, &p.nid) == nil {
			expired = append(expired, p)
		}
	}
	rows.Close()

	for _, p := range expired {
		if _, ok, err := s.purgeSingleTrashRoot(ctx, p.uid, p.nid); err != nil {
			log.Printf("[TRASH-GC] Cleanup pending node=%s: %v", p.nid, err)
		} else if ok {
			log.Printf("[TRASH-GC] Auto-purged expired trash item node=%s user=%s", p.nid, p.uid)
		}
	}
}
