package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// Use app-created aliases to temporary directories for all collision and cleanup tests.
func temporaryDriveRoot(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, privateDir), 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func temporaryDrive(t *testing.T, dir, letter string) *driveMapping {
	t.Helper()
	m, err := mountDrive(dir, letter)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.close() })
	return m
}

func assertDriveFile(t *testing.T, directory, expected string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(directory, "drive-test.txt"))
	if err != nil || string(data) != expected {
		t.Fatalf("read marker in %q: got %q, want %q, error %v", directory, data, expected, err)
	}
}

func assertDriveVisible(t *testing.T, letter string, wantVisible bool) {
	t.Helper()
	if len(letter) != 2 || letter[0] < 'A' || letter[0] > 'Z' || letter[1] != ':' {
		t.Fatalf("unexpected drive letter %q", letter)
	}
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		t.Fatal(err)
	}
	if visible := mask&(uint32(1)<<(letter[0]-'A')) != 0; visible != wantVisible {
		t.Fatalf("Windows visibility for %s = %v, want %v", letter, visible, wantVisible)
	}
}

func TestPCDriveVisibleAndConflictSafe(t *testing.T) {
	root := temporaryDriveRoot(t)
	m := temporaryDrive(t, root, "")
	assertDriveVisible(t, m.letter, true)
	alias := m.letter + "\\"
	originalInfo, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	aliasInfo, err := os.Stat(alias)
	if err != nil || !os.SameFile(originalInfo, aliasInfo) {
		t.Fatalf("drive %s does not resolve to the temporary sync directory: %v", m.letter, err)
	}
	if err := os.WriteFile(filepath.Join(alias, "drive-test.txt"), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	assertDriveFile(t, root, "original")
	if other, err := mountDrive(temporaryDriveRoot(t), m.letter); err == nil {
		_ = other.close()
		t.Fatal("occupied drive letter accepted for a different directory")
	}
	assertDriveFile(t, alias, "original")
	if err := m.close(); err != nil {
		t.Fatal(err)
	}
	assertDriveVisible(t, m.letter, false)
	assertDriveFile(t, root, "original")
}

func TestPCDriveReusesSameDirectory(t *testing.T) {
	root := temporaryDriveRoot(t)
	first := temporaryDrive(t, root, "")
	resumed := temporaryDrive(t, root, "")
	if resumed.letter != first.letter {
		t.Fatalf("reconnect created another drive: first %s, new %s", first.letter, resumed.letter)
	}
	if err := resumed.close(); err != nil {
		t.Fatal(err)
	}
	assertDriveVisible(t, first.letter, false)
}

func TestPCDriveCleanupPreservesReplacement(t *testing.T) {
	original := temporaryDriveRoot(t)
	m := temporaryDrive(t, original, "")
	// Simulate removal by a different Windows tool. Remove only the exact alias
	// from this test, even if another process were to change the active mapping.
	letter, err := windows.UTF16PtrFromString(m.letter)
	if err != nil {
		t.Fatal(err)
	}
	var buf [32768]uint16
	n, err := windows.QueryDosDevice(letter, &buf[0], uint32(len(buf)))
	if err != nil {
		t.Fatal(err)
	}
	target := windows.UTF16ToString(buf[:n])
	if !strings.EqualFold(target, "\\??\\"+original) {
		t.Fatalf("refusing to remove unexpected DOS device target %q", target)
	}
	flags := uint32(windows.DDD_EXACT_MATCH_ON_REMOVE | windows.DDD_RAW_TARGET_PATH | windows.DDD_REMOVE_DEFINITION)
	if err := windows.DefineDosDevice(flags, letter, &buf[0]); err != nil {
		t.Fatal(err)
	}
	second := temporaryDriveRoot(t)
	if err := os.WriteFile(filepath.Join(second, "drive-test.txt"), []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	replacement := temporaryDrive(t, second, m.letter)
	_ = m.close()
	assertDriveFile(t, replacement.letter+"\\", "replacement")
}
