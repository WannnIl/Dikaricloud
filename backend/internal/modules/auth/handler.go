package auth

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"dikaricloud/backend/internal/config"
	"dikaricloud/backend/internal/modules/audit"
	"dikaricloud/backend/internal/pkg/response"
)

type RequestContextExtractor struct {
	ClientIP func(*http.Request) string
	IsHTTPS  func(*http.Request) bool
	CurrUser func(*http.Request) *User
	CurrSess func(*http.Request) string
}

type Handler struct {
	svc   *Service
	audit *audit.Service
	cfg   *config.Config
	ext   RequestContextExtractor
}

func NewHandler(svc *Service, auditSvc *audit.Service, cfg *config.Config, ext RequestContextExtractor) *Handler {
	return &Handler{
		svc:   svc,
		audit: auditSvc,
		cfg:   cfg,
		ext:   ext,
	}
}

type loginRequest struct {
	Identifier string `json:"identifier"`
	Username   string `json:"username"`
	Password   string `json:"password"`
	TOTPCode   string `json:"totpCode"`
}

func (h *Handler) Login(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := response.DecodeJSON(w, r, &req, 16*1024); err != nil {
		response.BadRequest(w, "INVALID_JSON", err.Error())
		return
	}
	ident := req.Identifier
	if ident == "" {
		ident = req.Username
	}

	ip := h.ext.ClientIP(r)
	ua := r.UserAgent()

	user, rawToken, expiresAt, err := h.svc.Login(r.Context(), ident, req.Password, req.TOTPCode, ip, ua)
	if err != nil {
		if WritePasswordBusy(w, err) {
			return
		}
		if errors.Is(err, ErrTOTPRequired) {
			response.JSON(w, http.StatusOK, map[string]any{"requiresTwoFactor": true})
			return
		}
		h.audit.Log(r.Context(), audit.Entry{
			Action:     "AUTH_LOGIN_FAILED",
			TargetType: "AUTH",
			TargetID:   ident,
			IPAddress:  ip,
			UserAgent:  ua,
			Metadata:   map[string]any{"reason": err.Error()},
		})
		if errors.Is(err, ErrUserDisabled) {
			response.Forbidden(w, "ACCOUNT_DISABLED", err.Error())
			return
		}
		var lock *accountLockError
		if errors.As(err, &lock) {
			seconds := max(0, int((time.Until(lock.until)+time.Second-1)/time.Second))
			w.Header().Set("Retry-After", strconv.Itoa(seconds))
			response.Error(w, http.StatusLocked, "ACCOUNT_LOCKED", err.Error(), nil)
			return
		}
		if errors.Is(err, ErrInvalidTOTP) {
			response.Unauthorized(w, err.Error())
			return
		}
		response.Unauthorized(w, ErrInvalidCredentials.Error())
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     h.cfg.CookieName,
		Value:    rawToken,
		Path:     "/",
		Expires:  expiresAt,
		MaxAge:   int(time.Until(expiresAt).Seconds()),
		HttpOnly: true,
		Secure:   h.shouldUseSecureCookie(r),
		SameSite: http.SameSiteLaxMode,
	})

	h.audit.Log(r.Context(), audit.Entry{
		ActorUserID: &user.ID,
		Action:      "AUTH_LOGIN_SUCCESS",
		TargetType:  "AUTH",
		TargetID:    user.ID,
		IPAddress:   ip,
		UserAgent:   ua,
	})

	payload := map[string]any{
		"user":        user,
		"storagePool": h.svc.GetStoragePoolInfo(r.Context(), user),
		"expiresAt":   expiresAt.Format(time.RFC3339),
	}
	if wantsExplicitBearerToken(r) {
		payload["token"] = rawToken
	}
	response.JSON(w, http.StatusOK, payload)
}

