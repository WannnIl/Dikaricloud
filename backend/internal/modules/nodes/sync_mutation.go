package nodes

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"dikaricloud/backend/internal/middleware"
	"dikaricloud/backend/internal/modules/audit"
	"dikaricloud/backend/internal/pkg/response"
	"dikaricloud/backend/internal/pkg/syncmutation"
	"dikaricloud/backend/internal/storage"
)

func (h *Handler) SyncMutation(w http.ResponseWriter, r *http.Request) {
	var req syncmutation.Request
	if err := response.DecodeJSON(w, r, &req, 32<<10); err != nil {
		response.BadRequest(w, "INVALID_JSON", err.Error())
		return
	}
	hash, err := hex.DecodeString(req.Version)
	if err != nil || len(hash) != 32 || req.ID == "" || !validMutationPath(req.Path) ||
		(req.Action != "trash" && req.Action != "move") ||
		(req.Action == "trash" && (req.Destination != "" || req.ParentID != "")) ||
		(req.Action == "move" && (!validMutationPath(req.Destination) || req.Destination == req.Path)) {
		response.BadRequest(w, "INVALID_SYNC_CONDITION", "Syarat perubahan lokasi tidak valid.")
		return
	}
	u := middleware.CurrentUser(r)
	if err := h.svc.syncMutation(r.Context(), u.ID, req); err != nil {
		h.writeServiceErr(w, err)
		return
	}
	h.audit.Log(r.Context(), audit.Entry{ActorUserID: &u.ID, Action: "SYNC_" + strings.ToUpper(req.Action),
		TargetType: "NODE", TargetID: req.ID, IPAddress: middleware.ClientIP(r), UserAgent: r.UserAgent(), Metadata: map[string]any{"path": req.Path, "destination": req.Destination}})
	response.JSON(w, http.StatusOK, map[string]string{"id": req.ID})
}

func validMutationPath(rel string) bool {
	for _, p := range strings.Split(rel, "/") {
		if v, err := storage.ValidateName(p); err != nil || v != p {
			return false
		}
	}
	return true
}

func (s *Service) syncMutation(ctx context.Context, user string, req syncmutation.Request) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// A writer lock precedes every metadata check and the physical move. A concurrent
	// server writer must commit either before this snapshot or after this move.
	result, err := tx.ExecContext(ctx, `UPDATE nodes SET updated_at=updated_at WHERE user_id=? AND id=? AND rel_path=? AND is_trashed=0`, user, req.ID, req.Path)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return ErrNodeChanged
	}
	entries, err := mutationEntries(ctx, tx, user, req.ID, req.Path)
	if err != nil {
		return err
	}
	if len(entries) == 0 || syncmutation.Version(entries) != req.Version {
		return ErrNodeChanged
	}
	isFolder := entries[0].Kind == "FOLDER" // Version sorts the root first.
	src, err := storage.ResolveUserFile(s.cfg.DataDir, user, req.Path)
	if err != nil {
		return err
	}
	var dst string
	now := time.Now().UTC().Format(time.RFC3339)
	if req.Action == "trash" {
		dst, err = storage.ResolveUserTrash(s.cfg.DataDir, user, req.ID)
		if err == nil {
			err = MarkTrashed(ctx, tx, user, req.ID, req.Path, isFolder, now)
		}
	} else {
		dst, err = storage.ResolveUserFile(s.cfg.DataDir, user, req.Destination)
		if err == nil {
			err = moveSyncNode(ctx, tx, user, req, isFolder, now)
		}
	}
	if err != nil {
		return err
	}
	// A file left on disk outside the index must also survive. Case-only renames
	// can resolve to the same directory entry on a case-insensitive filesystem.
	if existing, err := os.Lstat(dst); err == nil {
		source, statErr := os.Lstat(src)
		if statErr != nil || req.Action != "move" || !strings.EqualFold(req.Path, req.Destination) || !os.SameFile(existing, source) {
			return ErrNameConflict
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err = storage.AtomicMove(src, dst); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return errors.Join(err, storage.AtomicMove(dst, src))
	}
	return nil
}

