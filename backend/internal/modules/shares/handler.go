package shares

import (
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"dikaricloud/backend/internal/config"
	"dikaricloud/backend/internal/media"
	"dikaricloud/backend/internal/middleware"
	"dikaricloud/backend/internal/modules/audit"
	"dikaricloud/backend/internal/modules/nodes"
	"dikaricloud/backend/internal/pkg/response"
	"dikaricloud/backend/internal/storage"
)

const guestShareTTL = 12 * time.Hour

type Handler struct {
	svc    *Service
	cfg    *config.Config
	thumbs *media.ThumbnailService
	audit  *audit.Service
}

func NewHandler(svc *Service, cfg *config.Config, thumbs *media.ThumbnailService, auditSvc *audit.Service) *Handler {
	return &Handler{
		svc:    svc,
		cfg:    cfg,
		thumbs: thumbs,
		audit:  auditSvc,
	}
}

func shareCookieName(shareID string) string {
	return "dikaricloud_sh_" + shareID[:8]
}

// --- Authenticated User Endpoints ---

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	items, err := h.svc.ListUserShares(r.Context(), u.ID)
	if err != nil {
		response.InternalError(w)
		return
	}
	response.JSON(w, http.StatusOK, items)
}

func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	var req CreateShareInput
	if err := response.DecodeJSON(w, r, &req, 16*1024); err != nil {
		response.BadRequest(w, "INVALID_JSON", err.Error())
		return
	}

	created, err := h.svc.CreateShare(r.Context(), u.ID, req)
	if err != nil {
		if errors.Is(err, nodes.ErrNodeNotFound) {
			response.NotFound(w, err.Error())
			return
		}
		response.ValidationError(w, err.Error(), nil)
		return
	}

	h.audit.Log(r.Context(), audit.Entry{
		ActorUserID: &u.ID,
		Action:      "SHARE_CREATE",
		TargetType:  "SHARE",
		TargetID:    created.ID,
		IPAddress:   middleware.ClientIP(r),
		UserAgent:   r.UserAgent(),
		Metadata: map[string]any{
			"nodeId":      created.NodeID,
			"nodeName":    created.NodeName,
			"permission":  created.Permission,
			"hasPassword": created.HasPassword,
			"expiresAt":   created.ExpiresAt,
		},
	})

	response.JSON(w, http.StatusCreated, created)
}

func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	shareID := chi.URLParam(r, "id")
	var req UpdateShareInput
	if err := response.DecodeJSON(w, r, &req, 16*1024); err != nil {
		response.BadRequest(w, "INVALID_JSON", err.Error())
		return
	}

	updated, err := h.svc.UpdateShare(r.Context(), u.ID, shareID, req)
	if err != nil {
		if errors.Is(err, ErrShareNotFound) {
			response.NotFound(w, err.Error())
			return
		}
		response.ValidationError(w, err.Error(), nil)
		return
	}

	h.audit.Log(r.Context(), audit.Entry{
		ActorUserID: &u.ID,
		Action:      "SHARE_UPDATE",
		TargetType:  "SHARE",
		TargetID:    updated.ID,
		IPAddress:   middleware.ClientIP(r),
		UserAgent:   r.UserAgent(),
		Metadata: map[string]any{
			"permission":  updated.Permission,
			"hasPassword": updated.HasPassword,
			"isActive":    updated.IsActive,
		},
	})

	response.JSON(w, http.StatusOK, updated)
}

func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	shareID := chi.URLParam(r, "id")

	deleted, err := h.svc.DeleteShare(r.Context(), u.ID, shareID)
	if err != nil {
		response.InternalError(w)
		return
	}
	if !deleted {
		response.NotFound(w, ErrShareNotFound.Error())
		return
	}

	h.audit.Log(r.Context(), audit.Entry{
		ActorUserID: &u.ID,
		Action:      "SHARE_REVOKE",
		TargetType:  "SHARE",
		TargetID:    shareID,
		IPAddress:   middleware.ClientIP(r),
		UserAgent:   r.UserAgent(),
	})

	response.JSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

// --- Public Guest Endpoints ---

