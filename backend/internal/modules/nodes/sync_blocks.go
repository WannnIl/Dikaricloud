package nodes

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"

	"dikaricloud/backend/internal/middleware"
	"dikaricloud/backend/internal/pkg/response"
	"dikaricloud/backend/internal/pkg/streamblock"
	"dikaricloud/backend/internal/storage"
	"github.com/go-chi/chi/v5"
)

// Each frame is the SHA-256 recorded for this revision followed by its block.
func (h *Handler) SyncBlocks(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := middleware.CurrentUser(r).ID
	n, err := h.svc.GetActiveNode(ctx, user, chi.URLParam(r, "id"))
	if err != nil {
		h.writeServiceErr(w, err)
		return
	}
	q := r.URL.Query()
	start, e1 := strconv.ParseInt(q.Get("start"), 10, 64)
	count, e2 := strconv.ParseInt(q.Get("count"), 10, 64)
	if n.Type != "FILE" || n.SizeBytes < streamblock.Threshold || e1 != nil || e2 != nil || start < 0 || count < 1 || count > streamblock.MaxRequest || start >= 1+(n.SizeBytes-1)/streamblock.Size || count > 1+(n.SizeBytes-1)/streamblock.Size-start || count > streamblock.PerPage-start%streamblock.PerPage {
		response.BadRequest(w, "INVALID_BLOCK_RANGE", "Rentang blok tidak valid.")
		return
	}
	if n.SHA256 == "" || q.Get("revision") != n.SHA256 {
		h.writeServiceErr(w, ErrNodeChanged)
		return
	}
	filePath, err := storage.ResolveUserFile(h.cfg.DataDir, user, n.RelPath)
	if err != nil {
		h.writeServiceErr(w, err)
		return
	}
	f, stat, err := openRegularFile(filePath)
	if err != nil {
		response.NotFound(w, "File fisik tidak ditemukan.")
		return
	}
	defer f.Close()
	if stat.Size() != n.SizeBytes {
		h.writeServiceErr(w, ErrNodeChanged)
		return
	}
	lookup := func() ([]byte, error) {
		var hashes []byte
		err := h.svc.db.QueryRowContext(ctx, "SELECT substr(hashes,?,?) FROM sync_block_pages WHERE node_id=? AND revision=? AND page=?", 1+(start%streamblock.PerPage)*sha256.Size, count*sha256.Size, n.ID, n.SHA256, start/streamblock.PerPage).Scan(&hashes)
		return hashes, err
	}
	hashes, err := lookup()
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		h.writeServiceErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("ETag", strconv.Quote(n.SHA256))
	length := min(count*streamblock.Size, n.SizeBytes-start*streamblock.Size)
	w.Header().Set("Content-Length", strconv.FormatInt(length+count*sha256.Size, 10))
	if errors.Is(err, sql.ErrNoRows) {
		// Old revisions need one disk scan. Release response headers before it starts.
		w.Header().Set("X-Dikaricloud-Indexing", "1")
		if err := http.NewResponseController(w).Flush(); err != nil {
			return
		}
		select {
		case h.blockIndexSlot <- struct{}{}:
		case <-ctx.Done():
			return
		}
		hashes, err = func() ([]byte, error) {
			defer func() { <-h.blockIndexSlot }()
			hashes, err := lookup()
			if !errors.Is(err, sql.ErrNoRows) {
				return hashes, err
			}
			if err = h.svc.indexExistingFile(ctx, n, f); err != nil {
				return nil, err
			}
			return lookup()
		}()
	}
	if err != nil || int64(len(hashes)) != count*sha256.Size {
		return
	}
	buf := make([]byte, streamblock.Size)
	for i := int64(0); i < count; i++ {
		if ctx.Err() != nil {
			return
		}
		off := (start + i) * streamblock.Size
		data := buf[:min(int64(len(buf)), n.SizeBytes-off)]
		if _, err = f.ReadAt(data, off); err != nil {
			return
		}
		actual := sha256.Sum256(data)
		expected := hashes[i*sha256.Size : (i+1)*sha256.Size]
		if !bytes.Equal(expected, actual[:]) {
			return
		}
		if _, err = w.Write(expected); err != nil {
			return
		}
		if _, err = w.Write(data); err != nil {
			return
		}
	}
}

func (s *Service) indexExistingFile(ctx context.Context, n *Node, f *os.File) error {
	digest, hashes, err := streamblock.Index(ctx, io.NewSectionReader(f, 0, n.SizeBytes))
	if err != nil {
		return err
	}
	if digest != n.SHA256 {
		return ErrNodeChanged
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, "UPDATE nodes SET sha256=sha256 WHERE id=? AND user_id=? AND sha256=? AND size_bytes=? AND is_trashed=0", n.ID, n.UserID, digest, n.SizeBytes)
	if err != nil {
		return err
	}
	if rows, err := result.RowsAffected(); err != nil || rows != 1 {
		return ErrNodeChanged
	}
	if err := streamblock.Save(ctx, tx, n.ID, digest, hashes); err != nil {
		return err
	}
	return tx.Commit()
}