func mutationEntries(ctx context.Context, tx *sql.Tx, user, id, root string) ([]syncmutation.Entry, error) {
	rows, err := tx.QueryContext(ctx, `WITH RECURSIVE tree(id,rel_path,type,sha256,size_bytes) AS (
		SELECT id,rel_path,type,sha256,size_bytes FROM nodes WHERE user_id=? AND id=? AND is_trashed=0
		UNION ALL SELECT n.id,n.rel_path,n.type,n.sha256,n.size_bytes FROM nodes n JOIN tree t ON n.parent_id=t.id WHERE n.user_id=? AND n.is_trashed=0)
		SELECT id,rel_path,type,sha256,size_bytes FROM tree`, user, id, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []syncmutation.Entry
	for rows.Next() {
		var item syncmutation.Entry
		var full string
		if err := rows.Scan(&item.ID, &full, &item.Kind, &item.SHA256, &item.Size); err != nil {
			return nil, err
		}
		if item.ID != id {
			var ok bool
			if item.Path, ok = strings.CutPrefix(full, root+"/"); !ok {
				return nil, ErrNodeChanged
			}
		}
		entries = append(entries, item)
	}
	return entries, rows.Err()
}

func moveSyncNode(ctx context.Context, tx *sql.Tx, user string, req syncmutation.Request, folder bool, now string) error {
	if folder && strings.HasPrefix(req.Destination, req.Path+"/") {
		return ErrCyclicMove
	}
	var parent *string
	var parentPath string
	if req.ParentID != "" {
		err := tx.QueryRowContext(ctx, `SELECT rel_path FROM nodes WHERE user_id=? AND id=? AND type='FOLDER' AND is_trashed=0`, user, req.ParentID).Scan(&parentPath)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNodeChanged
		}
		if err != nil {
			return err
		}
		parent = &req.ParentID
	}
	name := path.Base(req.Destination)
	if path.Join(parentPath, name) != req.Destination {
		return ErrNodeChanged
	}
	if err := checkSiblingConflict(ctx, tx, user, parent, name, req.ID); err != nil {
		return err
	}
	ext := ""
	if !folder {
		ext = strings.ToLower(path.Ext(name))
	}
	if _, err := tx.ExecContext(ctx, `UPDATE nodes SET parent_id=?,name=?,rel_path=?,extension=?,updated_at=? WHERE user_id=? AND id=?`, parent, name, req.Destination, ext, now, user, req.ID); err != nil {
		return err
	}
	if folder {
		return updateDescendantPaths(ctx, tx, user, req.ID, req.Destination, now)
	}
	return nil
}

// MarkTrashed records a recoverable Trash root and its descendants in the current
// transaction. Both the web Trash command and conditional sync use this layout.
func MarkTrashed(ctx context.Context, tx *sql.Tx, user, id, relPath string, folder bool, now string) error {
	result, err := tx.ExecContext(ctx, `UPDATE nodes SET is_trashed=1,trash_root_item=1,trashed_at=?,
		orig_parent_id=parent_id,orig_path=rel_path,parent_id=NULL,updated_at=?
		WHERE id=? AND user_id=? AND is_trashed=0 AND rel_path=?`, now, now, id, user, relPath)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return ErrNodeChanged
	}
	if !folder {
		return nil
	}
	_, err = tx.ExecContext(ctx, `WITH RECURSIVE subtree(id) AS (
		SELECT id FROM nodes WHERE parent_id=? AND user_id=? AND is_trashed=0
		UNION ALL SELECT c.id FROM nodes c JOIN subtree p ON c.parent_id=p.id WHERE c.user_id=? AND c.is_trashed=0)
		UPDATE nodes SET is_trashed=1,trash_root_item=0,trashed_at=?,orig_path=rel_path,updated_at=? WHERE id IN (SELECT id FROM subtree)`, id, user, user, now, now)
	return err
}
