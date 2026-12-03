package server_test

import (
	"net/http"
	"strings"
	"testing"
)

func TestShareEditAndOwnerPasswordReveal(t *testing.T) {
	app, ts := setupTestApp(t)
	owner, member := newClient(t), newClient(t)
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
	if _, hasPassword := link["password"]; hasPassword {
		t.Fatal("create response exposed password")
	}
	id := link["id"].(string)
	path := "/shares/" + id
	secret := path + "/password"
	assertStatus(member, "GET", secret, nil, http.StatusNotFound)
	assertStatus(newClient(t), "GET", secret, nil, http.StatusUnauthorized)

	res, body := doJSON(t, owner, "GET", api+secret, nil, nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(res.Header.Get("Cache-Control"), "no-store") ||
		body["data"].(map[string]any)["password"] != initial {
		t.Fatalf("secret reveal returned an incorrect response (%d)", res.StatusCode)
	}

	// A pre-migration password still unlocks the link and must be replaced before reveal.
	if _, err := app.DB.Exec("UPDATE shares SET password_ciphertext = NULL WHERE id = ?", id); err != nil {
		t.Fatal(err)
	}
	assertStatus(owner, "GET", secret, nil, http.StatusConflict)
	public := "/public/shares/" + link["token"].(string)
	assertStatus(newClient(t), "POST", public+"/unlock", map[string]string{"password": initial}, http.StatusOK)

	const replacement = "NewPhotoPassword!"
	edited := assertStatus(owner, "PATCH", path, map[string]any{"password": replacement, "maxDownloads": 3}, http.StatusOK)
	if edited["token"] != link["token"] || edited["maxDownloads"] != float64(3) {
		t.Fatal("edit changed the link or ignored the limit")
	}
	var sealed []byte
	if err := app.DB.QueryRow("SELECT password_ciphertext FROM shares WHERE id = ?", id).Scan(&sealed); err != nil || len(sealed) == 0 || strings.Contains(string(sealed), replacement) {
		t.Fatal("expected only encrypted password in database")
	}
	if got := assertStatus(owner, "GET", secret, nil, http.StatusOK)["password"]; got != replacement {
		t.Fatal("owner could not reveal updated password")
	}
	assertStatus(newClient(t), "POST", public+"/unlock", map[string]string{"password": initial}, http.StatusUnauthorized)
	assertStatus(newClient(t), "POST", public+"/unlock", map[string]string{"password": replacement}, http.StatusOK)
	assertStatus(owner, "PATCH", path, map[string]bool{"clearPassword": true}, http.StatusOK)
	assertStatus(owner, "GET", secret, nil, http.StatusConflict)
}