func (h *Handler) PublicGet(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	rs, err := h.svc.ResolvePublicShare(r.Context(), token)
	if err != nil {
		h.writePublicErr(w, err)
		return
	}

	if !h.checkGuestUnlocked(r, rs) {
		response.JSON(w, http.StatusOK, PublicShareContent{
			RequiresPassword: true,
			Share: PublicShareInfo{
				Token:         rs.Token,
				Name:          rs.RootNode.Name,
				Type:          rs.RootNode.Type,
				Permission:    rs.Permission,
				HasPassword:   true,
				ExpiresAt:     rs.ExpiresAt,
				MaxDownloads:  rs.MaxDownloads,
				DownloadCount: rs.DownloadCount,
			},
		})
		return
	}

	subFolderID := r.URL.Query().Get("folderId")
	isRootVisit := subFolderID == "" || subFolderID == rs.RootNode.ID

	content, err := h.svc.GetUnlockedShareContent(r.Context(), rs, subFolderID, isRootVisit)
	if err != nil {
		h.writePublicErr(w, err)
		return
	}

	if isRootVisit {
		h.audit.Log(r.Context(), audit.Entry{
			Action:     "SHARE_ACCESS",
			TargetType: "SHARE",
			TargetID:   rs.ID,
			IPAddress:  middleware.ClientIP(r),
			UserAgent:  r.UserAgent(),
			Metadata:   map[string]any{"nodeName": rs.RootNode.Name},
		})
	}

	response.JSON(w, http.StatusOK, content)
}

type unlockRequest struct {
	Password string `json:"password"`
}

func (h *Handler) PublicUnlock(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	rs, err := h.svc.ResolvePublicShare(r.Context(), token)
	if err != nil {
		h.writePublicErr(w, err)
		return
	}

	var req unlockRequest
	if err := response.DecodeJSON(w, r, &req, 8*1024); err != nil {
		response.BadRequest(w, "INVALID_JSON", err.Error())
		return
	}

	grant, exp, err := h.svc.VerifySharePasswordAndSign(rs, req.Password, guestShareTTL)
	if err != nil {
		h.audit.Log(r.Context(), audit.Entry{
			Action:     "SHARE_AUTH_FAILED",
			TargetType: "SHARE",
			TargetID:   rs.ID,
			IPAddress:  middleware.ClientIP(r),
			UserAgent:  r.UserAgent(),
		})
		response.Unauthorized(w, ErrShareWrongPass.Error())
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     shareCookieName(rs.ID),
		Value:    grant,
		Path:     "/api/v1/public/shares/",
		Expires:  exp,
		MaxAge:   int(guestShareTTL.Seconds()),
		HttpOnly: true,
		Secure:   middleware.IsHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})

	response.JSON(w, http.StatusOK, map[string]any{
		"unlocked":  true,
		"grant":     grant,
		"expiresAt": exp.Format(time.RFC3339),
	})
}

func (h *Handler) PublicStream(w http.ResponseWriter, r *http.Request) {
	rs, targetNode, ok := h.resolveUnlockedTarget(w, r)
	if !ok {
		return
	}
	if targetNode.Type != "FILE" {
		response.BadRequest(w, "NOT_A_FILE", "Hanya file yang dapat di-stream.")
		return
	}
	nodes.ServeSafeInlineStream(w, r, h.cfg.DataDir, rs.CreatorID, targetNode.RelPath, targetNode.Name, targetNode.MimeType, targetNode.Extension)
}

func (h *Handler) PublicPreviewText(w http.ResponseWriter, r *http.Request) {
	rs, targetNode, ok := h.resolveUnlockedTarget(w, r)
	if !ok {
		return
	}
	if targetNode.Type != "FILE" {
		response.BadRequest(w, "NOT_A_FILE", "Hanya file yang dapat ditampilkan sebagai teks.")
		return
	}
	nodes.ServeSafePlainTextPreview(w, h.cfg.DataDir, rs.CreatorID, targetNode.RelPath)
}

func (h *Handler) PublicThumbnail(w http.ResponseWriter, r *http.Request) {
	_, targetNode, ok := h.resolveUnlockedTarget(w, r)
	if !ok {
		return
	}
	if targetNode.ThumbStatus != "READY" {
		response.NotFound(w, "Thumbnail belum tersedia.")
		return
	}
	thumbPath := h.thumbs.ThumbPath(targetNode.ID)
	f, err := os.Open(thumbPath)
	if err != nil {
		response.NotFound(w, "Thumbnail tidak ditemukan.")
		return
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		response.NotFound(w, "Thumbnail tidak ditemukan.")
		return
	}

	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; sandbox")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeContent(w, r, targetNode.ID+".jpg", stat.ModTime(), f)
}

