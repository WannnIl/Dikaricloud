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
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	Type         string  `json:"type"`
	SizeBytes    int64   `json:"sizeBytes"`
	MimeType     string  `json:"mimeType"`
	Extension    string  `json:"extension"`
	OrigParentID *string `json:"origParentId"`
	OrigPath     string  `json:"origPath"`
	TrashedAt    string  `json:"trashedAt"`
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

		_, err = tx.ExecContext(ctx, `
			UPDATE nodes
			SET is_trashed = 1, trash_root_item = 1, trashed_at = ?,
			    orig_parent_id = parent_id, orig_path = rel_path, parent_id = NULL, updated_at = ?
			WHERE id = ? AND user_id = ?
		`, now, now, n.ID, userID)
		if err != nil {
			_ = tx.Rollback()
			return trashedCount, err
		}

		if n.Type == "FOLDER" {
			prefix := n.RelPath + "/"
			_, err = tx.ExecContext(ctx, `
				UPDATE nodes
				SET is_trashed = 1, trash_root_item = 0, trashed_at = ?, orig_path = rel_path, updated_at = ?
				WHERE user_id = ? AND is_trashed = 0 AND SUBSTR(rel_path, 1, ?) = ?
			`, now, now, userID, len(prefix), prefix)
			if err != nil {
				_ = tx.Rollback()
				return trashedCount, err
			}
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
		SELECT n.id, n.name, n.type, n.size_bytes, n.mime_type, n.extension,
		       n.orig_parent_id, COALESCE(n.orig_path, n.name), COALESCE(n.trashed_at, n.updated_at)
		FROM nodes n
		WHERE n.user_id = ? AND n.is_trashed = 1 AND n.trash_root_item = 1
		ORDER BY n.trashed_at DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]TrashItem, 0)
	for rows.Next() {
		var it TrashItem
		if err := rows.Scan(
			&it.ID, &it.Name, &it.Type, &it.SizeBytes, &it.MimeType, &it.Extension,
			&it.OrigParentID, &it.OrigPath, &it.TrashedAt,
		); err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for i := range items {
		if items[i].Type == "FOLDER" {
			prefix := items[i].OrigPath + "/"
			var folderBytes int64
			_ = s.db.QueryRowContext(ctx, `
				SELECT COALESCE(SUM(size_bytes), 0)
				FROM nodes
				WHERE user_id = ? AND is_trashed = 1 AND type = 'FILE' AND SUBSTR(orig_path, 1, ?) = ?
			`, userID, len(prefix), prefix).Scan(&folderBytes)
			items[i].SizeBytes = folderBytes
		}
	}

	return items, nil
}

func (s *Service) RestoreNodes(ctx context.Context, userID string, nodeIDs []string) ([]nodes.Node, error) {
	restored := make([]nodes.Node, 0, len(nodeIDs))
	now := time.Now().UTC().Format(time.RFC3339)

	for _, rawID := range nodeIDs {
		nid := strings.TrimSpace(rawID)
		if nid == "" {
			continue
		}

		var name, nodeType, origPath string
		var origParentID *string
		err := s.db.QueryRowContext(ctx, `
			SELECT name, type, orig_parent_id, COALESCE(orig_path, rel_path)
			FROM nodes
			WHERE id = ? AND user_id = ? AND is_trashed = 1 AND trash_root_item = 1
		`, nid, userID).Scan(&name, &nodeType, &origParentID, &origPath)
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
			oldPrefix := origPath + "/"
			newPrefix := newRelPath + "/"
			_, err = tx.ExecContext(ctx, `
				UPDATE nodes
				SET rel_path = ? || SUBSTR(COALESCE(orig_path, rel_path), ?),
				    is_trashed = 0, trash_root_item = 0, trashed_at = NULL, orig_path = NULL, updated_at = ?
				WHERE user_id = ? AND is_trashed = 1 AND SUBSTR(COALESCE(orig_path, rel_path), 1, ?) = ?
			`, newPrefix, len(oldPrefix)+1, now, userID, len(oldPrefix), oldPrefix)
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
	var nodeType, origPath string
	var sizeBytes int64
	err := s.db.QueryRowContext(ctx, `
		SELECT type, size_bytes, COALESCE(orig_path, rel_path)
		FROM nodes
		WHERE id = ? AND user_id = ? AND is_trashed = 1 AND trash_root_item = 1
	`, rootNodeID, userID).Scan(&nodeType, &sizeBytes, &origPath)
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
		prefix := origPath + "/"
		rows, err := s.db.QueryContext(ctx, `
			SELECT id, type, size_bytes
			FROM nodes
			WHERE user_id = ? AND is_trashed = 1 AND SUBSTR(COALESCE(orig_path, rel_path), 1, ?) = ?
		`, userID, len(prefix), prefix)
		if err == nil {
			for rows.Next() {
				var cid, ctype string
				var csize int64
				if rows.Scan(&cid, &ctype, &csize) == nil {
					thumbIDs = append(thumbIDs, cid)
					if ctype == "FILE" {
						freedBytes += csize
					}
				}
			}
			rows.Close()
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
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
