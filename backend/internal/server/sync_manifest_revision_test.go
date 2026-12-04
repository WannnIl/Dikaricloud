package server_test

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestSyncManifestRevision(t *testing.T) {
	app, ts := setupTestApp(t)
	base := ts.URL + "/api/v1"
	owner, member := newClient(t), newClient(t)
	call := func(c *http.Client, method, endpoint string, body any, status int) map[string]any {
		t.Helper()
		res, data := doJSON(t, c, method, base+endpoint, body, nil)
		if res.StatusCode != status {
			t.Fatalf("%s %s: got %d, want %d: %v", method, endpoint, res.StatusCode, status, data)
		}
		if status == http.StatusOK && strings.HasPrefix(endpoint, "/nodes/sync-manifest?") &&
			res.Header.Get("Cache-Control") != "private, no-store" {
			t.Fatalf("manifest cache policy: %q", res.Header.Get("Cache-Control"))
		}
		result, _ := data["data"].(map[string]any)
		return result
	}
	read := func(c *http.Client, folder, after, known string, limit, status int) map[string]any {
		t.Helper()
		q := url.Values{"folderId": {folder}, "after": {after}, "knownRevision": {known}, "limit": {strconv.Itoa(limit)}}
		return call(c, http.MethodGet, "/nodes/sync-manifest?"+q.Encode(), nil, status)
	}
	revision := func(data map[string]any) string {
		t.Helper()
		if v, ok := data["revision"].(string); ok && v != "" {
			return v
		}
		t.Fatalf("expected a revision: %v", data)
		return ""
	}
	call(owner, http.MethodPost, "/auth/login", map[string]string{"identifier": "admin", "password": "AdminStrongPass123!"}, http.StatusOK)
	read(newClient(t), "", "", "", 500, http.StatusUnauthorized)

	empty := revision(read(owner, "", "", "", 500, http.StatusOK))
	if got := read(owner, "", "", empty, 500, http.StatusOK); got["unchanged"] != true || revision(got) != empty ||
		len(got["items"].([]any)) != 0 || got["nextCursor"] != "" || got["rootPath"] != "" {
		t.Fatalf("invalid unchanged response: %v", got)
	}

	folder := call(owner, http.MethodPost, "/nodes/folders", map[string]string{"name": "Sync"}, http.StatusCreated)["id"].(string)
	file := uploadSmallFile(t, owner, ts.URL, "revision.txt", []byte("one"))
	first := read(owner, "", "", empty, 1, http.StatusOK)
	before := revision(first)
	cursor := first["nextCursor"].(string)
	if before == empty || cursor == "" || first["unchanged"] == true {
		t.Fatalf("manifest insert revisions or pagination failed: %v", first)
	}
	next := read(owner, "", cursor, before, 1, http.StatusOK)
	if revision(next) != before || next["unchanged"] == true || len(next["items"].([]any)) != 1 {
		t.Fatalf("continuing page used conditional response or wrong revision: %v", next)
	}
	if scoped := read(owner, folder, "", before, 500, http.StatusOK); revision(scoped) == before || scoped["unchanged"] == true || scoped["rootPath"] != "Sync" {
		t.Fatalf("scoped manifest reused root revision: %v", scoped)
	}
	if scoped := read(owner, folder, "", revision(read(owner, folder, "", "", 500, http.StatusOK)), 500, http.StatusOK); scoped["unchanged"] != true || scoped["rootPath"] != "Sync" {
		t.Fatalf("unchanged response lost scoped root path: %v", scoped)
	}

	memberID := call(owner, http.MethodPost, "/admin/users", map[string]string{"username": "syncmember", "email": "syncmember@example.test", "password": "StrongSyncMember123!", "role": "USER"}, http.StatusCreated)["id"].(string)
	call(member, http.MethodPost, "/auth/login", map[string]string{"identifier": "syncmember", "password": "StrongSyncMember123!"}, http.StatusOK)
	memberView := read(member, "", "", before, 500, http.StatusOK)
	memberRevision := revision(memberView)
	if memberRevision == before || memberView["unchanged"] == true {
		t.Fatalf("member reused owner revision: %v", memberView)
	}
	read(member, folder, "", before, 500, http.StatusNotFound)

	if _, err := app.DB.Exec("UPDATE nodes SET is_starred=1, thumb_status='READY' WHERE id=?", file); err != nil {
		t.Fatal(err)
	}
	if got := read(owner, "", "", before, 500, http.StatusOK); got["unchanged"] != true {
		t.Fatalf("metadata outside manifest invalidated it: %v", got)
	}
	for _, change := range []struct {
		name, statement string
		args            []any
	}{
		{"rename", "UPDATE nodes SET name='renamed.txt', rel_path='renamed.txt' WHERE id=?", []any{file}},
		{"move", "UPDATE nodes SET parent_id=?, rel_path='Sync/renamed.txt' WHERE id=?", []any{folder, file}},
		{"replace", "UPDATE nodes SET sha256=?, size_bytes=3 WHERE id=?", []any{"3fc4ccfe745870e2c0d99f71f30ff0656c8dedd41cc1d7d3d376b0dbe685e2f3", file}},
		{"trash", "UPDATE nodes SET is_trashed=1 WHERE id=?", []any{file}},
		{"restore", "UPDATE nodes SET is_trashed=0 WHERE id=?", []any{file}},
		{"delete", "DELETE FROM nodes WHERE id=?", []any{file}},
	} {
		if _, err := app.DB.Exec(change.statement, change.args...); err != nil {
			t.Fatalf("%s: %v", change.name, err)
		}
		if change.name == "rename" && revision(read(owner, "", cursor, before, 1, http.StatusOK)) == before {
			t.Fatal("later page did not signal a concurrent mutation")
		}
		got := read(owner, "", "", before, 500, http.StatusOK)
		if revision(got) == before || got["unchanged"] == true {
			t.Fatalf("%s did not invalidate revision: %v", change.name, got)
		}
		before = revision(got)
	}

	if got := read(member, "", "", memberRevision, 500, http.StatusOK); got["unchanged"] != true {
		t.Fatalf("another account's mutations invalidated member revision: %v", got)
	}
	call(member, http.MethodPost, "/nodes/folders", map[string]string{"name": "Member folder"}, http.StatusCreated)
	if _, err := app.DB.Exec("DELETE FROM users WHERE id=?", memberID); err != nil {
		t.Fatalf("revision triggers blocked account deletion: %v", err)
	}
	if got := read(owner, "", "", before, 500, http.StatusOK); got["unchanged"] != true {
		t.Fatalf("account deletion invalidated unrelated owner: %v", got)
	}
}
