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
	DiskPath    string
}

type Service struct {
	db       *sql.DB
	cfg      *config.Config
	nodesSvc *nodes.Service
	thumbs   *media.ThumbnailService
	stopOnce sync.Once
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
	if cfg.TrashRetentionDays > 0 {
		go svc.autoPurgeLoop()
	}
	return svc
}

func (s *Service) Stop() {
	s.stopOnce.Do(func() {
		close(s.stopCh)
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

	now := time.Now().UTC().Format(time.RFC3339)
	trashedCount := 0

	for _, n := range topTargets {
		srcDisk, err := storage.ResolveUserFile(s.cfg.DataDir, userID, n.RelPath)
		if err != nil {
			return trashedCount, err
		}
		trashDisk, err := storage.ResolveUserTrash(s.cfg.DataDir, userID, n.ID)
		if err != nil {
			return trashedCount, err
		}

		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return trashedCount, err
		}

		if err := nodes.MarkTrashed(ctx, tx, userID, n.ID, n.Type == "FOLDER", now); err != nil {
			_ = tx.Rollback()
			return trashedCount, err
		}
		if err := storage.AtomicMove(srcDisk, trashDisk); err != nil {
			_ = tx.Rollback()
			return trashedCount, fmt.Errorf("move to trash: %w", err)
		}

		if err := tx.Commit(); err != nil {
			_ = storage.AtomicMove(trashDisk, srcDisk)
			return trashedCount, err
		}
		trashedCount++
	}

	return trashedCount, nil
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

func (s *Service) ThumbPath(nodeID string) string {
	return s.thumbs.ThumbPath(nodeID)
}

func (s *Service) ResolveTrashedFile(ctx context.Context, userID, nodeID string) (*TrashedFile, error) {
	var out TrashedFile
	var parentID *string
	var nodeType string
	var rootFlag int
	err := s.db.QueryRowContext(ctx, `
		SELECT id, parent_id, name, type, mime_type, extension, thumb_status, trash_root_item
		FROM nodes
		WHERE id = ? AND user_id = ? AND is_trashed = 1
	`, strings.TrimSpace(nodeID), userID).Scan(
		&out.ID, &parentID, &out.Name, &nodeType, &out.MimeType, &out.Extension, &out.ThumbStatus, &rootFlag,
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

		var name, nodeType string
		var origParentID *string
		err := s.db.QueryRowContext(ctx, `
			SELECT name, type, orig_parent_id
			FROM nodes
			WHERE id = ? AND user_id = ? AND is_trashed = 1 AND trash_root_item = 1
		`, nid, userID).Scan(&name, &nodeType, &origParentID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nodes.ErrNodeNotFound
		}
		if err != nil {
			return nil, err
		}

		// Check if original parent still exists and is active; otherwise fall back to user root
		var dstParentID *string
		var dstParentRel string
		if origParentID != nil && *origParentID != "" {
			if pNode, pErr := s.nodesSvc.GetActiveNode(ctx, userID, *origParentID); pErr == nil && pNode.Type == "FOLDER" {
				dstParentID = &pNode.ID
				dstParentRel = pNode.RelPath
			}
		}

		finalName, err := s.nodesSvc.FindUniqueSiblingName(ctx, userID, dstParentID, name, "Restored")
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

		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return nil, err
		}

		_, err = tx.ExecContext(ctx, `
			UPDATE nodes
			SET parent_id = ?, name = ?, rel_path = ?, is_trashed = 0, trash_root_item = 0,
			    trashed_at = NULL, orig_parent_id = NULL, orig_path = NULL, updated_at = ?
			WHERE id = ? AND user_id = ?
		`, dstParentID, finalName, newRelPath, now, nid, userID)
		if err != nil {
			_ = tx.Rollback()
			return nil, err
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
				_ = tx.Rollback()
				return nil, err
			}
		}

		if err := storage.AtomicMove(trashDisk, dstDisk); err != nil {
			_ = tx.Rollback()
			return nil, fmt.Errorf("restore physical file: %w", err)
		}

		if err := tx.Commit(); err != nil {
			_ = storage.AtomicMove(dstDisk, trashDisk)
			return nil, err
		}

		if node, gErr := s.nodesSvc.GetActiveNode(ctx, userID, nid); gErr == nil {
			restored = append(restored, *node)
		}
	}

	return restored, nil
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
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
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
	if err := tx.Commit(); err != nil {
		return 0, false, err
	}

	if trashDisk, err := storage.ResolveUserTrash(s.cfg.DataDir, userID, rootNodeID); err == nil {
		_ = os.RemoveAll(trashDisk)
	}
	if s.thumbs != nil {
		for _, tid := range thumbIDs {
			s.thumbs.DeleteThumb(tid)
		}
	}

	return freedBytes, true, nil
}

func (s *Service) autoPurgeLoop() {
	ticker := time.NewTicker(6 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			s.runExpiredTrashPurge()
		}
	}
}

func (s *Service) runExpiredTrashPurge() {
	if s.cfg.TrashRetentionDays <= 0 {
		return
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -s.cfg.TrashRetentionDays).Format(time.RFC3339)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	rows, err := s.db.QueryContext(ctx, `
		SELECT user_id, id FROM nodes
		WHERE is_trashed = 1 AND trash_root_item = 1 AND trashed_at <= ?
	`, cutoff)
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
		if _, ok, _ := s.purgeSingleTrashRoot(ctx, p.uid, p.nid); ok {
			log.Printf("[TRASH-GC] Auto-purged expired trash item node=%s user=%s", p.nid, p.uid)
		}
	}
}
