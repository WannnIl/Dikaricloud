package server_test

import (
	"io"
	"net/http"
	"testing"
)

func TestDriveTransferConflicts(t *testing.T) {
	_, ts := setupTestApp(t)
	client := newClient(t)
	base := ts.URL + "/api/v1"
	post := func(path string, payload any, status int) map[string]any {
		t.Helper()
		res, body := doJSON(t, client, http.MethodPost, base+path, payload, nil)
		if res.StatusCode != status {
			t.Fatalf("%s got %d want %d: %v", path, res.StatusCode, status, body)
		}
		return body
	}
	post("/auth/login", map[string]string{"identifier": "admin", "password": "AdminStrongPass123!"}, http.StatusOK)
	folder := post("/nodes/folders", map[string]string{"name": "Destination"}, http.StatusCreated)["data"].(map[string]any)["id"]
	makeFile := func(name, content string, parent any) string {
		t.Helper()
		node := post("/nodes/files", map[string]any{"name": name, "content": content, "parentId": parent}, http.StatusCreated)
		return node["data"].(map[string]any)["id"].(string)
	}
	read := func(path, want string) {
		t.Helper()
		resp, err := client.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil || string(raw) != want || resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d %q %v", path, resp.StatusCode, raw, err)
		}
	}
	for _, mode := range []string{"move", "copy"} {
		src := makeFile(mode+".txt", "incoming "+mode, nil)
		existing := makeFile(mode+".txt", "previous "+mode, folder)
		req := map[string]any{"nodeIds": []string{src}, "targetParentId": folder, "conflictPolicy": "ask"}
		details := post("/nodes/"+mode, req, http.StatusConflict)["error"].(map[string]any)["details"].([]any)
		conflict := details[0].(map[string]any)
		if conflict["targetId"] != existing || conflict["sourceId"] != src || conflict["canOverwrite"] != true {
			t.Fatalf("unexpected conflict %v", conflict)
		}

		req["conflictPolicy"] = "overwrite"
		post("/nodes/"+mode, req, http.StatusConflict)
		read("/nodes/"+existing+"/download", "previous "+mode)

		req["replacements"] = details
		status := http.StatusOK
		if mode == "copy" {
			status = http.StatusCreated
		}
		result := post("/nodes/"+mode, req, status)["data"].([]any)[0].(map[string]any)
		id := result["id"].(string)
		if (id == src) != (mode == "move") {
			t.Fatalf("%s returned the wrong identity: %s", mode, id)
		}
		read("/nodes/"+id+"/download", "incoming "+mode)
		read("/trash/"+existing+"/preview-text", "previous "+mode)
	}

	src := makeFile("duplicate.txt", "keep incoming", nil)
	existing := makeFile("duplicate.txt", "keep existing", folder)
	result := post("/nodes/move", map[string]any{"nodeIds": []string{src}, "targetParentId": folder, "conflictPolicy": "rename"}, http.StatusOK)
	moved := result["data"].([]any)[0].(map[string]any)
	if moved["name"] == "duplicate.txt" || moved["id"] != src {
		t.Fatalf("unexpected rename %v", moved)
	}
	read("/nodes/"+src+"/download", "keep incoming")
	read("/nodes/"+existing+"/download", "keep existing")
}
