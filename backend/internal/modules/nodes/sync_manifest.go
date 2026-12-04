package nodes

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"

	"dikaricloud/backend/internal/middleware"
	"dikaricloud/backend/internal/pkg/response"
	"dikaricloud/backend/internal/storage"
)

type manifestEntry struct {
	ID        string `json:"id"`
	RelPath   string `json:"relPath"`
	Type      string `json:"type"`
	SHA256    string `json:"sha256"`
	SizeBytes int64  `json:"sizeBytes"`
}

type manifestPage struct {
	RootPath   string          `json:"rootPath"`
	Items      []manifestEntry `json:"items"`
	Revision   string          `json:"revision"`
	Unchanged  bool            `json:"unchanged,omitempty"`
	NextCursor string          `json:"nextCursor"`
}

func (h *Handler) SyncManifest(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	limit := 500
	if value := query.Get("limit"); value != "" {
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > 500 {
			response.BadRequest(w, "INVALID_PAGE_SIZE", "Ukuran halaman harus antara 1 dan 500.")
			return
		}
		limit = n
	}
	page, err := h.svc.syncManifest(r.Context(), middleware.CurrentUser(r).ID, query.Get("folderId"), query.Get("after"), query.Get("knownRevision"), limit)
	if err != nil {
		h.writeServiceErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	response.JSON(w, http.StatusOK, page)
}

func (s *Service) syncManifest(ctx context.Context, userID, folderID, after, knownRevision string, limit int) (*manifestPage, error) {
	// The scope and its entries must describe the same snapshot even if the folder is moved.
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	page := manifestPage{}
	query := `SELECT id,rel_path,type,sha256,size_bytes FROM nodes WHERE user_id=? AND is_trashed=0 AND id>?`
	args := []any{userID, after}
	if folderID != "" {
		var kind string
		err := tx.QueryRowContext(ctx, "SELECT type,rel_path FROM nodes WHERE id=? AND user_id=? AND is_trashed=0", folderID, userID).Scan(&kind, &page.RootPath)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNodeNotFound
		}
		if err != nil {
			return nil, err
		}
		if kind != "FOLDER" {
			return nil, ErrNotAFolder
		}
		// Binary prefix matching treats underscores, percent signs and case literally.
		query += " AND instr(rel_path, ?) = 1"
		args = append(args, page.RootPath+"/")
	}
	var stamp []byte
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT revision FROM sync_manifest_revisions WHERE user_id = ?), X'')`, userID).Scan(&stamp); err != nil {
		return nil, err
	}
	// Include the scope because a cached root manifest cannot answer for a subtree.
	hash := sha256.Sum256([]byte(userID + "\x00" + folderID + "\x00" + string(stamp)))
	page.Revision = hex.EncodeToString(hash[:])
	if after == "" && knownRevision == page.Revision {
		page.Items = []manifestEntry{}
		page.Unchanged = true
		return &page, nil
	}

	page.Items = make([]manifestEntry, 0, limit)
	rows, err := tx.QueryContext(ctx, query+" ORDER BY id LIMIT ?", append(args, limit+1)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(page.Items) == limit {
			page.NextCursor = page.Items[limit-1].ID
			break
		}
		var item manifestEntry
		if err := rows.Scan(&item.ID, &item.RelPath, &item.Type, &item.SHA256, &item.SizeBytes); err != nil {
			return nil, err
		}
		page.Items = append(page.Items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	// Release the read transaction before hashing files from before the checksum migration.
	for i := range page.Items {
		entry := &page.Items[i]
		if entry.Type == "FILE" && entry.SHA256 == "" {
			if err := s.populateLegacyDigest(ctx, userID, entry); err != nil {
				return nil, err
			}
		}
	}
	return &page, nil
}
func (s *Service) populateLegacyDigest(ctx context.Context, userID string, item *manifestEntry) error {
	p, err := storage.ResolveUserFile(s.cfg.DataDir, userID, item.RelPath)
	if err != nil {
		return err
	}
	f, before, err := openRegularFile(p)
	if err != nil {
		return err
	}
	defer f.Close()
	sum := sha256.New()
	if before.Size() != item.SizeBytes {
		return ErrNodeChanged
	}
	// Stop disk work if the requesting peer disconnects.
	buf := make([]byte, 128<<10)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := f.Read(buf)
		sum.Write(buf[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	after, err := os.Stat(p)
	if err != nil {
		return err
	}
	if !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return ErrNodeChanged
	}
	digest := hex.EncodeToString(sum.Sum(nil))
	res, err := s.db.ExecContext(ctx, `UPDATE nodes SET sha256=? WHERE id=? AND user_id=? AND rel_path=? AND type='FILE' AND size_bytes=? AND is_trashed=0 AND (sha256='' OR sha256=?)`, digest, item.ID, userID, item.RelPath, item.SizeBytes, digest)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrNodeChanged
	}
	item.SHA256 = digest
	return nil
}
