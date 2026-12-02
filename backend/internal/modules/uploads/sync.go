package uploads

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"

	"dikaricloud/backend/internal/middleware"
	"dikaricloud/backend/internal/modules/nodes"
	"dikaricloud/backend/internal/pkg/response"
	"github.com/go-chi/chi/v5"
)

var (
	errSyncConflict = errors.New("tujuan sinkronisasi telah berubah; muat ulang sebelum mencoba lagi")
	errSyncDigest   = errors.New("isi unggahan berbeda dari file yang akan disinkronkan")
)

type syncCondition struct {
	ExpectedPath   string `json:"expectedPath"`
	ExpectedNodeID string `json:"expectedNodeId"`
	ExpectedSHA256 string `json:"expectedSha256"`
	SHA256         string `json:"sha256"`
}

func isSHA256(value string) bool {
	if len(value) != 2*sha256.Size {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func (c syncCondition) fingerprint() string {
	data, _ := json.Marshal(c)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// check runs while the publisher holds the SQLite writer lock and before any file is moved.
func (c syncCondition) check(p *publisher, parent destination, name string) error {
	if path.Join(parent.rel, name) != c.ExpectedPath {
		return errSyncConflict
	}
	var id, digest, rel, kind string
	err := p.tx.QueryRowContext(p.ctx, `SELECT id,sha256,rel_path,type FROM nodes WHERE user_id=?
        AND COALESCE(parent_id,'ROOT')=COALESCE(?,'ROOT') AND name=? COLLATE NOCASE AND is_trashed=0`,
		p.userID, parent.id, name).Scan(&id, &digest, &rel, &kind)
	if errors.Is(err, sql.ErrNoRows) {
		if c.ExpectedNodeID != "" {
			return errSyncConflict
		}
		return nil
	}
	if err != nil {
		return err
	}
	if id != c.ExpectedNodeID || digest != c.ExpectedSHA256 || kind != "FILE" || rel != c.ExpectedPath {
		return errSyncConflict
	}
	return nil
}

func (s *Service) completedNode(ctx context.Context, userID, nodeID string, c *syncCondition) (*nodes.Node, error) {
	node, err := s.nodesSvc.GetActiveNode(ctx, userID, nodeID)
	if err == nil && c != nil && (node.SHA256 != c.SHA256 || node.RelPath != c.ExpectedPath) {
		return nil, errSyncConflict
	}
	return node, err
}

// SyncComplete never renames around a collision or overwrites a different version.
func (h *Handler) SyncComplete(w http.ResponseWriter, r *http.Request) {
	var c syncCondition
	if err := response.DecodeJSON(w, r, &c, 8*1024); err != nil {
		response.BadRequest(w, "INVALID_JSON", err.Error())
		return
	}
	if c.ExpectedPath == "" || !isSHA256(c.SHA256) ||
		(c.ExpectedNodeID == "") != (c.ExpectedSHA256 == "") ||
		(c.ExpectedSHA256 != "" && !isSHA256(c.ExpectedSHA256)) {
		response.BadRequest(w, "INVALID_SYNC_CONDITION", "Lokasi, identitas versi, atau SHA-256 tidak valid.")
		return
	}
	policy := "rename"
	if c.ExpectedNodeID != "" {
		policy = "overwrite"
	}
	node, err := h.svc.completeUpload(r.Context(), middleware.CurrentUser(r).ID, chi.URLParam(r, "uploadId"), policy, &c)
	h.writeCompleted(w, r, node, err)
}
