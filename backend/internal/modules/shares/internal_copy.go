package shares

import (
	"errors"
	"net/http"
	"strings"

	"dikaricloud/backend/internal/middleware"
	"dikaricloud/backend/internal/modules/audit"
	"dikaricloud/backend/internal/modules/nodes"
	"dikaricloud/backend/internal/pkg/response"
)

type sharedItemRef struct {
	ShareID string `json:"shareId"`
	NodeID  string `json:"nodeId"`
}

type copySharedRequest struct {
	nodes.TransferOptions
	Items          []sharedItemRef `json:"items"`
	TargetParentID *string         `json:"targetParentId"`
}

func (h *Handler) SharedCopyAvailability(w http.ResponseWriter, r *http.Request) {
	response.JSON(w, http.StatusOK, map[string]bool{"supported": true, "archiveSupported": true})
}

func (h *Handler) CopySharedWithMe(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := middleware.CurrentUser(r)
	var req copySharedRequest
	if err := response.DecodeJSON(w, r, &req, 128*1024); err != nil {
		response.BadRequest(w, "INVALID_JSON", err.Error())
		return
	}
	if len(req.Items) == 0 {
		response.BadRequest(w, "EMPTY_SELECTION", "Pilih item bersama yang ingin disalin.")
		return
	}

	sources := make([]nodes.CopySource, 0, len(req.Items))
	seen := make(map[string]bool, len(req.Items))
	for _, item := range req.Items {
		if strings.TrimSpace(item.ShareID) == "" || strings.TrimSpace(item.NodeID) == "" {
			response.BadRequest(w, "INVALID_SELECTION", "Item bersama tidak valid.")
			return
		}
		rec, _, _, root, target, err := h.svc.ResolveSharedWithMeTarget(ctx, user.ID, item.ShareID, item.NodeID)
		if err != nil {
			if errors.Is(err, nodes.ErrNodeNotFound) {
				response.NotFound(w, nodes.ErrNodeNotFound.Error())
			} else {
				response.InternalError(w)
			}
			return
		}
		if !seen[target.ID] {
			seen[target.ID] = true
			sources = append(sources, nodes.CopySource{
				Node:      *target,
				ReadGuard: shareReadGuard(ctx, root, rec.ID, user.ID, nil),
			})
		}
	}

	logCopied := func(count int) {
		h.audit.Log(ctx, audit.Entry{
			ActorUserID: &user.ID,
			Action:      "INTERNAL_SHARE_COPY",
			TargetType:  "NODE",
			IPAddress:   middleware.ClientIP(r),
			UserAgent:   r.UserAgent(),
			Metadata:    map[string]any{"count": count, "targetParentId": req.TargetParentID},
		})
	}

	copied, err := h.svc.nodesSvc.CopySourcesTo(ctx, user.ID, sources, req.TargetParentID, req.TransferOptions)
	if err != nil {
		var conflicts nodes.TransferConflicts
		var partial *nodes.PartialCopyError
		switch {
		case errors.As(err, &partial):
			logCopied(len(partial.CompletedSourceIDs))
			response.Error(w, http.StatusConflict, "SHARED_COPY_PARTIAL",
				"Beberapa item sudah disalin. Coba lagi untuk item yang masih tersisa.",
				map[string]any{"completedSourceIds": partial.CompletedSourceIDs})
		case errors.As(err, &conflicts):
			response.Error(w, http.StatusConflict, "NAME_CONFLICT", nodes.ErrNameConflict.Error(), conflicts)
		case errors.Is(err, nodes.ErrNodeNotFound):
			response.NotFound(w, nodes.ErrNodeNotFound.Error())
		case errors.Is(err, nodes.ErrNodeChanged):
			response.Conflict(w, "NODE_CHANGED", nodes.ErrNodeChanged.Error())
		case errors.Is(err, nodes.ErrNameConflict):
			response.Conflict(w, "NAME_CONFLICT", nodes.ErrNameConflict.Error())
		case errors.Is(err, nodes.ErrNotAFolder):
			response.BadRequest(w, "NOT_A_FOLDER", nodes.ErrNotAFolder.Error())
		case errors.Is(err, nodes.ErrQuotaExceeded):
			response.QuotaExceeded(w, nodes.ErrQuotaExceeded.Error())
		default:
			response.InternalError(w)
		}
		return
	}
	logCopied(len(copied))
	response.JSON(w, http.StatusCreated, copied)
}
