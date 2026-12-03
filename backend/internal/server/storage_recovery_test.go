package server_test

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestSharedZipIncludesOnlyIndexedNodes(t *testing.T) {
	app, ts := setupTestApp(t)
	client := newClient(t)
	base := ts.URL + "/api/v1"
	post := func(route string, payload any, want int) map[string]any {
		t.Helper()
		res, body := doJSON(t, client, http.MethodPost, base+route, payload, nil)
		if res.StatusCode != want {
			t.Fatalf("POST %s: %d %v", route, res.StatusCode, body)
		}
		return body["data"].(map[string]any)
	}
	owner := post("/auth/login", map[string]string{"identifier": "admin", "password": "AdminStrongPass123!"}, http.StatusOK)["user"].(map[string]any)["id"].(string)
	folder := post("/nodes/folders", map[string]string{"name": "Reports"}, http.StatusCreated)
	post("/nodes/files", map[string]any{"name": "summary.txt", "content": "Summary", "parentId": folder["id"]}, http.StatusCreated)
	post("/nodes/folders", map[string]any{"name": "Empty", "parentId": folder["id"]}, http.StatusCreated)
	if err := os.WriteFile(filepath.Join(app.Cfg.UsersDir(), owner, "files", "Reports", "local.tmp"), []byte("outside catalog"), 0600); err != nil {
		t.Fatal(err)
	}
	link := post("/shares", map[string]any{"nodeId": folder["id"], "permission": "ALLOW_DOWNLOAD"}, http.StatusCreated)
	resp, err := newClient(t).Get(base + "/public/shares/" + link["token"].(string) + "/download")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatal(resp.StatusCode)
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	expected := map[string]bool{"Reports/": true, "Reports/Empty/": true, "Reports/summary.txt": true}
	for _, file := range reader.File {
		if !expected[file.Name] {
			t.Fatalf("unexpected archive entry %q", file.Name)
		}
		delete(expected, file.Name)
	}
	if len(expected) > 0 {
		t.Fatalf("missing archive entries: %v", expected)
	}
}

func TestPurgeRetainsPendingRecordUntilCleanupSucceeds(t *testing.T) {
	app, ts := setupTestApp(t)
	client := newClient(t)
	base := ts.URL + "/api/v1"
	doJSON(t, client, http.MethodPost, base+"/auth/login", map[string]string{"identifier": "admin", "password": "AdminStrongPass123!"}, nil)
	nodeID := uploadSmallFile(t, client, ts.URL, "notes.txt", []byte("hello"))
	res, _ := doJSON(t, client, http.MethodPost, base+"/nodes/trash", map[string]any{"nodeIds": []string{nodeID}}, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("trash returned %d", res.StatusCode)
	}
	// A non-empty directory where a legacy cache file should be makes cleanup fail on every platform.
	cache := filepath.Join(app.Cfg.ThumbsDir(), nodeID+".jpg")
	if err := os.Mkdir(cache, 0700); err != nil {
		t.Fatal(err)
	}
	blocker := filepath.Join(cache, "blocked")
	if err := os.WriteFile(blocker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	res, _ = doJSON(t, client, http.MethodDelete, base+"/trash?ids="+nodeID, nil, nil)
	if res.StatusCode != http.StatusInternalServerError {
		t.Fatalf("purge reported %d despite failed cleanup", res.StatusCode)
	}
	var claims, remaining int
	if err := app.DB.QueryRow(`SELECT (SELECT COUNT(*) FROM pending_trash_purges WHERE node_id = ?),
		(SELECT COUNT(*) FROM nodes WHERE id = ?)`, nodeID, nodeID).Scan(&claims, &remaining); err != nil || claims != 1 || remaining != 1 {
		t.Fatalf("purge lost its retry record: %d, %d, %v", claims, remaining, err)
	}
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	res, body := doJSON(t, client, http.MethodDelete, base+"/trash?ids="+nodeID, nil, nil)
	if res.StatusCode != http.StatusOK || body["data"].(map[string]any)["freedBytes"] != float64(5) {
		t.Fatalf("purge retry failed: %d %v", res.StatusCode, body)
	}
	if err := app.DB.QueryRow("SELECT COUNT(*) FROM pending_trash_purges WHERE node_id = ?", nodeID).Scan(&claims); err != nil || claims != 0 {
		t.Fatalf("successful purge left a retry entry: %d %v", claims, err)
	}
}