func (h *Handler) Logout(w http.ResponseWriter, r *http.Request) {
	u := h.ext.CurrUser(r)
	sessID := h.ext.CurrSess(r)
	if sessID != "" {
		if err := h.svc.Logout(r.Context(), sessID); err != nil {
			response.InternalError(w)
			return
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name:     h.cfg.CookieName,
		Value:    "",
		Path:     "/",
		Expires:  time.Unix(0, 0),
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   h.shouldUseSecureCookie(r),
		SameSite: http.SameSiteLaxMode,
	})
	if u != nil {
		h.audit.Log(r.Context(), audit.Entry{
			ActorUserID: &u.ID,
			Action:      "AUTH_LOGOUT",
			TargetType:  "AUTH",
			TargetID:    u.ID,
			IPAddress:   h.ext.ClientIP(r),
			UserAgent:   r.UserAgent(),
		})
	}
	response.JSON(w, http.StatusOK, map[string]bool{"loggedOut": true})
}

func (h *Handler) Me(w http.ResponseWriter, r *http.Request) {
	u := h.ext.CurrUser(r)
	if u == nil {
		response.Unauthorized(w, "")
		return
	}
	response.JSON(w, http.StatusOK, map[string]any{
		"user":           u,
		"storagePool":    h.svc.GetStoragePoolInfo(r.Context(), u),
		"chunkSizeBytes": h.cfg.ChunkSizeBytes,
	})
}

func writeCredentialError(w http.ResponseWriter, err error) bool {
	var lock *accountLockError
	if errors.As(err, &lock) {
		seconds := max(0, int((time.Until(lock.until)+time.Second-1)/time.Second))
		w.Header().Set("Retry-After", strconv.Itoa(seconds))
		response.Error(w, http.StatusLocked, "ACCOUNT_LOCKED", err.Error(), nil)
		return true
	}
	if WritePasswordBusy(w, err) {
		return true
	}
	if errors.Is(err, ErrInvalidCredentials) {
		response.BadRequest(w, "WRONG_CURRENT_PASSWORD", "Password saat ini tidak sesuai.")
		return true
	}
	return false
}

func (h *Handler) UpdateProfile(w http.ResponseWriter, r *http.Request) {
	u := h.ext.CurrUser(r)
	var req struct {
		Profile
		CurrentPassword string `json:"currentPassword"`
	}
	if err := response.DecodeJSON(w, r, &req, 16*1024); err != nil {
		response.BadRequest(w, "INVALID_JSON", err.Error())
		return
	}
	profile, err := h.svc.UpdateProfile(r.Context(), u.ID, req.CurrentPassword, req.Profile)
	if err != nil {
		if writeCredentialError(w, err) {
			return
		}
		switch {
		case errors.Is(err, ErrInvalidProfile):
			response.ValidationError(w, err.Error(), nil)
		case errors.Is(err, ErrDuplicateUser):
			response.Conflict(w, "DUPLICATE_USER", err.Error())
		default:
			response.InternalError(w)
		}
		return
	}
	h.audit.Log(r.Context(), audit.Entry{ActorUserID: &u.ID, Action: "AUTH_PROFILE_UPDATE", TargetType: "USER", TargetID: u.ID, IPAddress: h.ext.ClientIP(r), UserAgent: r.UserAgent()})
	response.JSON(w, http.StatusOK, profile)
}

type changePasswordRequest struct {
	CurrentPassword     string `json:"currentPassword"`
	NewPassword         string `json:"newPassword"`
	RevokeOtherSessions bool   `json:"revokeOtherSessions"`
}

func (h *Handler) ChangePassword(w http.ResponseWriter, r *http.Request) {
	u := h.ext.CurrUser(r)
	sessID := h.ext.CurrSess(r)
	var req changePasswordRequest
	if err := response.DecodeJSON(w, r, &req, 16*1024); err != nil {
		response.BadRequest(w, "INVALID_JSON", err.Error())
		return
	}
	if err := h.svc.ChangePassword(r.Context(), u.ID, sessID, req.CurrentPassword, req.NewPassword, req.RevokeOtherSessions); err != nil {
		if writeCredentialError(w, err) {
			return
		}
		response.ValidationError(w, err.Error(), nil)
		return
	}

	h.audit.Log(r.Context(), audit.Entry{
		ActorUserID: &u.ID,
		Action:      "AUTH_PASSWORD_CHANGE",
		TargetType:  "USER",
		TargetID:    u.ID,
		IPAddress:   h.ext.ClientIP(r),
		UserAgent:   r.UserAgent(),
		Metadata:    map[string]any{"revokeOtherSessions": req.RevokeOtherSessions},
	})

	response.JSON(w, http.StatusOK, map[string]bool{"updated": true})
}

