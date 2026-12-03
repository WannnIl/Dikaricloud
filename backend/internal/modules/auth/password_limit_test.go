package auth

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"dikaricloud/backend/internal/config"
	"dikaricloud/backend/internal/database"
)

func TestPasswordCapacityLeavesInvalidInviteCheap(t *testing.T) {
	db, err := database.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	svc := NewService(db, &config.Config{})
	for range cap(passwordSlots) {
		passwordSlots <- struct{}{}
	}
	t.Cleanup(func() {
		for range cap(passwordSlots) {
			<-passwordSlots
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	_, _, _, err = svc.RegisterWithInvite(ctx, RegisterInviteInput{
		InviteCode: "EXPIRED-EXAMPLE", Username: "family", Email: "family@example.test", Password: "ExamplePass123!",
	}, "", "")
	if !errors.Is(err, ErrInviteInvalid) {
		t.Fatalf("invalid invite must be rejected before waiting for password capacity: %v", err)
	}
	if _, err := HashPassword(ctx, "ExamplePass123!"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("request waiting for capacity must respect cancellation: %v", err)
	}
	if _, err := VerifyPassword(ctx, "ExamplePass123!", dummyHash); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("verification must also use the shared password capacity: %v", err)
	}
}
