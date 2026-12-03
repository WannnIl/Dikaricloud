package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSPASecurityPolicyOnEntryRoutes(t *testing.T) {
	dist := t.TempDir()
	if err := os.WriteFile(filepath.Join(dist, "index.html"), []byte("<!doctype html>"), 0600); err != nil {
		t.Fatal(err)
	}
	serve := spaOrJSONNotFound(dist)
	for _, route := range []string{"/", "/login", "/s/test-link", "/drive"} {
		t.Run(route, func(t *testing.T) {
			w := httptest.NewRecorder()
			serve(w, httptest.NewRequest(http.MethodGet, route, nil))
			csp := w.Header().Get("Content-Security-Policy")
			if w.Code != http.StatusOK || w.Body.String() != "<!doctype html>" {
				t.Fatalf("SPA entry returned %d %q", w.Code, w.Body.String())
			}
			for _, directive := range []string{"default-src 'self'", "object-src 'self'", "script-src 'self'", "frame-src 'self'", "frame-ancestors 'self'"} {
				if !strings.Contains("; "+csp+";", "; "+directive+";") {
					t.Errorf("missing CSP directive %q", directive)
				}
			}
		})
	}
}
