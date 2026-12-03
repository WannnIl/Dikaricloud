package admin

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"dikaricloud/backend/internal/middleware"
	"dikaricloud/backend/internal/modules/audit"
	"dikaricloud/backend/internal/modules/auth"
	"dikaricloud/backend/internal/pkg/response"
)

type Handler struct {
	svc   *Service
	audit *audit.Service
}

func NewHandler(svc *Service, auditSvc *audit.Service) *Handler {
	return &Handler{svc: svc, audit: auditSvc}
}

func (h *Handler) GetStats(w http.ResponseWriter, r *http.Request) {
	stats, err := h.svc.GetStats(r.Context())
	if err != nil {
		response.InternalError(w)
		return
	}
	response.JSON(w, http.StatusOK, stats)
}

func (h *Handler) ListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := h.svc.ListUsers(r.Context())
	if err != nil {
		response.InternalError(w)
		return
	}
	response.JSON(w, http.StatusOK, users)
}

func (h *Handler) CreateUser(w http.ResponseWriter, r *http.Request) {
	actor := middleware.CurrentUser(r)
	var req CreateUserInput
	if err := response.DecodeJSON(w, r, &req, 32*1024); err != nil {
		response.BadRequest(w, "INVALID_JSON", err.Error())
		return
	}

	created, err := h.svc.CreateUser(r.Context(), req)
	if err != nil {
		if auth.WritePasswordBusy(w, err) {
			return
		}
		if errors.Is(err, ErrDuplicateUser) {
			response.Conflict(w, "DUPLICATE_USER", err.Error())
			return
		}
		response.ValidationError(w, err.Error(), nil)
		return
	}

	h.audit.Log(r.Context(), audit.Entry{
		ActorUserID: &actor.ID,
		Action:      "ADMIN_USER_CREATE",
		TargetType:  "USER",
		TargetID:    created.ID,
		IPAddress:   middleware.ClientIP(r),
		UserAgent:   r.UserAgent(),
		Metadata: map[string]any{
			"username":   created.Username,
			"role":       created.Role,
			"quotaBytes": created.QuotaBytes,
		},
	})

	response.JSON(w, http.StatusCreated, created)
}

func (h *Handler) UpdateUser(w http.ResponseWriter, r *http.Request) {
	actor := middleware.CurrentUser(r)
	targetID := chi.URLParam(r, "id")

	var req UpdateUserInput
	if err := response.DecodeJSON(w, r, &req, 32*1024); err != nil {
		response.BadRequest(w, "INVALID_JSON", err.Error())
		return
	}

	updated, err := h.svc.UpdateUser(r.Context(), actor.ID, targetID, req)
	if err != nil {
		if auth.WritePasswordBusy(w, err) {
			return
		}
		switch {
		case errors.Is(err, ErrUserNotFound):
			response.NotFound(w, err.Error())
		case errors.Is(err, ErrDuplicateUser):
			response.Conflict(w, "DUPLICATE_USER", err.Error())
		case errors.Is(err, ErrCannotSelfHarm), errors.Is(err, ErrLastAdmin):
			response.Forbidden(w, "OPERATION_DENIED", err.Error())
		default:
			response.ValidationError(w, err.Error(), nil)
		}
		return
	}

	h.audit.Log(r.Context(), audit.Entry{
		ActorUserID: &actor.ID,
		Action:      "ADMIN_USER_UPDATE",
		TargetType:  "USER",
		TargetID:    updated.ID,
		IPAddress:   middleware.ClientIP(r),
		UserAgent:   r.UserAgent(),
		Metadata: map[string]any{
			"role":       updated.Role,
			"quotaBytes": updated.QuotaBytes,
			"isActive":   updated.IsActive,
		},
	})

	response.JSON(w, http.StatusOK, updated)
}

func (h *Handler) DeleteUser(w http.ResponseWriter, r *http.Request) {
	actor := middleware.CurrentUser(r)
	targetID := chi.URLParam(r, "id")

	if err := h.svc.DeleteUser(r.Context(), actor.ID, targetID); err != nil {
		switch {
		case errors.Is(err, ErrUserNotFound):
			response.NotFound(w, err.Error())
		case errors.Is(err, ErrCannotSelfHarm), errors.Is(err, ErrLastAdmin):
			response.Forbidden(w, "OPERATION_DENIED", err.Error())
		default:
			response.InternalError(w)
		}
		return
	}

	h.audit.Log(r.Context(), audit.Entry{
		ActorUserID: &actor.ID,
		Action:      "ADMIN_USER_DELETE",
		TargetType:  "USER",
		TargetID:    targetID,
		IPAddress:   middleware.ClientIP(r),
		UserAgent:   r.UserAgent(),
	})

	response.JSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (h *Handler) ListAuditLogs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	pageSize, _ := strconv.Atoi(q.Get("pageSize"))

	items, meta, err := h.audit.List(r.Context(), audit.Filter{
		Action:   q.Get("action"),
		UserID:   q.Get("userId"),
		IP:       q.Get("ip"),
		From:     q.Get("from"),
		To:       q.Get("to"),
		Page:     page,
		PageSize: pageSize,
	})
	if err != nil {
		response.InternalError(w)
		return
	}
	for i := range items {
		items[i].Metadata = audit.AdminMetadata(items[i].TargetType, items[i].Metadata)
	}
	response.JSONWithMeta(w, http.StatusOK, items, meta)
}

