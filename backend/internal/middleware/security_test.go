package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBrowserOriginsAndProxyAuthority(t *testing.T) {
	check := SecurityHeadersAndCSRF(SecurityConfig{})(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	handler := NewTrustedProxyExtractor([]string{"127.0.0.1"}).Handler(check)
	for _, tc := range []struct {
		name, remote, origin, forwarded string
		want                            int
	}{
		{"same origin", "192.0.2.4", "http://drive.test", "", 200},
		{"different scheme", "192.0.2.4", "https://drive.test", "", 403},
		{"untrusted forwarded host", "192.0.2.4", "https://proxy.test", "proxy.test", 403},
		{"trusted proxy", "127.0.0.1", "https://proxy.test", "proxy.test", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "http://drive.test/api/v1/auth/login", nil)
			req.RemoteAddr = tc.remote + ":1000"
			req.Header.Set("Origin", tc.origin)
			if tc.forwarded != "" {
				req.Header.Set("X-Forwarded-Host", tc.forwarded)
				req.Header.Set("X-Forwarded-Proto", "https")
			}
			resp := httptest.NewRecorder()
			handler.ServeHTTP(resp, req)
			if resp.Code != tc.want {
				t.Fatalf("status %d, want %d", resp.Code, tc.want)
			}
		})
	}
}
