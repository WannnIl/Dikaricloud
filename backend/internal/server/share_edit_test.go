package server_test

import (
	"net/http"
	"testing"
)

func TestShareEditAndPasswordReset(t *testing.T) {
	_, ts := setupTestApp(t)
	owner, member, guest := newClient(t), newClient(t), newClient(t)
	api := ts.URL + "/api/v1"
	assertStatus := func(client *http.Client, method, path string, payload any, want int) map[string]any {
		t.Helper()
		res, body := doJSON(t, client, method, api+path, payload, nil)
		if res.StatusCode != want {
			t.Fatalf("%s %s returned %d instead of %d", method, path, res.StatusCode, want)
		}
		if data, ok := body["data"].(map[string]any); ok {
			return data
		}
		return body
	}
	assertStatus(owner, "POST", "/auth/login", map[string]string{"identifier": "admin", "password": "AdminStrongPass123!"}, http.StatusOK)
	assertStatus(owner, "POST", "/admin/users", map[string]string{
		"username": "member", "password": "MemberStrong123!", "email": "member@example.test", "role": "USER",
	}, http.StatusCreated)
	assertStatus(member, "POST", "/auth/login", map[string]string{"identifier": "member", "password": "MemberStrong123!"}, http.StatusOK)
	folder := assertStatus(owner, "POST", "/nodes/folders", map[string]string{"name": "Album"}, http.StatusCreated)

	const initial = "PhotoPassword123!"
	link := assertStatus(owner, "POST", "/shares", map[string]any{"nodeId": folder["id"], "password": initial}, http.StatusCreated)
	if _, exposed := link["password"]; exposed || link["hasPassword"] != true {
		t.Fatal("create should report password protection without revealing the password")
	}
	path := "/shares/" + link["id"].(string)
	public := "/public/shares/" + link["token"].(string)
	assertStatus(owner, "GET", path+"/password", nil, http.StatusNotFound)
	assertStatus(member, "PATCH", path, map[string]bool{"clearPassword": true}, http.StatusNotFound)

	edited := assertStatus(owner, "PATCH", path, map[string]int{"maxDownloads": 3}, http.StatusOK)
	if edited["token"] != link["token"] || edited["maxDownloads"] != float64(3) || edited["hasPassword"] != true {
		t.Fatal("metadata edit changed the token or lost the existing protection")
	}
	assertStatus(guest, "POST", public+"/unlock", map[string]string{"password": initial}, http.StatusOK)
	if data := assertStatus(guest, "GET", public, nil, http.StatusOK); data["requiresPassword"] != false {
		t.Fatal("guest still locked after entering the current password")
	}

	const replacement = "NewPhotoPassword!"
	edited = assertStatus(owner, "PATCH", path, map[string]string{"password": replacement}, http.StatusOK)
	if _, exposed := edited["password"]; exposed || edited["hasPassword"] != true || edited["token"] != link["token"] {
		t.Fatal("reset should keep the link protected without exposing the replacement")
	}
	if data := assertStatus(guest, "GET", public, nil, http.StatusOK); data["requiresPassword"] != true {
		t.Fatal("reset did not invalidate the old guest grant")
	}
	assertStatus(newClient(t), "POST", public+"/unlock", map[string]string{"password": initial}, http.StatusUnauthorized)
	assertStatus(newClient(t), "POST", public+"/unlock", map[string]string{"password": replacement}, http.StatusOK)
	assertStatus(owner, "PATCH", path, map[string]bool{"clearPassword": true}, http.StatusOK)
	if data := assertStatus(newClient(t), "GET", public, nil, http.StatusOK); data["requiresPassword"] != false {
		t.Fatal("removal did not clear password protection")
	}
}
