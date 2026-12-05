package shares

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"testing"

	"dikaricloud/backend/internal/modules/nodes"
)

func TestSharedReadBindsContentToRevision(t *testing.T) {
	svc, _, _ := testDrive(t)
	ctx := context.Background()
	file, err := svc.nodesSvc.CreateTextFile(ctx, "owner", nil, "notes.txt", "first")
	if err != nil {
		t.Fatal(err)
	}
	link, err := svc.CreateShare(ctx, "owner", CreateShareInput{NodeID: file.ID})
	if err != nil {
		t.Fatal(err)
	}
	rs, err := svc.ResolvePublicShare(ctx, link.Token)
	if err != nil {
		t.Fatal(err)
	}
	guard := shareReadGuard(ctx, &rs.RootNode, rs.ID, "", rs)
	opened, err := svc.openSharedFile(ctx, file, guard)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	if content, err := io.ReadAll(opened); err != nil || string(content) != "first" {
		t.Fatalf("shared snapshot: %q, %v", content, err)
	}
	if _, err := svc.nodesSvc.RenameNode(ctx, "owner", file.ID, "renamed.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := opened.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if content, err := io.ReadAll(opened); err != nil || string(content) != "first" {
		t.Fatalf("opened revision after rename: %q, %v", content, err)
	}
	if next, err := svc.openSharedFile(ctx, file, guard); !errors.Is(err, sql.ErrNoRows) {
		if next != nil {
			_ = next.Close()
		}
		t.Fatalf("stale catalog entry: %v", err)
	}
}

func TestSharedArchiveRechecksPermissionBeforeOpeningFile(t *testing.T) {
	svc, _, _ := testDrive(t)
	ctx := context.Background()
	file, err := svc.nodesSvc.CreateTextFile(ctx, "owner", nil, "notes.txt", "Shared content")
	if err != nil {
		t.Fatal(err)
	}
	grant, err := svc.CreateInternalShare(ctx, "owner", CreateInternalShareInput{NodeID: file.ID, RecipientUsername: "recipient", Permission: "VIEWER"})
	if err != nil {
		t.Fatal(err)
	}
	entries, err := svc.nodesSvc.ArchiveSelection(ctx, []nodes.ArchiveSource{{
		Root: *file, OwnerID: "owner",
		Guards: []func(*sql.Tx, string) error{shareReadGuard(ctx, file, grant.ID, "recipient", nil)},
	}})
	if err != nil || len(entries) != 1 {
		t.Fatalf("prepare archive: %v %v", entries, err)
	}
	if _, err := svc.DeleteInternalShare(ctx, "owner", grant.ID); err != nil {
		t.Fatal(err)
	}
	opened, err := entries[0].Open()
	if opened != nil {
		_ = opened.Close()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected revoked share to block the file open, got %v", err)
	}
}