func (h *Handler) ListSessions(w http.ResponseWriter, r *http.Request) {
	u := h.ext.CurrUser(r)
	sessID := h.ext.CurrSess(r)
	items, err := h.svc.ListSessions(r.Context(), u.ID, sessID)
	if err != nil {
		response.InternalError(w)
		return
	}
	response.JSON(w, http.StatusOK, items)
}

func (h *Handler) RevokeSession(w http.ResponseWriter, r *http.Request) {
	u := h.ext.CurrUser(r)
	targetID := chi.URLParam(r, "id")
	deleted, err := h.svc.RevokeSession(r.Context(), u.ID, targetID)
	if err != nil {
		response.InternalError(w)
		return
	}
	if !deleted {
		response.NotFound(w, "Sesi tidak ditemukan.")
		return
	}
	response.JSON(w, http.StatusOK, map[string]bool{"revoked": true})
}

func (h *Handler) SetupTOTP(w http.ResponseWriter, r *http.Request) {
	u := h.ext.CurrUser(r)
	secret, otpauthURL, err := h.svc.SetupTOTP(r.Context(), u.ID, u.Username)
	if err != nil {
		if errors.Is(err, ErrTOTPAlreadyEnabled) {
			response.Conflict(w, "TOTP_ALREADY_ENABLED", err.Error())
			return
		}
		response.InternalError(w)
		return
	}
	response.JSON(w, http.StatusOK, map[string]string{
		"secret":     secret,
		"otpauthUrl": otpauthURL,
	})
}

type totpCodeRequest struct {
	Password string `json:"password"`
	Code     string `json:"code"`
}

func (h *Handler) EnableTOTP(w http.ResponseWriter, r *http.Request) {
	u := h.ext.CurrUser(r)
	var req totpCodeRequest
	if err := response.DecodeJSON(w, r, &req, 8*1024); err != nil {
		response.BadRequest(w, "INVALID_JSON", err.Error())
		return
	}
	codes, err := h.svc.EnableTOTP(r.Context(), u.ID, h.ext.CurrSess(r), req.Password, req.Code)
	if err != nil {
		if WritePasswordBusy(w, err) {
			return
		}
		if errors.Is(err, ErrInvalidCredentials) {
			response.BadRequest(w, "WRONG_PASSWORD", "Kata sandi saat ini wajib diisi dan harus valid.")
			return
		}
		var lock *accountLockError
		if errors.As(err, &lock) {
			seconds := max(0, int((time.Until(lock.until)+time.Second-1)/time.Second))
			w.Header().Set("Retry-After", strconv.Itoa(seconds))
			response.Error(w, http.StatusLocked, "ACCOUNT_LOCKED", err.Error(), nil)
			return
		}
		response.ValidationError(w, err.Error(), nil)
		return
	}
	h.audit.Log(r.Context(), audit.Entry{
		ActorUserID: &u.ID,
		Action:      "AUTH_2FA_ENABLED",
		TargetType:  "USER",
		TargetID:    u.ID,
		IPAddress:   h.ext.ClientIP(r),
		UserAgent:   r.UserAgent(),
	})
	response.JSON(w, http.StatusOK, map[string]any{
		"enabled":       true,
		"recoveryCodes": codes,
	})
}

type disableTOTPRequest struct {
	Password string `json:"password"`
	Code     string `json:"code"`
}

