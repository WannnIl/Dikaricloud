package shares

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"dikaricloud/backend/internal/middleware"
	"dikaricloud/backend/internal/modules/nodes"
	"dikaricloud/backend/internal/pkg/id"
)

// ServeContent can return 304, 412, or 416 instead of sending the file.
// Reserve before sending successful headers, after ServeContent's checks.
type transferResponse struct {
	http.ResponseWriter
	reserve func() error
	onError func(error)
	failed  error
}

func (w *transferResponse) WriteHeader(status int) {
	w.Header().Set("Cache-Control", "private, no-store")
	if status == http.StatusOK || status == http.StatusPartialContent {
		if err := w.reserve(); err != nil {
			w.failed = err
			w.Header().Del("Accept-Ranges")
			w.Header().Del("Content-Length")
			w.Header().Del("Content-Range")
			w.Header().Del("ETag")
			w.Header().Del("Last-Modified")
			w.Header().Del("X-Content-SHA256")
			w.Header().Del("X-Preview-Truncated")
			w.onError(err)
			return
		}
	}
	if status != http.StatusOK && status != http.StatusPartialContent {
		w.Header().Del("Content-Disposition")
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *transferResponse) Write(p []byte) (int, error) {
	if w.failed != nil {
		return 0, w.failed
	}
	return w.ResponseWriter.Write(p)
}

func (h *Handler) transferResponse(w http.ResponseWriter, reserve func() error) *transferResponse {
	return &transferResponse{
		ResponseWriter: w,
		reserve:        reserve,
		onError: func(err error) {
			w.Header().Del("Content-Disposition")
			h.writePublicErr(w, err)
		},
	}
}

const previewDownloadTTL = 30 * time.Minute

func previewDownloadCookieName(target *nodes.Node) string {
	return "dikaricloud_preview_" + target.ID
}

func previewDownloadFingerprint(rs *ResolvedShare, target *nodes.Node, nonce string) string {
	passwordHash := ""
	if rs.PasswordHash != nil {
		passwordHash = *rs.PasswordHash
	}
	return transferFingerprint("preview-download:"+nonce+":"+passwordHash, target)
}

func (h *Handler) reservePublicPreview(w http.ResponseWriter, r *http.Request, rs *ResolvedShare, target *nodes.Node, stream bool) error {
	var nonce string
	if rs.Permission == "ALLOW_DOWNLOAD" {
		var err error
		nonce, err = id.NewToken(18)
		if err != nil {
			return err
		}
	}
	if err := h.svc.reservePreviewTransfer(r.Context(), rs); err != nil {
		return err
	}
	if stream {
		h.setTransferCookie(w, r, rs, target, "stream")
	}
	if nonce != "" {
		path := r.URL.EscapedPath()
		path = path[:strings.LastIndex(path, "/")+1] + "download"
		exp := time.Now().Add(previewDownloadTTL)
		http.SetCookie(w, &http.Cookie{
			Name:     previewDownloadCookieName(target),
			Value:    nonce + "." + h.svc.signGuestGrant(rs.ID, previewDownloadFingerprint(rs, target, nonce), exp),
			Path:     path,
			Expires:  exp,
			MaxAge:   int(previewDownloadTTL.Seconds()),
			HttpOnly: true,
			Secure:   h.cfg.UseSecureCookie(middleware.IsHTTPS(r)),
			SameSite: http.SameSiteLaxMode,
		})
	}
	return nil
}

type previewDownloadGrant struct {
	hash    string
	expires int64
}

func (h *Handler) previewDownloadGrant(r *http.Request, rs *ResolvedShare, target *nodes.Node) previewDownloadGrant {
	if r.Method != http.MethodGet || target.Type != "FILE" || rs.Permission != "ALLOW_DOWNLOAD" {
		return previewDownloadGrant{}
	}
	cookie, err := r.Cookie(previewDownloadCookieName(target))
	if err != nil {
		return previewDownloadGrant{}
	}
	nonce, grant, ok := strings.Cut(cookie.Value, ".")
	if !ok || !h.svc.validGrant(rs.ID, previewDownloadFingerprint(rs, target, nonce), grant) {
		return previewDownloadGrant{}
	}
	expires, _ := strconv.ParseInt(strings.Split(grant, ".")[1], 10, 64) // validated by validGrant
	return previewDownloadGrant{hash: id.SHA256Hex(cookie.Value), expires: expires}
}

func (s *Service) redeemPreviewDownload(ctx context.Context, rs *ResolvedShare, grant previewDownloadGrant) (bool, error) {
	if grant.hash == "" {
		return false, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM redeemed_preview_downloads WHERE expires_at <= unixepoch()"); err != nil {
		return false, err
	}
	result, err := tx.ExecContext(ctx, `
		INSERT INTO redeemed_preview_downloads (grant_hash, share_id, expires_at)
		SELECT ?, sh.id, ? FROM shares sh JOIN users u ON u.id=sh.creator_id JOIN nodes n ON n.id=sh.node_id
		WHERE sh.id=? AND sh.is_active=1 AND sh.permission='ALLOW_DOWNLOAD'
		  AND sh.password_hash IS ? AND (sh.expires_at IS NULL OR unixepoch(sh.expires_at)>unixepoch())
		  AND u.is_active=1 AND n.is_trashed=0 AND ?>unixepoch()
		ON CONFLICT(grant_hash) DO NOTHING
	`, grant.hash, grant.expires, rs.ID, rs.PasswordHash, grant.expires)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return count == 1, tx.Commit()
}

func (h *Handler) authorizePublicDownload(ctx context.Context, rs *ResolvedShare, grant previewDownloadGrant, startsDownload bool) error {
	redeemed, err := h.svc.redeemPreviewDownload(ctx, rs, grant)
	if err != nil || redeemed {
		return err
	}
	return h.svc.reserveDownload(ctx, rs, startsDownload)
}
