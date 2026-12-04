package trash

import (
	"errors"
	"net/http"
	"os"
	"strings"

	"github.com/go-chi/chi/v5"

	"dikaricloud/backend/internal/middleware"
	"dikaricloud/backend/internal/modules/audit"
	"dikaricloud/backend/internal/modules/nodes"
	"dikaricloud/backend/internal/pkg/response"
	"dikaricloud/backend/internal/storage"
)

type Handler struct {
	svc   *Service
	audit *audit.Service
}

func NewHandler(svc *Service, auditSvc *audit.Service) *Handler {
	return &Handler{svc: svc, audit: auditSvc}
}

// TrashNodes implements nodes.TrashMover so POST /api/v1/nodes/trash delegates cleanly here.
func (h *Handler) TrashNodes(r *http.Request, userID string, nodeIDs []string) (int, error) {
	count, err := h.svc.TrashNodes(r.Context(), userID, nodeIDs)
	if err != nil {
		return count, err
	}
	h.audit.Log(r.Context(), audit.Entry{
		ActorUserID: &userID,
		Action:      "FILE_TRASH",
		TargetType:  "NODE",
		TargetID:    strings.Join(nodeIDs, ","),
		IPAddress:   middleware.ClientIP(r),
		UserAgent:   r.UserAgent(),
		Metadata:    map[string]any{"count": count},
	})
	return count, nil
}

func (h *Handler) TrashDuplicates(r *http.Request, userID string, copies []nodes.DuplicateCopy) (int, error) {
	count, err := h.svc.TrashDuplicates(r.Context(), userID, copies)
	if count > 0 {
		h.audit.Log(r.Context(), audit.Entry{ActorUserID: &userID, Action: "FILE_TRASH", TargetType: "NODE",
			IPAddress: middleware.ClientIP(r), UserAgent: r.UserAgent(), Metadata: map[string]any{"count": count}})
	}
	return count, err
}

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	items, err := h.svc.ListTrash(r.Context(), u.ID)
	if err != nil {
		response.InternalError(w)
		return
	}
	response.JSON(w, http.StatusOK, items)
}

type restoreRequest struct {
	NodeIDs []string `json:"nodeIds"`
}

func (h *Handler) Restore(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	var req restoreRequest
	if err := response.DecodeJSON(w, r, &req, 128*1024); err != nil {
		response.BadRequest(w, "INVALID_JSON", err.Error())
		return
	}
	if len(req.NodeIDs) == 0 {
		response.BadRequest(w, "EMPTY_SELECTION", "Pilih minimal satu item untuk dipulihkan.")
		return
	}

	restored, err := h.svc.RestoreNodes(r.Context(), u.ID, req.NodeIDs)
	if err != nil {
		if errors.Is(err, nodes.ErrNodeNotFound) {
			response.NotFound(w, err.Error())
			return
		}
		if errors.Is(err, nodes.ErrNodeChanged) {
			response.Conflict(w, "NODE_CHANGED", err.Error())
			return
		}
		response.InternalError(w)
		return
	}

	h.audit.Log(r.Context(), audit.Entry{
		ActorUserID: &u.ID,
		Action:      "FILE_RESTORE",
		TargetType:  "NODE",
		TargetID:    strings.Join(req.NodeIDs, ","),
		IPAddress:   middleware.ClientIP(r),
		UserAgent:   r.UserAgent(),
		Metadata:    map[string]any{"restoredCount": len(restored)},
	})

	response.JSON(w, http.StatusOK, restored)
}

func (h *Handler) DeletePermanent(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	q := r.URL.Query()
	deleteAll := q.Get("all") == "true" || q.Get("all") == "1"

	var ids []string
	if raw := q.Get("ids"); raw != "" {
		for _, p := range strings.Split(raw, ",") {
			if s := strings.TrimSpace(p); s != "" {
				ids = append(ids, s)
			}
		}
	}

	if !deleteAll && len(ids) == 0 {
		response.BadRequest(w, "EMPTY_SELECTION", "Tentukan ids item atau all=true untuk mengosongkan Trash.")
		return
	}

	deletedCount, freedBytes, err := h.svc.DeletePermanent(r.Context(), u.ID, ids, deleteAll)
	if err != nil {
		response.InternalError(w)
		return
	}

	h.audit.Log(r.Context(), audit.Entry{
		ActorUserID: &u.ID,
		Action:      "FILE_DELETE_PERMANENT",
		TargetType:  "NODE",
		TargetID:    strings.Join(ids, ","),
		IPAddress:   middleware.ClientIP(r),
		UserAgent:   r.UserAgent(),
		Metadata: map[string]any{
			"deleteAll":    deleteAll,
			"deletedCount": deletedCount,
			"freedBytes":   freedBytes,
		},
	})

	response.JSON(w, http.StatusOK, map[string]any{
		"deletedCount": deletedCount,
		"freedBytes":   freedBytes,
	})
}

func (h *Handler) resolveFileOrWriteErr(w http.ResponseWriter, r *http.Request) (*TrashedFile, bool) {
	u := middleware.CurrentUser(r)
	file, err := h.svc.ResolveTrashedFile(r.Context(), u.ID, chi.URLParam(r, "id"))
	if err != nil {
		switch {
		case errors.Is(err, nodes.ErrNodeNotFound):
			response.NotFound(w, err.Error())
		case errors.Is(err, storage.ErrPathTraversal):
			response.Forbidden(w, "PATH_DENIED", err.Error())
		default:
			response.InternalError(w)
		}
		return nil, false
	}
	return file, true
}

func (h *Handler) Stream(w http.ResponseWriter, r *http.Request) {
	file, ok := h.resolveFileOrWriteErr(w, r)
	if !ok {
		return
	}
	nodes.ServeSafeInlineStreamFile(w, r, file.DiskPath, file.Name, file.MimeType, file.Extension)
}

func (h *Handler) PreviewText(w http.ResponseWriter, r *http.Request) {
	file, ok := h.resolveFileOrWriteErr(w, r)
	if !ok {
		return
	}
	if !storage.IsTextPreviewable(file.MimeType, file.Extension) {
		response.Error(w, http.StatusUnsupportedMediaType, "UNSUPPORTED_TEXT_PREVIEW", "Format file ini tidak didukung untuk pratinjau teks.", nil)
		return
	}
	nodes.ServeSafePlainTextFile(w, file.DiskPath, r.URL.Query().Get("excerpt") == "1")
}

func (h *Handler) Thumbnail(w http.ResponseWriter, r *http.Request) {
	file, ok := h.resolveFileOrWriteErr(w, r)
	if !ok {
		return
	}
	if file.ThumbStatus != "READY" {
		response.NotFound(w, "Thumbnail belum tersedia untuk file ini.")
		return
	}
	thumbPath := h.svc.ThumbPath(file.ID, file.SHA256)
	fi, err := os.Lstat(thumbPath)
	if err != nil || !fi.Mode().IsRegular() {
		response.NotFound(w, "File thumbnail tidak ditemukan.")
		return
	}
	f, err := os.Open(thumbPath)
	if err != nil {
		response.NotFound(w, "File thumbnail tidak ditemukan.")
		return
	}
	defer f.Close()

	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; sandbox")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, file.ID+".jpg", fi.ModTime(), f)
}
