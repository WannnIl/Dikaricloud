package server_test

import (
	"net/http"
	"testing"
)

func TestCleanupDuplicatesKeepsChangedFiles(t *testing.T) {
	_, ts := setupTestApp(t)
	client := newClient(t)
	base := ts.URL + "/api/v1"
	doJSON(t, client, http.MethodPost, base+"/auth/login", map[string]string{"identifier": "admin", "password": "AdminStrongPass123!"}, nil)
	create := func(name string) map[string]any {
		t.Helper()
		resp, body := doJSON(t, client, http.MethodPost, base+"/nodes/files", map[string]string{"name": name, "content": "same"}, nil)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create %s: %d %v", name, resp.StatusCode, body)
		}
		return body["data"].(map[string]any)
	}
	keeper, edited, extra := create("keep.txt"), create("edited.txt"), create("extra.txt")
	resp, body := doJSON(t, client, http.MethodPut, base+"/nodes/"+edited["id"].(string)+"/content", map[string]any{"content": "new bytes", "expectedSha256": edited["sha256"]}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("edit: %d %v", resp.StatusCode, body)
	}
	cleanup := func(keep, candidate map[string]any) (float64, float64) {
		t.Helper()
		resp, body := doJSON(t, client, http.MethodPost, base+"/nodes/trash", map[string]any{"duplicates": []map[string]any{{"id": candidate["id"], "keeperId": keep["id"], "sha256": keep["sha256"]}}}, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("cleanup: %d %v", resp.StatusCode, body)
		}
		result := body["data"].(map[string]any)
		return result["trashedCount"].(float64), result["skippedCount"].(float64)
	}
	if moved, skipped := cleanup(keeper, edited); moved != 0 || skipped != 1 {
		t.Fatalf("changed file: %v/%v", moved, skipped)
	}
	if moved, skipped := cleanup(keeper, extra); moved != 1 || skipped != 0 {
		t.Fatalf("duplicate: %v/%v", moved, skipped)
	}
	if moved, skipped := cleanup(extra, keeper); moved != 0 || skipped != 1 {
		t.Fatalf("missing keeper: %v/%v", moved, skipped)
	}
}