func (h *Handler) PublicDownload(w http.ResponseWriter, r *http.Request) {
	rs, targetNode, ok := h.resolveUnlockedTarget(w, r)
	if !ok {
		return
	}
	if rs.Permission != "ALLOW_DOWNLOAD" {
		response.Forbidden(w, "SHARE_VIEW_ONLY", ErrShareViewOnly.Error())
		return
	}
	if rs.MaxDownloads > 0 && rs.DownloadCount >= rs.MaxDownloads {
		h.writePublicErr(w, ErrShareDownloadLimit)
		return
	}

	diskPath, err := storage.ResolveUserFile(h.cfg.DataDir, rs.CreatorID, targetNode.RelPath)
	if err != nil {
		response.Forbidden(w, "PATH_DENIED", err.Error())
		return
	}

	f, err := os.Open(diskPath)
	if err != nil {
		response.NotFound(w, "File tidak ditemukan.")
		return
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil || (targetNode.Type == "FOLDER" && !stat.IsDir()) || (targetNode.Type == "FILE" && !stat.Mode().IsRegular()) {
		response.NotFound(w, "File tidak ditemukan.")
		return
	}

	rng := r.Header.Get("Range")
	startsDownload := targetNode.Type == "FOLDER" || rng == "" || strings.HasPrefix(rng, "bytes=0-")
	if err := h.svc.reserveDownload(r.Context(), rs, startsDownload); err != nil {
		h.writePublicErr(w, err)
		return
	}
	if startsDownload || rs.MaxDownloads > 0 {
		h.audit.Log(r.Context(), audit.Entry{
			Action:     "SHARE_DOWNLOAD",
			TargetType: "SHARE",
			TargetID:   rs.ID,
			IPAddress:  middleware.ClientIP(r),
			UserAgent:  r.UserAgent(),
			Metadata:   map[string]any{"targetName": targetNode.Name, "targetType": targetNode.Type},
		})
	}

	if targetNode.Type == "FOLDER" {
		nodes.SetAttachmentHeaders(w, targetNode.Name+".zip", "application/zip")
		_ = storage.StreamZip(r.Context(), w, []storage.ZipEntry{{
			DiskPath:    diskPath,
			ArchiveName: targetNode.Name,
			IsDir:       true,
		}})
		return
	}

	nodes.SetAttachmentHeaders(w, targetNode.Name, "application/octet-stream")
	http.ServeContent(w, r, targetNode.Name, stat.ModTime(), f)
}

func (h *Handler) resolveUnlockedTarget(w http.ResponseWriter, r *http.Request) (*ResolvedShare, *nodes.Node, bool) {
	token := chi.URLParam(r, "token")
	rs, err := h.svc.ResolvePublicShare(r.Context(), token)
	if err != nil {
		h.writePublicErr(w, err)
		return nil, nil, false
	}
	if !h.checkGuestUnlocked(r, rs) {
		response.Forbidden(w, "SHARE_PASSWORD_REQUIRED", ErrShareAuthRequired.Error())
		return nil, nil, false
	}
	nodeID := r.URL.Query().Get("nodeId")
	target, err := h.svc.ResolveTargetWithinShare(r.Context(), rs, nodeID)
	if err != nil {
		h.writePublicErr(w, err)
		return nil, nil, false
	}
	return rs, target, true
}

func (h *Handler) checkGuestUnlocked(r *http.Request, rs *ResolvedShare) bool {
	if rs.PasswordHash == nil || *rs.PasswordHash == "" {
		return true
	}
	if grant := strings.TrimSpace(r.Header.Get("X-Share-Grant")); grant != "" {
		return h.svc.IsShareUnlocked(rs, grant)
	}
	c, err := r.Cookie(shareCookieName(rs.ID))
	if err != nil {
		return false
	}
	return h.svc.IsShareUnlocked(rs, c.Value)
}

func (h *Handler) writePublicErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrShareExpired):
		response.Error(w, http.StatusGone, "SHARE_EXPIRED", err.Error(), nil)
	case errors.Is(err, ErrShareDownloadLimit):
		response.Error(w, http.StatusGone, "SHARE_DOWNLOAD_LIMIT_REACHED", err.Error(), nil)
	case errors.Is(err, ErrShareNotFound):
		response.NotFound(w, err.Error())
	case errors.Is(err, ErrShareViewOnly):
		response.Forbidden(w, "SHARE_VIEW_ONLY", err.Error())
	case errors.Is(err, nodes.ErrNotAFolder):
		response.ValidationError(w, err.Error(), nil)
	default:
		response.InternalError(w)
	}
}
