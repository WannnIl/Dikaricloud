package server_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"dikaricloud/backend/internal/modules/admin"
	"dikaricloud/backend/internal/pkg/id"
)

func TestAccountCleanupReplaysQueuedEntries(t *testing.T) {
	app, _ := setupTestApp(t)
	userID, nodeID := id.NewUUID(), id.NewUUID()
	file := filepath.Join(app.Cfg.UsersDir(), userID, "files", "notes.txt")
	thumb := filepath.Join(app.Cfg.ThumbsDir(), nodeID, "revision.jpg")
	for _, p := range []string{file, thumb} {
		if err := os.MkdirAll(filepath.Dir(p), 0750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("content"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := app.DB.Exec("INSERT INTO pending_account_cleanup(user_id,kind,entry_id) VALUES (?,'user',?), (?,'thumb',?)", userID, userID, userID, nodeID); err != nil {
		t.Fatal(err)
	}
	svc := admin.NewService(app.DB, app.Cfg)
	for attempt := 0; attempt < 2; attempt++ {
		if err := svc.RetryAccountCleanup(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{file, thumb} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("%s remains: %v", p, err)
		}
	}
	var count int
	if err := app.DB.QueryRow("SELECT COUNT(*) FROM pending_account_cleanup").Scan(&count); err != nil || count != 0 {
		t.Fatalf("cleanup queue has %d entries: %v", count, err)
	}
}

func TestTransferWithLongUnicodeNameKeepsBoth(t *testing.T) {
	_, ts := setupTestApp(t)
	client := newClient(t)
	base := ts.URL + "/api/v1"
	post := func(route string, payload any, want int) any {
		t.Helper()
		resp, body := doJSON(t, client, http.MethodPost, base+route, payload, nil)
		if resp.StatusCode != want {
			t.Fatalf("%s = %d, expected %d: %v", route, resp.StatusCode, want, body)
		}
		return body["data"]
	}
	post("/auth/login", map[string]string{"identifier": "admin", "password": "AdminStrongPass123!"}, http.StatusOK)
	name := strings.Repeat("界", 83) + "ab.txt"
	file := post("/nodes/files", map[string]string{"name": name, "content": "original"}, http.StatusCreated).(map[string]any)
	result := post("/nodes/copy", map[string]any{"nodeIds": []any{file["id"]}, "conflictPolicy": "rename"}, http.StatusCreated).([]any)
	copyName := result[0].(map[string]any)["name"].(string)
	if len(copyName) > 255 || !utf8.ValidString(copyName) || !strings.HasSuffix(copyName, " (Copy).txt") {
		t.Fatalf("invalid copy name %q (%d bytes)", copyName, len(copyName))
	}
}
