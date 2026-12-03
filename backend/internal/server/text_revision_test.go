package server_test

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestEditRequiresOpenedRevisionWhenProvided(t *testing.T) {
	app, ts := setupTestApp(t)
	owner, editor := newClient(t), newClient(t)
	base := ts.URL + "/api/v1"
	call := func(client *http.Client, method, path string, data any, status int) map[string]any {
		t.Helper()
		resp, result := doJSON(t, client, method, base+path, data, nil)
		if resp.StatusCode != status {
			t.Fatalf("%s %s: %d, want %d (%v)", method, path, resp.StatusCode, status, result)
		}
		body, _ := result["data"].(map[string]any)
		return body
	}
	call(owner, "POST", "/auth/login", map[string]string{"identifier": "admin", "password": "AdminStrongPass123!"}, 200)
	call(owner, "POST", "/admin/users", map[string]string{"username": "editor", "email": "editor@example.test", "password": "EditorPass123!"}, 201)
	call(editor, "POST", "/auth/login", map[string]string{"identifier": "editor", "password": "EditorPass123!"}, 200)
	const original = "Versi awal"
	doc := call(owner, "POST", "/nodes/files", map[string]string{"name": "laporan.txt", "content": original}, 201)
	id := doc["id"].(string)
	if _, err := app.DB.Exec("UPDATE nodes SET sha256 = '' WHERE id = ?", id); err != nil {
		t.Fatal(err)
	}
	share := call(owner, "POST", "/shares/internal", map[string]string{"nodeId": id, "recipientUsername": "editor", "permission": "EDITOR"}, 201)
	shared := "/shared-with-me/" + share["id"].(string)
	owned := "/nodes/" + id
	want := fmt.Sprintf("%x", sha256.Sum256([]byte(original)))
	for _, page := range []struct {
		client *http.Client
		path   string
	}{{owner, owned}, {editor, shared}} {
		resp, err := page.client.Get(base + page.path + "/preview-text")
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != 200 || string(got) != original || resp.Header.Get("X-Content-SHA256") != want {
			t.Fatalf("preview: %d, digest %q, body %q", resp.StatusCode, resp.Header.Get("X-Content-SHA256"), got)
		}
	}
	next := call(editor, "PUT", shared+"/content", map[string]string{"nodeId": id, "content": "Edit pertama", "expectedSha256": want}, 200)
	for _, page := range []struct {
		client *http.Client
		path   string
		body   map[string]string
	}{
		{owner, owned, map[string]string{"content": "Draf lama", "expectedSha256": want}},
		{editor, shared, map[string]string{"nodeId": id, "content": "Draf lama", "expectedSha256": want}},
	} {
		call(page.client, "PUT", page.path+"/content", page.body, 409)
	}
	call(owner, "PUT", owned+"/content", map[string]any{"content": "Edit kedua", "expectedSha256": next["sha256"]}, 200)
}

func TestTextPreviewUTF8Boundaries(t *testing.T) {
	_, ts := setupTestApp(t)
	client := newClient(t)
	base := ts.URL + "/api/v1"
	doJSON(t, client, "POST", base+"/auth/login", map[string]string{"identifier": "admin", "password": "AdminStrongPass123!"}, nil)
	for _, tc := range []struct {
		name, body, want string
		excerpt          bool
	}{
		{"sample", strings.Repeat("a", 8191) + "🌱z", strings.Repeat("a", 8191) + "🌱z", false},
		{"excerpt", strings.Repeat("a", 511) + "🌱z", strings.Repeat("a", 511), true},
	} {
		resp, doc := doJSON(t, client, "POST", base+"/nodes/files", map[string]string{"name": tc.name + ".txt", "content": tc.body}, nil)
		if resp.StatusCode != 201 {
			t.Fatal(doc)
		}
		path := base + "/nodes/" + doc["data"].(map[string]any)["id"].(string) + "/preview-text"
		if tc.excerpt {
			path += "?excerpt=1"
		}
		resp, err := client.Get(path)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != 200 || string(b) != tc.want {
			t.Errorf("%s: got status %d, %d bytes", tc.name, resp.StatusCode, len(b))
		}
		if tc.excerpt && resp.Header.Get("X-Content-SHA256") != "" {
			t.Error("partial preview advertised an editable version")
		}
	}
}
