package server_test

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestSyncConditionalPublishAndManifest(t *testing.T) {
	app, ts := setupTestApp(t)
	base := ts.URL + "/api/v1"
	client := newClient(t)
	check := func(method, endpoint string, body any, want int) map[string]any {
		t.Helper()
		r, data := doJSON(t, client, method, base+endpoint, body, nil)
		if r.StatusCode != want {
			t.Fatalf("%s %s: status %d, want %d: %v", method, endpoint, r.StatusCode, want, data)
		}
		result, _ := data["data"].(map[string]any)
		return result
	}
	check("GET", "/nodes/sync-manifest", nil, 401)
	check("POST", "/auth/login", map[string]string{"identifier": "admin", "password": "AdminStrongPass123!"}, 200)
	folder := check("POST", "/nodes/folders", map[string]string{"name": "Work_%市"}, 201)["id"].(string)
	start := func(data string) string {
		t.Helper()
		init := check("POST", "/uploads/init", map[string]any{"fileName": "draft.txt", "parentId": folder, "totalSize": len(data), "resume": false}, 201)
		id := init["uploadId"].(string)
		if len(data) > 0 {
			req, err := http.NewRequest("PUT", base+"/uploads/"+id+"/chunks/0", strings.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("X-Requested-With", "XMLHttpRequest")
			r, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			r.Body.Close()
			if r.StatusCode != 200 {
				t.Fatalf("chunk status %d", r.StatusCode)
			}
		}
		return "/uploads/" + id + "/sync-complete"
	}
	digest := func(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
	create := map[string]string{"sha256": digest("first"), "expectedPath": "Work_%市/draft.txt"}
	first := start("first")
	id := check("POST", first, create, 201)["id"].(string)
	// A lost success response may be retried, without creating a second file.
	if check("POST", first, create, 201)["id"] != id {
		t.Fatal("completion was not idempotent")
	}
	second := start("replacement")
	next := map[string]string{"sha256": digest("replacement"), "expectedPath": create["expectedPath"]}
	check("POST", second, next, 409) // expecting absence must never rename or replace
	next["expectedNodeId"] = id
	next["expectedSha256"] = digest("stale")
	check("POST", second, next, 409)
	next["expectedSha256"] = create["sha256"]
	next["expectedPath"] = "draft.txt"
	check("POST", second, next, 409)
	next["expectedPath"] = create["expectedPath"]
	next["sha256"] = digest("modified while reading")
	check("POST", second, next, 422)
	if check("GET", "/nodes/"+id, nil, 200)["sha256"] != create["sha256"] {
		t.Fatal("conflicting write changed the destination")
	}
	next["sha256"] = digest("replacement")
	node := check("POST", second, next, 201)
	if node["id"] != id || node["sha256"] != next["sha256"] {
		t.Fatal("conditional replacement returned wrong version")
	}
	check("POST", first, create, 409)  // receipt cannot confirm an obsolete version
	check("POST", second, create, 409) // a different receipt fingerprint must fail
	// Simulate a file created before the checksum column was introduced.
	if _, err := app.DB.Exec("UPDATE nodes SET sha256='' WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	scope := check("GET", "/nodes/sync-manifest?folderId="+folder, nil, 200)
	files := scope["items"].([]any)
	if scope["rootPath"] != "Work_%市" || len(files) != 1 || files[0].(map[string]any)["id"] != id || files[0].(map[string]any)["sha256"] != digest("replacement") {
		t.Fatalf("invalid subtree %v", scope)
	}
	if cached := check("GET", "/nodes/sync-manifest?folderId="+folder+"&knownRevision="+scope["revision"].(string), nil, 200); cached["unchanged"] != true {
		t.Fatalf("legacy hash backfill invalidated its own manifest: %v", cached)
	}
	check("GET", "/nodes/sync-manifest?folderId=missing", nil, 404)
	pages := check("GET", "/nodes/sync-manifest?limit=1", nil, 200)
	cursor := pages["nextCursor"].(string)
	if cursor == "" {
		t.Fatal("missing next cursor")
	}
	last := check("GET", "/nodes/sync-manifest?limit=1&after="+cursor, nil, 200)
	tail := last["items"].([]any)
	if last["nextCursor"] != "" || len(tail) != 1 || tail[0].(map[string]any)["id"] == cursor {
		t.Fatalf("invalid cursor page %v", last)
	}

	// A PC can replace a revision even when its family quota is full.
	if _, err := app.DB.Exec("UPDATE users SET quota_bytes=used_bytes WHERE username='admin'"); err != nil {
		t.Fatal(err)
	}
	guard := map[string]string{"expectedPath": next["expectedPath"], "expectedNodeId": id, "expectedSha256": next["sha256"], "sha256": digest("new")}
	request := map[string]any{"parentId": folder, "fileName": "draft.txt", "totalSize": len("replacement"), "resume": false}
	check("POST", "/uploads/init", request, 507)
	request["replacement"] = guard
	guard["expectedSha256"] = digest("stale")
	check("POST", "/uploads/init", request, 409)
	guard["expectedSha256"] = next["sha256"]
	session := check("POST", "/uploads/init", request, 201)["uploadId"].(string)
	check("POST", "/uploads/"+session+"/complete", nil, 409)
	check("DELETE", "/uploads/"+session, nil, 200)
	request["totalSize"] = len("replacement") + 1
	check("POST", "/uploads/init", request, 507)
	request["totalSize"] = len("new")
	session = check("POST", "/uploads/init", request, 201)["uploadId"].(string)
	chunk, err := http.NewRequest("PUT", base+"/uploads/"+session+"/chunks/0", strings.NewReader("new"))
	if err != nil {
		t.Fatal(err)
	}
	chunk.Header.Set("X-Requested-With", "XMLHttpRequest")
	resp, err := client.Do(chunk)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("replacement chunk status %d", resp.StatusCode)
	}
	guard["expectedSha256"] = digest("changed")
	check("POST", "/uploads/"+session+"/sync-complete", guard, 409)
	guard["expectedSha256"] = next["sha256"]
	if got := check("POST", "/uploads/"+session+"/sync-complete", guard, 201); got["id"] != id || got["sizeBytes"] != float64(len("new")) || got["sha256"] != digest("new") {
		t.Fatalf("shrinking at full quota failed: %v", got)
	}
}