func (h *Handler) DisableTOTP(w http.ResponseWriter, r *http.Request) {
	u := h.ext.CurrUser(r)
	sessID := h.ext.CurrSess(r)
	var req disableTOTPRequest
	if err := response.DecodeJSON(w, r, &req, 8*1024); err != nil {
		response.BadRequest(w, "INVALID_JSON", err.Error())
		return
	}
	if err := h.svc.DisableTOTP(r.Context(), u.ID, sessID, req.Password, req.Code); err != nil {
		var lock *accountLockError
		if errors.As(err, &lock) {
			seconds := max(0, int((time.Until(lock.until)+time.Second-1)/time.Second))
			w.Header().Set("Retry-After", strconv.Itoa(seconds))
			response.Error(w, http.StatusLocked, "ACCOUNT_LOCKED", err.Error(), nil)
			return
		}
		if WritePasswordBusy(w, err) {
			return
		}
		if errors.Is(err, ErrInvalidCredentials) {
			response.BadRequest(w, "WRONG_PASSWORD", "Password tidak sesuai.")
			return
		}
		if errors.Is(err, ErrTOTPRequired) || errors.Is(err, ErrInvalidTOTP) {
			response.BadRequest(w, "INVALID_TOTP", "Kode autentikasi 2FA atau kode pemulihan wajib diisi dan harus valid.")
			return
		}
		response.InternalError(w)
		return
	}
	h.audit.Log(r.Context(), audit.Entry{
		ActorUserID: &u.ID,
		Action:      "AUTH_2FA_DISABLED",
		TargetType:  "USER",
		TargetID:    u.ID,
		IPAddress:   h.ext.ClientIP(r),
		UserAgent:   r.UserAgent(),
	})
	response.JSON(w, http.StatusOK, map[string]bool{"disabled": true})
}

func (h *Handler) GetInvite(w http.ResponseWriter, r *http.Request) {
	code := chi.URLParam(r, "code")
	info, err := h.svc.GetInviteByCode(r.Context(), code)
	if err != nil {
		response.NotFound(w, err.Error())
		return
	}
	response.JSON(w, http.StatusOK, info)
}

func (h *Handler) RegisterInvite(w http.ResponseWriter, r *http.Request) {
	var req RegisterInviteInput
	if err := response.DecodeJSON(w, r, &req, 16*1024); err != nil {
		response.BadRequest(w, "INVALID_JSON", err.Error())
		return
	}
	ip := h.ext.ClientIP(r)
	ua := r.UserAgent()

	user, rawToken, expiresAt, err := h.svc.RegisterWithInvite(r.Context(), req, ip, ua)
	if err != nil {
		if WritePasswordBusy(w, err) {
			return
		}
		switch {
		case errors.Is(err, ErrInviteInvalid):
			response.BadRequest(w, "INVITE_INVALID", err.Error())
		case errors.Is(err, ErrDuplicateUser):
			response.Conflict(w, "DUPLICATE_USER", err.Error())
		default:
			response.ValidationError(w, err.Error(), nil)
		}
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     h.cfg.CookieName,
		Value:    rawToken,
		Path:     "/",
		Expires:  expiresAt,
		MaxAge:   int(time.Until(expiresAt).Seconds()),
		HttpOnly: true,
		Secure:   h.shouldUseSecureCookie(r),
		SameSite: http.SameSiteLaxMode,
	})

	h.audit.Log(r.Context(), audit.Entry{
		ActorUserID: &user.ID,
		Action:      "AUTH_INVITE_REGISTER",
		TargetType:  "USER",
		TargetID:    user.ID,
		IPAddress:   ip,
		UserAgent:   ua,
		Metadata:    map[string]any{"username": user.Username, "inviteCode": req.InviteCode},
	})

	payload := map[string]any{
		"user":        user,
		"storagePool": h.svc.GetStoragePoolInfo(r.Context(), user),
		"expiresAt":   expiresAt.Format(time.RFC3339),
	}
	if wantsExplicitBearerToken(r) {
		payload["token"] = rawToken
	}
	response.JSON(w, http.StatusCreated, payload)
}

func WritePasswordBusy(w http.ResponseWriter, err error) bool {
	if !errors.Is(err, ErrPasswordBusy) {
		return false
	}
	w.Header().Set("Retry-After", "2")
	response.Error(w, http.StatusServiceUnavailable, "PASSWORD_BUSY", err.Error(), nil)
	return true
}

func wantsExplicitBearerToken(r *http.Request) bool {
	return r.Header.Get("X-Dikaricloud-Client") == "sync-desktop"
}

func (h *Handler) shouldUseSecureCookie(r *http.Request) bool {
	return h.cfg.UseSecureCookie(h.ext.IsHTTPS(r))
}
