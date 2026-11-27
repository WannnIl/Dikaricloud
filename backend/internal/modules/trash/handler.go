package trash

import (
	"errors"
	"net/http"
	"strings"

	"dikaricloud/backend/internal/middleware"
	"dikaricloud/backend/internal/modules/audit"
	"dikaricloud/backend/internal/modules/nodes"
	"dikaricloud/backend/internal/pkg/response"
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
