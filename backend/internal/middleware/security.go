package middleware

import (
	"net/http"
	"net/url"
	"strings"

	"dikaricloud/backend/internal/pkg/response"
)

type SecurityConfig struct {
	AllowedOrigins []string
	SessionCookie  string
}

func SecurityHeadersAndCSRF(cfg SecurityConfig) func(http.Handler) http.Handler {
	allowedMap := make(map[string]bool, len(cfg.AllowedOrigins))
	for _, o := range cfg.AllowedOrigins {
		allowedMap[strings.ToLower(strings.TrimRight(strings.TrimSpace(o), "/"))] = true
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("X-Frame-Options", "SAMEORIGIN")
			h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
			h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")

			if IsHTTPS(r) {
				h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
			}

			origin := strings.TrimRight(strings.TrimSpace(r.Header.Get("Origin")), "/")
			if origin != "" && allowedMap[strings.ToLower(origin)] {
				h.Set("Access-Control-Allow-Origin", origin)
				h.Set("Access-Control-Allow-Credentials", "true")
				h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
				h.Set("Access-Control-Allow-Headers", "Content-Type, X-Requested-With, X-Chunk-SHA256")
				h.Set("Vary", "Origin")
			}

			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}

			// Enforce CSRF checks on state-changing API requests when cookies are present
			if strings.HasPrefix(r.URL.Path, "/api/") && isStateChangingMethod(r.Method) && hasAnyCookie(r) {
				if !verifyOriginOrCustomHeader(r, origin, allowedMap) {
					response.Forbidden(w, "CSRF_REJECTED", "Permintaan lintas-origin ditolak demi keamanan sesi (CSRF).")
					return
				}
			}

			next.ServeHTTP(w, r)
		})
	}
}

func isStateChangingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

func hasAnyCookie(r *http.Request) bool {
	return strings.TrimSpace(r.Header.Get("Cookie")) != ""
}

func verifyOriginOrCustomHeader(r *http.Request, origin string, allowedMap map[string]bool) bool {
	if origin != "" {
		if allowedMap[strings.ToLower(origin)] {
			return true
		}
		parsed, err := url.Parse(origin)
		if err != nil || parsed.Host == "" {
			return false
		}
		reqHost := strings.TrimSpace(r.Header.Get("X-Forwarded-Host"))
		if reqHost == "" {
			reqHost = r.Host
		}
		firstHost, _, _ := strings.Cut(reqHost, ",")
		return strings.EqualFold(parsed.Host, strings.TrimSpace(firstHost))
	}

	// If Origin header is omitted (e.g. non-CORS XHR/fetch), require custom X-Requested-With header
	// which HTML <form> cross-site CSRF submissions cannot set.
	return strings.TrimSpace(r.Header.Get("X-Requested-With")) != ""
}
