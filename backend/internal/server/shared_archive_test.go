package server_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func TestSharedWithMeArchive(t *testing.T) {
	_, ts := setupTestApp(t)
	owner, secondOwner, recipient := newClient(t), newClient(t), newClient(t)
	api := ts.URL + "/api/v1"
	post := func(client *http.Client, route string, payload map[string]any, want int) map[string]any {
		t.Helper()
		resp, result := doJSON(t, client, http.MethodPost, api+route, payload, nil)
		if resp.StatusCode != want {
			t.Fatalf("POST %s: got %d, want %d: %v", route, resp.StatusCode, want, result)
		}
		return result["data"].(map[string]any)
	}
	login := func(client *http.Client, username, password string) {
		t.Helper()
		post(client, "/auth/login", map[string]any{"identifier": username, "password": password}, http.StatusOK)
	}
	login(owner, "admin", "AdminStrongPass123!")
	for _, username := range []string{"recipient", "sender"} {
		post(owner, "/admin/users", map[string]any{"username": username, "email": username + "@example.test", "role": "USER", "password": "MemberPassword123!"}, http.StatusCreated)
	}
	login(secondOwner, "sender", "MemberPassword123!")
	login(recipient, "recipient", "MemberPassword123!")

	create := func(client *http.Client, route string, payload map[string]any) string {
		t.Helper()
		return post(client, route, payload, http.StatusCreated)["id"].(string)
	}
	file := func(client *http.Client, name, content string) string {
		t.Helper()
		return create(client, "/nodes/files", map[string]any{"name": name, "content": content})
	}
	share := func(client *http.Client, id, permission string) string {
		t.Helper()
		return create(client, "/shares/internal", map[string]any{"nodeId": id, "recipientUsername": "recipient", "permission": permission})
	}
	folder := create(owner, "/nodes/folders", map[string]any{"name": "Family"})
	create(owner, "/nodes/files", map[string]any{"name": "Notes.txt", "parentId": folder, "content": "Shared child"})
	create(owner, "/nodes/folders", map[string]any{"name": "Empty", "parentId": folder})
	firstReport := file(owner, "Report.txt", "First report")
	secondReport := file(secondOwner, "Report.txt", "Second report")
	private := file(owner, "Private.txt", "Private content")
	folderShare := share(owner, folder, "VIEWER")
	firstShare := share(owner, firstReport, "EDITOR")
	secondShare := share(secondOwner, secondReport, "VIEWER")
	type ref map[string]string
	archive := func(client *http.Client, origin string, items []ref, want int) []byte {
		t.Helper()
		raw, err := json.Marshal(items)
		if err != nil {
			t.Fatal(err)
		}
		form := url.Values{"items": {string(raw)}}
		req, err := http.NewRequest(http.MethodPost, api+"/shared-with-me/archive", strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", origin)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != want {
			t.Fatalf("archive status %d, want %d: %q (%v)", resp.StatusCode, want, body, err)
		}
		if want == http.StatusOK {
			if resp.Header.Get("Content-Type") != "application/zip" || !strings.Contains(resp.Header.Get("Content-Disposition"), "attachment") {
				t.Fatalf("expected ZIP attachment, got %v", resp.Header)
			}
		} else if resp.Header.Get("Content-Disposition") != "" {
			t.Fatalf("denied archive started a download: %v", resp.Header)
		}
		return body
	}
	items := []ref{{"shareId": folderShare, "nodeId": folder}, {"shareId": firstShare, "nodeId": firstReport}, {"shareId": secondShare, "nodeId": secondReport}}
	got := archive(recipient, ts.URL, items, http.StatusOK)
	zr, err := zip.NewReader(bytes.NewReader(got), int64(len(got)))
	if err != nil {
		t.Fatal(err)
	}
	gotEntries := map[string]string{}
	for _, entry := range zr.File {
		if _, exists := gotEntries[entry.Name]; exists {
			t.Fatalf("duplicate ZIP entry: %s", entry.Name)
		}
		if entry.FileInfo().IsDir() {
			gotEntries[entry.Name] = ""
			continue
		}
		f, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		contents, err := io.ReadAll(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		gotEntries[entry.Name] = string(contents)
	}
	wantEntries := map[string]string{"Family/": "", "Family/Empty/": "", "Family/Notes.txt": "Shared child", "Report.txt": "First report", "Report (1).txt": "Second report"}
	if !reflect.DeepEqual(gotEntries, wantEntries) {
		t.Fatalf("unexpected ZIP contents: %v", gotEntries)
	}

	archive(newClient(t), ts.URL, items, http.StatusUnauthorized)
	archive(recipient, "https://another.example.test", items, http.StatusForbidden)
	archive(recipient, ts.URL, []ref{}, http.StatusBadRequest)
	archive(recipient, ts.URL, append(items, ref{"shareId": folderShare, "nodeId": ""}), http.StatusBadRequest)
	archive(recipient, ts.URL, append(items, ref{"shareId": folderShare, "nodeId": private}), http.StatusNotFound)
	revoked, _ := doJSON(t, secondOwner, http.MethodDelete, api+"/shares/internal/"+secondShare, nil, nil)
	if revoked.StatusCode != http.StatusOK {
		t.Fatalf("revoke failed: %d", revoked.StatusCode)
	}
	archive(recipient, ts.URL, items, http.StatusNotFound)
}
