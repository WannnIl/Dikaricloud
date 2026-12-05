package server_test

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"dikaricloud/backend/internal/modules/auth"
)

func TestActiveTwoFactorSettingsAndRecoveryCode(t *testing.T) {
	app, ts := setupTestApp(t)
	client := newClient(t)
	base := ts.URL + "/api/v1/auth"
	credentials := map[string]string{"identifier": "admin", "password": "AdminStrongPass123!"}
	doJSON(t, client, http.MethodPost, base+"/login", credentials, nil)
	_, setup := doJSON(t, client, http.MethodPost, base+"/2fa/setup", nil, nil)
	secret := setup["data"].(map[string]any)["secret"].(string)
	code, err := auth.GenerateTOTPCode(secret, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	resp, _ := doJSON(t, client, http.MethodPost, base+"/2fa/enable", map[string]string{"code": code}, map[string]string{"X-Forwarded-For": "198.51.100.50"})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected current password to be required, got %d", resp.StatusCode)
	}
	resp, enabled := doJSON(t, client, http.MethodPost, base+"/2fa/enable", map[string]string{"code": code, "password": credentials["password"]}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("enable 2FA: %v", enabled)
	}
	resp, _ = doJSON(t, client, http.MethodPost, base+"/2fa/setup", nil, nil)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected active setup to stay protected, got %d", resp.StatusCode)
	}
	credentials["totpCode"] = enabled["data"].(map[string]any)["recoveryCodes"].([]any)[0].(string)
	service := auth.NewService(app.DB, app.Cfg)
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _, _, err := service.Login(context.Background(), credentials["identifier"], credentials["password"], credentials["totpCode"], "", "")
			results <- err
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		} else if err != auth.ErrInvalidTOTP {
			t.Fatal(err)
		}
	}
	if successes != 1 {
		t.Fatalf("expected one successful recovery, got %d", successes)
	}

	_, _, _, err = service.Login(context.Background(), "admin", credentials["password"], code, "", "")
	if err != auth.ErrInvalidTOTP {
		t.Fatalf("enrollment code reused for login: %v", err)
	}
	nextCode, err := auth.GenerateTOTPCode(secret, time.Now().Add(30*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := service.Login(context.Background(), "admin", credentials["password"], nextCode, "", ""); err != nil {
		t.Fatalf("fresh TOTP step rejected: %v", err)
	}
	if _, _, _, err := service.Login(context.Background(), "admin", credentials["password"], nextCode, "", ""); err != auth.ErrInvalidTOTP {
		t.Fatalf("repeated login code accepted: %v", err)
	}
	disable := map[string]string{"password": credentials["password"]}
	resp, result := doJSON(t, client, http.MethodPost, base+"/2fa/disable", disable, nil)
	if resp.StatusCode != http.StatusBadRequest || result["error"].(map[string]any)["code"] != "INVALID_TOTP" {
		t.Fatalf("expected missing code to be rejected, got %d %v", resp.StatusCode, result)
	}
	disable["code"] = enabled["data"].(map[string]any)["recoveryCodes"].([]any)[1].(string)
	resp, result = doJSON(t, client, http.MethodPost, base+"/2fa/disable", disable, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("disable 2FA with recovery code: %d %v", resp.StatusCode, result)
	}
	var sessions int
	if err := app.DB.QueryRow("SELECT count(*) FROM sessions").Scan(&sessions); err != nil || sessions != 1 {
		t.Fatalf("expected only the current session, count %d, err %v", sessions, err)
	}
	resp, _ = doJSON(t, client, http.MethodGet, base+"/me", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("current session lost after disable: %d", resp.StatusCode)
	}
}

func TestAdminDemotionRevokesSessions(t *testing.T) {
	_, ts := setupTestApp(t)
	admin, peer := newClient(t), newClient(t)
	base := ts.URL + "/api/v1"
	doJSON(t, admin, http.MethodPost, base+"/auth/login", map[string]string{"identifier": "admin", "password": "AdminStrongPass123!"}, nil)
	resp, created := doJSON(t, admin, http.MethodPost, base+"/admin/users", map[string]string{
		"username": "second-admin", "email": "peer@example.test", "password": "PeerAdminPass123!", "role": "ADMIN",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create second admin: %d", resp.StatusCode)
	}
	id := created["data"].(map[string]any)["id"].(string)
	resp, _ = doJSON(t, peer, http.MethodPost, base+"/auth/login", map[string]string{"identifier": "second-admin", "password": "PeerAdminPass123!"}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("second admin login: %d", resp.StatusCode)
	}
	resp, _ = doJSON(t, admin, http.MethodPatch, base+"/admin/users/"+id, map[string]string{"role": "USER"}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("demote second admin: %d", resp.StatusCode)
	}
	resp, _ = doJSON(t, peer, http.MethodGet, base+"/auth/me", nil, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("demoted admin session is still active: %d", resp.StatusCode)
	}
}

func TestInvalidAdminUpdateLeavesProfileIntact(t *testing.T) {
	app, ts := setupTestApp(t)
	client := newClient(t)
	_, login := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/auth/login",
		map[string]string{"identifier": "admin", "password": "AdminStrongPass123!"}, nil)
	user := login["data"].(map[string]any)["user"].(map[string]any)
	target := user["id"].(string)
	resp, _ := doJSON(t, client, http.MethodPatch, ts.URL+"/api/v1/admin/users/"+target,
		map[string]string{"displayName": "Changed", "password": "short"}, nil)
	if resp.StatusCode < 400 {
		t.Fatal("invalid password accepted")
	}
	var displayName string
	if err := app.DB.QueryRow("SELECT display_name FROM users WHERE id = ?", target).Scan(&displayName); err != nil {
		t.Fatal(err)
	}
	if displayName != user["displayName"] {
		t.Fatalf("failed update changed display name to %q", displayName)
	}
}

func TestSelfServiceProfile(t *testing.T) {
	_, ts := setupTestApp(t)
	admin, member := newClient(t), newClient(t)
	base := ts.URL + "/api/v1"
	loginIP := "198.51.100.1"
	login := func(client *http.Client, identifier, password string) int {
		resp, _ := doJSON(t, client, http.MethodPost, base+"/auth/login", map[string]string{"identifier": identifier, "password": password}, map[string]string{"X-Forwarded-For": loginIP})
		return resp.StatusCode
	}
	login(admin, "admin", "AdminStrongPass123!")
	const password = "MemberPassword123!"
	resp, created := doJSON(t, admin, http.MethodPost, base+"/admin/users", map[string]string{
		"username": "member", "email": "member@example.test", "password": password, "role": "USER",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatal(created)
	}
	id := created["data"].(map[string]any)["id"]
	input := map[string]string{"username": "updated", "email": "UPDATED@example.test", "displayName": "Nama Baru", "currentPassword": password}
	save := func(want int) {
		t.Helper()
		resp, body := doJSON(t, member, http.MethodPatch, base+"/auth/profile", input, nil)
		if resp.StatusCode != want {
			t.Fatalf("profile: want %d, got %d %v", want, resp.StatusCode, body)
		}
	}
	save(http.StatusUnauthorized)
	login(member, "member", password)
	input["currentPassword"] = "incorrect"
	save(http.StatusBadRequest)
	input["currentPassword"] = password
	input["username"] = "ADMIN"
	save(http.StatusConflict)
	input["username"] = "updated"
	input["email"] = "invalid"
	save(http.StatusUnprocessableEntity)
	_, before := doJSON(t, member, http.MethodGet, base+"/auth/me", nil, nil)
	if before["data"].(map[string]any)["user"].(map[string]any)["username"] != "member" {
		t.Fatal("rejected change persisted")
	}
	input["email"] = "UPDATED@example.test"
	save(http.StatusOK)
	_, after := doJSON(t, member, http.MethodGet, base+"/auth/me", nil, nil)
	user := after["data"].(map[string]any)["user"].(map[string]any)
	if user["id"] != id || user["role"] != "USER" || user["username"] != "updated" || user["email"] != "updated@example.test" || user["displayName"] != "Nama Baru" {
		t.Fatalf("unexpected profile: %v", user)
	}
	loginIP = "198.51.100.2"
	for _, ident := range []string{"updated", "updated@example.test"} {
		if login(newClient(t), ident, password) != http.StatusOK {
			t.Fatalf("new login identifier rejected: %s", ident)
		}
	}
	if login(newClient(t), "member", password) != http.StatusUnauthorized {
		t.Fatal("old username accepted")
	}
}