func (h *Handler) OptimizeDatabase(w http.ResponseWriter, r *http.Request) {
	actor := middleware.CurrentUser(r)
	res, err := h.svc.Optimize(r.Context())
	if err != nil {
		response.InternalError(w)
		return
	}
	h.audit.Log(r.Context(), audit.Entry{
		ActorUserID: &actor.ID,
		Action:      "ADMIN_DB_OPTIMIZE",
		TargetType:  "SYSTEM",
		TargetID:    "sqlite",
		IPAddress:   middleware.ClientIP(r),
		UserAgent:   r.UserAgent(),
		Metadata:    res,
	})
	response.JSON(w, http.StatusOK, res)
}

func (h *Handler) BackupDatabase(w http.ResponseWriter, r *http.Request) {
	actor := middleware.CurrentUser(r)
	info, err := h.svc.CreateBackup(r.Context())
	if err != nil {
		response.InternalError(w)
		return
	}
	h.audit.Log(r.Context(), audit.Entry{
		ActorUserID: &actor.ID,
		Action:      "ADMIN_DB_BACKUP",
		TargetType:  "SYSTEM",
		TargetID:    info.Name,
		IPAddress:   middleware.ClientIP(r),
		UserAgent:   r.UserAgent(),
		Metadata:    map[string]any{"sizeBytes": info.SizeBytes},
	})
	response.JSON(w, http.StatusCreated, info)
}

func (h *Handler) ListInvites(w http.ResponseWriter, r *http.Request) {
	list, err := h.svc.ListInvites(r.Context())
	if err != nil {
		response.InternalError(w)
		return
	}
	response.JSON(w, http.StatusOK, list)
}

func (h *Handler) CreateInvite(w http.ResponseWriter, r *http.Request) {
	actor := middleware.CurrentUser(r)
	var req CreateInviteInput
	if err := response.DecodeJSON(w, r, &req, 16*1024); err != nil {
		response.BadRequest(w, "INVALID_JSON", err.Error())
		return
	}
	created, err := h.svc.CreateInvite(r.Context(), actor.ID, req)
	if err != nil {
		response.ValidationError(w, err.Error(), nil)
		return
	}
	h.audit.Log(r.Context(), audit.Entry{
		ActorUserID: &actor.ID,
		Action:      "ADMIN_INVITE_CREATE",
		TargetType:  "INVITE",
		TargetID:    created.ID,
		IPAddress:   middleware.ClientIP(r),
		UserAgent:   r.UserAgent(),
		Metadata:    map[string]any{"code": created.Code, "maxUses": created.MaxUses, "quotaBytes": created.QuotaBytes},
	})
	response.JSON(w, http.StatusCreated, created)
}

func (h *Handler) UpdateInvite(w http.ResponseWriter, r *http.Request) {
	actor := middleware.CurrentUser(r)
	var req UpdateInviteInput
	if err := response.DecodeJSON(w, r, &req, 16*1024); err != nil {
		response.BadRequest(w, "INVALID_JSON", err.Error())
		return
	}
	updated, err := h.svc.UpdateInvite(r.Context(), chi.URLParam(r, "id"), req)
	if err != nil {
		switch {
		case errors.Is(err, ErrInviteNotFound):
			response.NotFound(w, err.Error())
		case errors.Is(err, ErrInviteSettings), errors.Is(err, ErrInviteUsesLow):
			response.ValidationError(w, err.Error(), nil)
		default:
			response.InternalError(w)
		}
		return
	}
	h.audit.Log(r.Context(), audit.Entry{
		ActorUserID: &actor.ID,
		Action:      "ADMIN_INVITE_UPDATE",
		TargetType:  "INVITE",
		TargetID:    updated.ID,
		IPAddress:   middleware.ClientIP(r),
		UserAgent:   r.UserAgent(),
		Metadata:    map[string]any{"maxUses": updated.MaxUses, "quotaBytes": updated.QuotaBytes, "expiresAt": updated.ExpiresAt, "isActive": updated.IsActive},
	})
	response.JSON(w, http.StatusOK, updated)
}

func (h *Handler) ListInviteRedemptions(w http.ResponseWriter, r *http.Request) {
	redemptions, err := h.svc.ListInviteRedemptions(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		response.InternalError(w)
		return
	}
	response.JSON(w, http.StatusOK, redemptions)
}

func (h *Handler) DeleteInvite(w http.ResponseWriter, r *http.Request) {
	actor := middleware.CurrentUser(r)
	inviteID := chi.URLParam(r, "id")
	deleted, err := h.svc.DeleteInvite(r.Context(), inviteID)
	if err != nil {
		response.InternalError(w)
		return
	}
	if !deleted {
		response.NotFound(w, "Undangan tidak ditemukan.")
		return
	}
	h.audit.Log(r.Context(), audit.Entry{
		ActorUserID: &actor.ID,
		Action:      "ADMIN_INVITE_DELETE",
		TargetType:  "INVITE",
		TargetID:    inviteID,
		IPAddress:   middleware.ClientIP(r),
		UserAgent:   r.UserAgent(),
	})
	response.JSON(w, http.StatusOK, map[string]bool{"deleted": true})
}
