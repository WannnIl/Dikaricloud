package middleware

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"dikaricloud/backend/internal/modules/auth"
	"dikaricloud/backend/internal/pkg/id"
	"dikaricloud/backend/internal/pkg/response"
)

type authCtxKey string

const (
	ctxKeyUser      authCtxKey = "auth_user"
	ctxKeySessionID authCtxKey = "auth_session_id"
	ctxKeyTokenHash authCtxKey = "auth_token_hash"
)

func RequireAuth(cookieName string, authSvc *auth.Service) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var rawToken string
			if authHdr := strings.TrimSpace(r.Header.Get("Authorization")); authHdr != "" {
				if len(authHdr) > 7 && strings.EqualFold(authHdr[:7], "Bearer ") {
					rawToken = strings.TrimSpace(authHdr[7:])
				}
				if rawToken == "" {
					response.Unauthorized(w, "Sesi login tidak ditemukan. Silakan login terlebih dahulu.")
					return
				}
			} else {
				cookie, err := r.Cookie(cookieName)
				if err == nil {
					rawToken = strings.TrimSpace(cookie.Value)
				}
			}
			if rawToken == "" {
				response.Unauthorized(w, "Sesi login tidak ditemukan. Silakan login terlebih dahulu.")
				return
			}

			u, sessID, err := authSvc.AuthenticateToken(r.Context(), rawToken)
			if err != nil {
				if !errors.Is(err, auth.ErrSessionExpired) && !errors.Is(err, auth.ErrUserDisabled) {
					response.InternalError(w)
					return
				}
				response.Unauthorized(w, "Sesi telah berakhir atau tidak valid. Silakan login kembali.")
				return
			}

			ctx := context.WithValue(r.Context(), ctxKeyUser, u)
			ctx = context.WithValue(ctx, ctxKeySessionID, sessID)
			ctx = context.WithValue(ctx, ctxKeyTokenHash, id.SHA256Hex(rawToken))
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := CurrentUser(r)
		if u == nil {
			response.Unauthorized(w, "")
			return
		}
		if u.Role != "ADMIN" {
			response.Forbidden(w, "ADMIN_REQUIRED", "Hanya Administrator yang dapat mengakses halaman ini.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func CurrentUser(r *http.Request) *auth.User {
	if u, ok := r.Context().Value(ctxKeyUser).(*auth.User); ok {
		return u
	}
	return nil
}

func CurrentSessionID(r *http.Request) string {
	if id, ok := r.Context().Value(ctxKeySessionID).(string); ok {
		return id
	}
	return ""
}

func CurrentTokenHash(r *http.Request) string {
	if hash, ok := r.Context().Value(ctxKeyTokenHash).(string); ok {
		return hash
	}
	return ""
}
