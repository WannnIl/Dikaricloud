package auth

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"dikaricloud/backend/internal/config"
	"dikaricloud/backend/internal/database"
)

func TestBootstrapPublishesUsablePrivatePasswordBeforeCreatingAdmin(t *testing.T) {
	dir := t.TempDir()
	db, err := database.Open(filepath.Join(dir, "bootstrap.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	svc := NewService(db, &config.Config{ConfigDir: dir, DataDir: filepath.Join(dir, "data")})
	passwordPath := filepath.Join(dir, "initial_admin_password.txt")
	if err := os.Mkdir(passwordPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := svc.BootstrapInitialAdmin(ctx); err == nil {
		t.Fatal("cannot create an admin with an inaccessible generated password")
	}
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM users").Scan(&count); err != nil || count != 0 {
		t.Fatalf("failed bootstrap left %d users, err %v", count, err)
	}
	if err := os.Remove(passwordPath); err != nil {
		t.Fatal(err)
	}
	if err := svc.BootstrapInitialAdmin(ctx); err != nil {
		t.Fatal(err)
	}
	password, err := os.ReadFile(passwordPath)
	if err != nil {
		t.Fatal(err)
	}
	var hash string
	if err := db.QueryRow("SELECT password_hash FROM users WHERE username = 'admin'").Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if ok, err := VerifyPassword(ctx, strings.TrimSpace(string(password)), hash); err != nil || !ok {
		t.Fatal("published password does not match the admin credential")
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(passwordPath)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatal("bootstrap file must be readable only by its owner")
		}
	}
}
