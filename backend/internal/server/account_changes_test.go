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
	resp, enabled := doJSON(t, client, http.MethodPost, base+"/2fa/enable", map[string]string{"code": code}, nil)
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
