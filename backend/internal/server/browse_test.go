package server_test

import (
	"net/http"
	"testing"
)

func TestDriveAndFolderPickerPagination(t *testing.T) {
	app, ts := setupTestApp(t)
	client := newClient(t)
	_, login := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/auth/login",
		map[string]string{"identifier": "admin", "password": "AdminStrongPass123!"}, nil)
	ownerID := login["data"].(map[string]any)["user"].(map[string]any)["id"]
	// Use matching sort keys on every folder, as happens with size sorting.
	_, err := app.DB.Exec(`
		WITH RECURSIVE nums(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM nums WHERE i < 305)
		INSERT INTO nodes(id, user_id, parent_id, name, type, rel_path, created_at, updated_at)
		SELECT printf('f%03d',i), ?, NULL, printf('Folder %03d',i), 'FOLDER', printf('Folder %03d',i), '', '' FROM nums`, ownerID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = app.DB.Exec(`INSERT INTO nodes(id, user_id, parent_id, name, type, rel_path, created_at, updated_at)
		VALUES ('nested', ?, 'f001', 'Inner', 'FOLDER', 'Folder 001/Inner', '', '')`, ownerID)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, page := range []string{"1", "2", "3", "4"} {
		resp, body := doJSON(t, client, http.MethodGet, ts.URL+"/api/v1/nodes?type=folder&scope=children&sortBy=size&pageSize=100&page="+page, nil, nil)
		if resp.StatusCode != http.StatusOK || body["meta"].(map[string]any)["totalItems"] != float64(305) {
			t.Fatalf("wrong root folder list on page %s", page)
		}
		for _, item := range body["data"].(map[string]any)["items"].([]any) {
			id := item.(map[string]any)["id"].(string)
			if id == "nested" || seen[id] {
				t.Fatalf("unexpected folder %s on page %s", id, page)
			}
			seen[id] = true
		}
	}
	if len(seen) != 305 {
		t.Fatalf("only %d direct children returned", len(seen))
	}
}
