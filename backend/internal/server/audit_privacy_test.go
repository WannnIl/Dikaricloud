package server_test

import (
	"net/http"
	"strings"
	"testing"
)

func TestAdminAuditOmitsPrivateFileMetadata(t *testing.T) {
	app, server := setupTestApp(t)
	admin := newClient(t)
	base := server.URL + "/api/v1"
	login, _ := doJSON(t, admin, http.MethodPost, base+"/auth/login", map[string]string{"identifier": "admin", "password": "AdminStrongPass123!"}, nil)
	if login.StatusCode != http.StatusOK {
		t.Fatal("login failed")
	}

	if _, err := app.DB.Exec(`INSERT INTO audit_logs (action, target_type, target_id, metadata_json, created_at)
		VALUES ('FOLDER_CREATE','NODE','existing-id','{"name":"private-folder","relPath":"secret/private-folder","count":3}', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	res, body := doJSON(t, admin, http.MethodGet, base+"/admin/audit-logs?action=FOLDER_CREATE", nil, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("audit request failed: %d", res.StatusCode)
	}
	item := body["data"].([]any)[0].(map[string]any)
	metadata := item["metadata"].(map[string]any)
	if item["targetId"] != "existing-id" || metadata["count"] != float64(3) || metadata["name"] != nil || metadata["relPath"] != nil {
		t.Fatalf("unexpected audit metadata: %v", item)
	}
}

func TestPublicShareCookiesHonorSecureMode(t *testing.T) {
	app, server := setupTestApp(t)
	admin := newClient(t)
	base := server.URL + "/api/v1"
	login, _ := doJSON(t, admin, http.MethodPost, base+"/auth/login", map[string]string{"identifier": "admin", "password": "AdminStrongPass123!"}, nil)
	if login.StatusCode != http.StatusOK {
		t.Fatal("login failed")
	}
	nodeID := uploadSmallFile(t, admin, server.URL, "document.txt", []byte("notes"))
	create := func(password string) string {
		t.Helper()
		res, body := doJSON(t, admin, http.MethodPost, base+"/shares", map[string]any{"nodeId": nodeID, "password": password, "maxDownloads": 2}, nil)
		if res.StatusCode != http.StatusCreated {
			t.Fatalf("share creation failed: %d %v", res.StatusCode, body)
		}
		return base + "/public/shares/" + body["data"].(map[string]any)["token"].(string)
	}
	protected, limited := create("ShareExample123!"), create("")
	app.Cfg.SecureCookieMode = "true"
	guest := newClient(t)
	unlock, _ := doJSON(t, guest, http.MethodPost, protected+"/unlock", map[string]string{"password": "ShareExample123!"}, nil)
	transfer, _ := doJSON(t, guest, http.MethodGet, limited+"/download", nil, nil)
	for _, res := range []*http.Response{unlock, transfer} {
		var secure bool
		for _, cookie := range res.Cookies() {
			if strings.HasPrefix(cookie.Name, "dikaricloud_") {
				secure = cookie.Secure && cookie.HttpOnly
			}
		}
		if res.StatusCode != http.StatusOK || !secure {
			t.Errorf("expected a secure HttpOnly guest cookie for %s (HTTP %d)", res.Request.URL.Path, res.StatusCode)
		}
	}
}
