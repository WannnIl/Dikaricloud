package server_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"dikaricloud/backend/internal/database"
)

func TestAdminCanEditInviteAndSeeRedemption(t *testing.T) {
	_, ts := setupTestApp(t)
	base := ts.URL + "/api/v1"
	admin, guest := newClient(t), newClient(t)
	res, _ := doJSON(t, admin, http.MethodPost, base+"/auth/login", map[string]string{
		"identifier": "admin", "password": "AdminStrongPass123!",
	}, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("login: %d", res.StatusCode)
	}
	res, payload := doJSON(t, admin, http.MethodPost, base+"/admin/invites", map[string]any{
		"maxUses": 1, "quotaBytes": 1024, "expiresInDays": 7, "note": "old note",
	}, nil)
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create invite: %d %v", res.StatusCode, payload)
	}
	created := payload["data"].(map[string]any)
	code, inviteID := created["code"].(string), created["id"].(string)
	route := base + "/admin/invites/" + inviteID
	res, payload = doJSON(t, guest, http.MethodPost, base+"/auth/register-invite", map[string]string{
		"inviteCode": code, "username": "member", "email": "member@example.test", "password": "MemberStrongPass123!",
	}, nil)
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("register: %d %v", res.StatusCode, payload)
	}
	user := payload["data"].(map[string]any)["user"].(map[string]any)
	res, _ = doJSON(t, guest, http.MethodGet, route+"/redemptions", nil, nil)
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("member accessed admin history: %d", res.StatusCode)
	}
	res, _ = doJSON(t, admin, http.MethodPatch, route, map[string]any{"maxUses": 2, "quotaBytes": 2048, "note": "Updated"}, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("update invite: %d", res.StatusCode)
	}
	res, detail := doJSON(t, admin, http.MethodGet, route+"/redemptions", nil, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("get redemptions: %d %v", res.StatusCode, detail)
	}
	rows := detail["data"].([]any)
	if len(rows) != 1 {
		t.Fatalf("expected one original redemption, got %v", rows)
	}
	redemption := rows[0].(map[string]any)
	if redemption["userId"] != user["id"] || redemption["username"] != "member" || redemption["registeredAt"] != user["createdAt"] {
		t.Fatalf("unexpected redemption: %v", redemption)
	}
	if _, err := time.Parse(time.RFC3339, redemption["registeredAt"].(string)); err != nil {
		t.Fatal(err)
	}
	res, payload = doJSON(t, guest, http.MethodGet, base+"/auth/invites/"+code, nil, nil)
	if res.StatusCode != http.StatusOK || payload["data"].(map[string]any)["quotaBytes"] != float64(2048) {
		t.Fatalf("original link did not keep working with updated quota: %d %v", res.StatusCode, payload)
	}
	res, payload = doJSON(t, guest, http.MethodGet, base+"/auth/me", nil, nil)
	if res.StatusCode != http.StatusOK || payload["data"].(map[string]any)["user"].(map[string]any)["quotaBytes"] != float64(1024) {
		t.Fatalf("updated quota affected a previous registration: %d %v", res.StatusCode, payload)
	}
	res, payload = doJSON(t, newClient(t), http.MethodPost, base+"/auth/register-invite", map[string]string{
		"inviteCode": code, "username": "member2", "email": "other@example.test", "password": "OtherStrongPass123!",
	}, nil)
	if res.StatusCode != http.StatusCreated || payload["data"].(map[string]any)["user"].(map[string]any)["quotaBytes"] != float64(2048) {
		t.Fatalf("next registration did not get the updated quota: %d %v", res.StatusCode, payload)
	}
	res, _ = doJSON(t, admin, http.MethodPatch, route, map[string]any{"maxUses": 1}, nil)
	if res.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("max uses fell below existing account count: %d", res.StatusCode)
	}
	res, _ = doJSON(t, admin, http.MethodPatch, route, map[string]any{"maxUses": 3, "isActive": false}, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("disable invite: %d", res.StatusCode)
	}
	res, _ = doJSON(t, guest, http.MethodGet, base+"/auth/invites/"+code, nil, nil)
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("disabled invite still accepted: %d", res.StatusCode)
	}
}

func TestInviteRedemptionMigrationKeepsRecordedRegistrations(t *testing.T) {
	app, _ := setupTestApp(t)
	db := app.DB
	if _, err := db.Exec(`
		DROP TABLE family_invite_redemptions;
		DELETE FROM schema_migrations WHERE version = '009_family_invite_redemptions.sql';
		INSERT INTO family_invites (id, code, creator_id, used_count, expires_at, created_at)
		SELECT 'invite-test', 'FAM-TEST-0000', id, 1, '2030-01-01T00:00:00Z', '2025-01-01T00:00:00Z'
		FROM users WHERE username = 'admin';
		INSERT INTO audit_logs (action, target_type, target_id, metadata_json, created_at) VALUES
		('AUTH_INVITE_REGISTER', 'USER', 'deleted-user', '{"username":"recorded","inviteCode":"  fam-test-0000  "}', '2025-01-02T03:04:05Z'),
		('AUTH_INVITE_REGISTER', 'USER', 'unknown-user', 'invalid json', '2025-01-02T03:04:06Z');
	`); err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM family_invite_redemptions").Scan(&count); err != nil || count != 1 {
		t.Fatalf("expected a single attributed registration, got %d (%v)", count, err)
	}
	var name, at string
	if err := db.QueryRow("SELECT username, registered_at FROM family_invite_redemptions WHERE invite_id = 'invite-test' AND user_id = 'deleted-user'").Scan(&name, &at); err != nil || name != "recorded" || at != "2025-01-02T03:04:05Z" {
		t.Fatalf("legacy registration was not preserved: %q %q (%v)", name, at, err)
	}
}
