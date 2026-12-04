package server_test

import (
	"crypto/sha256"
	"dikaricloud/backend/internal/pkg/syncmutation"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// Exercise the two publication paths and verify that linking bytes does not
// link ownership, quota accounting, or subsequent edits.
func TestUploadDedupAcrossAccounts(t *testing.T) {
	app, ts := setupTestApp(t)
	admin, other := newClient(t), newClient(t)
	doJSON(t, admin, http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]string{"identifier": "admin", "password": "AdminStrongPass123!"}, nil)
	r, b := doJSON(t, admin, http.MethodPost, ts.URL+"/api/v1/admin/users", map[string]any{
		"username": "member", "email": "member@drive.local", "password": "MemberStrong123!", "displayName": "Member", "role": "USER",
	}, nil)
	if r.StatusCode != http.StatusCreated {
		t.Fatalf("create member: %d %v", r.StatusCode, b)
	}
	doJSON(t, other, http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]string{"identifier": "member", "password": "MemberStrong123!"}, nil)
	const payload = "original text"
	originalID := uploadSmallFile(t, admin, ts.URL, "first.txt", []byte(payload))
	pathFor := func(nodeID string) string {
		t.Helper()
		var owner, rel string
		if err := app.DB.QueryRow("SELECT user_id,rel_path FROM nodes WHERE id=?", nodeID).Scan(&owner, &rel); err != nil {
			t.Fatal(err)
		}
		return filepath.Join(app.Cfg.UsersDir(), owner, "files", rel)
	}
	post := func(key, name string) string {
		t.Helper()
		code, result, err := postBatch(other, ts.URL, nil, []batchItem{{ID: key, Path: name, Size: len(payload), data: payload}})
		if err != nil || code != http.StatusOK || len(result) != 1 || result[0].NodeID == "" {
			t.Fatalf("batch %d %v %v", code, result, err)
		}
		return result[0].NodeID
	}
	stat := func(path string) os.FileInfo {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info
	}
	originalPath := pathFor(originalID)
	probe := originalPath + ".probe"
	if err := os.Link(originalPath, probe); err != nil {
		t.Skipf("test volume has no hard links: %v", err)
	}
	if err := os.Remove(probe); err != nil {
		t.Fatal(err)
	}
	// Published duplicate bytes stay separate until the administrator opts in.
	separate := post("dedup-disabled", "separate.txt")
	if os.SameFile(stat(originalPath), stat(pathFor(separate))) {
		t.Fatal("deduplication linked across accounts while disabled")
	}
	r, b = doJSON(t, other, http.MethodGet, ts.URL+"/api/v1/nodes/duplicates", nil, nil)
	if r.StatusCode != http.StatusOK || len(b["data"].(map[string]any)["groups"].([]any)) != 0 {
		t.Fatalf("one private copy must not reveal another account's file: %d %v", r.StatusCode, b)
	}

	app.Cfg.SmartDedupEnabled = true
	second := post("dedup-batch", "second.txt")
	secondPath := pathFor(second)
	if !os.SameFile(stat(originalPath), stat(secondPath)) {
		t.Fatal("identical uploads occupy separate files")
	}
	r, b = doJSON(t, other, http.MethodGet, ts.URL+"/api/v1/nodes/duplicates", nil, nil)
	groups := b["data"].(map[string]any)["groups"].([]any)
	if r.StatusCode != http.StatusOK || len(groups) != 1 {
		t.Fatalf("expected one private duplicate group: %d %v", r.StatusCode, b)
	}
	files := groups[0].(map[string]any)["files"].([]any)
	if len(files) != 2 {
		t.Fatalf("duplicate group included files outside the member's Drive: %v", files)
	}
	for _, file := range files {
		id := file.(map[string]any)["id"]
		if id != separate && id != second {
			t.Fatalf("unexpected file in private duplicate group: %v", id)
		}
	}
	var used int64
	if err := app.DB.QueryRow("SELECT used_bytes FROM users WHERE username='member'").Scan(&used); err != nil || used != 2*int64(len(payload)) {
		t.Fatalf("quota %d: %v", used, err)
	}
	r, _ = doJSON(t, other, http.MethodGet, ts.URL+"/api/v1/nodes/"+originalID, nil, nil)
	if r.StatusCode != http.StatusNotFound {
		t.Fatalf("member accessed foreign metadata: %d", r.StatusCode)
	}
	revision := fmt.Sprintf("%x", sha256.Sum256([]byte(payload)))
	for _, suffix := range []string{"/download", "/sync-blocks?start=0&count=1&revision=" + revision} {
		resp, err := other.Get(ts.URL + "/api/v1/nodes/" + originalID + suffix)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 404 {
			t.Fatalf("foreign download %d", resp.StatusCode)
		}
	}
	version := syncmutation.Version([]syncmutation.Entry{{ID: originalID, Kind: "FILE", SHA256: revision, Size: int64(len(payload))}})
	for _, action := range []string{"move", "trash"} {
		req := syncmutation.Request{ID: originalID, Path: "first.txt", Version: version, Action: action}
		if action == "move" {
			req.Destination = "new.txt"
		}
		resp, _ := doJSON(t, other, http.MethodPost, ts.URL+"/api/v1/nodes/sync-mutation", req, nil)
		if resp.StatusCode != 409 && resp.StatusCode != 404 {
			t.Fatalf("foreign %s returned %d", action, resp.StatusCode)
		}
	}
	r, b = doJSON(t, other, http.MethodPut, ts.URL+"/api/v1/nodes/"+second+"/content", map[string]string{"content": "edited independently"}, nil)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("edit: %d %v", r.StatusCode, b)
	}
	if os.SameFile(stat(originalPath), stat(secondPath)) {
		t.Fatal("edit mutated shared inode")
	}
	raw, err := os.ReadFile(originalPath)
	if err != nil || string(raw) != payload {
		t.Fatalf("original after edit: %q %v", raw, err)
	}
	// A DB digest can be stale after independent restoration of DB and data.
	if err := os.WriteFile(originalPath, []byte("unshared text"), 0o640); err != nil {
		t.Fatal(err)
	}
	thirdPath := pathFor(post("stale-hash", "third.txt"))
	if raw, err := os.ReadFile(thirdPath); err != nil || string(raw) != payload {
		t.Fatalf("stored bytes from stale candidate: %q %v", raw, err)
	}
	fourth := pathFor(uploadSmallFile(t, other, ts.URL, "fourth.txt", []byte("edited independently")))
	if !os.SameFile(stat(fourth), stat(secondPath)) {
		t.Fatal("chunk completion did not deduplicate")
	}
	// Permanently deleting a hard link must leave the other account's copy readable.
	toDelete := uploadSmallFile(t, admin, ts.URL, "purge-me.txt", []byte("edited independently"))
	if !os.SameFile(stat(pathFor(toDelete)), stat(secondPath)) {
		t.Fatal("purge fixture does not share an inode across accounts")
	}
	r, b = doJSON(t, admin, http.MethodPost, ts.URL+"/api/v1/nodes/trash", map[string]any{"nodeIds": []string{toDelete}}, nil)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("trash linked upload: %d %v", r.StatusCode, b)
	}
	r, b = doJSON(t, admin, http.MethodDelete, ts.URL+"/api/v1/trash?ids="+toDelete, nil, nil)
	if r.StatusCode != http.StatusOK || b["data"].(map[string]any)["deletedCount"] != float64(1) {
		t.Fatalf("purge linked upload: %d %v", r.StatusCode, b)
	}
	resp, err := other.Get(ts.URL + "/api/v1/nodes/" + second + "/download")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	content, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK || string(content) != "edited independently" {
		t.Fatalf("other account's file after purge: status=%d, content=%q, err=%v", resp.StatusCode, content, err)
	}
	if files, err := os.ReadDir(app.Cfg.UploadsDir()); err != nil || len(files) != 0 {
		t.Fatalf("staging not cleaned: %v %v", files, err)
	}
}
