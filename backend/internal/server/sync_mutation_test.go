package server_test

import (
	"crypto/sha256"
	"fmt"
	"testing"

	"dikaricloud/backend/internal/pkg/syncmutation"
)

func TestSyncMutationGuardsAndRecoverableTrash(t *testing.T) {
	_, ts := setupTestApp(t)
	c := newClient(t)
	call := func(method, route string, body any, want int) map[string]any {
		t.Helper()
		r, p := doJSON(t, c, method, ts.URL+"/api/v1"+route, body, nil)
		if r.StatusCode != want {
			t.Fatalf("%s %s = %d, want %d: %v", method, route, r.StatusCode, want, p)
		}
		m, _ := p["data"].(map[string]any)
		return m
	}
	mutate := func(req syncmutation.Request, want int) { t.Helper(); call("POST", "/nodes/sync-mutation", req, want) }
	file := func(parent, name, body string) syncmutation.Entry {
		t.Helper()
		n := call("POST", "/nodes/files", map[string]string{"parentId": parent, "name": name, "content": body}, 201)
		return syncmutation.Entry{ID: n["id"].(string), Kind: "FILE", SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(body))), Size: int64(len(body))}
	}
	mutate(syncmutation.Request{}, 401)
	call("POST", "/auth/login", map[string]string{"identifier": "admin", "password": "AdminStrongPass123!"}, 200)
	folder := call("POST", "/nodes/folders", map[string]string{"name": "Work_%"}, 201)["id"].(string)
	f := file(folder, "note.txt", "draft")
	d := syncmutation.Entry{ID: folder, Kind: "FOLDER"}
	other := file("", "existing.txt", "keep")
	move := syncmutation.Request{Action: "move", ID: f.ID, Path: "Work_%/note.txt", Destination: "existing.txt", Version: syncmutation.Version([]syncmutation.Entry{f})}
	mutate(move, 409)
	move.Destination = "renamed.md"
	move.Version = syncmutation.Version([]syncmutation.Entry{other})
	mutate(move, 409)
	move.Version = syncmutation.Version([]syncmutation.Entry{f})
	move.ParentID = folder
	mutate(move, 409)
	move.ParentID = ""
	mutate(move, 200)
	if got := call("GET", "/nodes/"+f.ID, nil, 200); got["relPath"] != "renamed.md" || got["extension"] != ".md" {
		t.Fatalf("incorrect move %v", got)
	}
	mutate(move, 409) // stale source must never touch the new path
	move.Path = "renamed.md"
	move.Destination = "Work_%/inside.txt"
	move.ParentID = folder
	mutate(move, 200)
	f.Path = "inside.txt"
	tree := syncmutation.Request{ID: folder, Action: "trash", Path: "Work_%", Version: syncmutation.Version([]syncmutation.Entry{d, f})}
	added := file(folder, "remote.txt", "new")
	mutate(tree, 409)
	call("GET", "/nodes/"+added.ID, nil, 200)
	added.Path = "remote.txt"
	tree.Version = syncmutation.Version([]syncmutation.Entry{f, added, d})
	moveDir := tree
	moveDir.Action = "move"
	moveDir.Destination = "Moved"
	mutate(moveDir, 200)
	if got := call("GET", "/nodes/"+added.ID, nil, 200); got["relPath"] != "Moved/remote.txt" {
		t.Fatalf("wrong child after move %v", got)
	}
	mutate(tree, 409)
	tree.Path = "Moved"
	mutate(tree, 200)
	call("GET", "/nodes/"+f.ID, nil, 404)
	call("POST", "/trash/restore", map[string][]string{"nodeIds": {folder}}, 200)
	if got := call("GET", "/nodes/"+f.ID, nil, 200); got["relPath"] != "Moved/inside.txt" || got["sha256"] != f.SHA256 {
		t.Fatalf("bad restore %v", got)
	}
}
