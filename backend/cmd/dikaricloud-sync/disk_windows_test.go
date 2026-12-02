package main

import (
	"errors"
	"os"
	"testing"
)

func TestPCPathRules(t *testing.T) {
	for _, p := range []string{"../x", "a\\b", "a:x", "CON.txt", "con .zip", "Lpt¹.doc", "COM1.cfg", "NUL", "file.", "test?", "DIR~1/x", ".Dikaricloud-sync/state.json", "a/Thumbs.db", ".", "/f", "a//b", "a/../b"} {
		if safePath(p) {
			t.Errorf("unsafe path accepted: %q", p)
		}
	}
	if !safePath("Arsip/2026/catatan.txt") {
		t.Fatal("ordinary path rejected")
	}
}
func TestLocalReplaceGuards(t *testing.T) {
	d, err := openDisk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	write := func(p, s string) {
		t.Helper()
		if err := d.r.WriteFile(p, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	content := func(p string) string {
		t.Helper()
		b, err := d.r.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	write("note", "first")
	sum, err := d.hash("note")
	if err != nil {
		t.Fatal(err)
	}
	staged := randomName("test-")
	write(staged, "new")
	if err = d.install(staged, "note", ""); err == nil || content("note") != "first" {
		t.Fatal("create replaced existing file", err)
	}
	write("note", "edited")
	if err = d.install(staged, "note", sum); err == nil || content("note") != "edited" {
		t.Fatal("concurrent edit overwritten", err)
	}
	sum, err = d.hash("note")
	if err != nil {
		t.Fatal(err)
	}
	if err = d.install(staged, "note", sum); err != nil {
		t.Fatal(err)
	}
	if content("note") != "new" {
		t.Fatal("did not install replacement")
	}
}
func TestStateBindingAndLock(t *testing.T) {
	dir := t.TempDir()
	d, err := openDisk(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	if another, err := openDisk(dir); err == nil {
		another.close()
		t.Fatal("second client obtained lock")
	}
	s, err := d.load("https://drive.test", "one", "")
	if err != nil {
		t.Fatal(err)
	}
	s.Files["name"] = record{ID: "a", Hash: "test"}
	if err = d.save(s); err != nil {
		t.Fatal(err)
	}
	saved, err := d.load(s.Server, "one", "")
	if err != nil || saved.Files["name"].ID != "a" {
		t.Fatal("state was lost", err)
	}
	if _, err = d.load(s.Server, "two", ""); err == nil {
		t.Fatal("cross-account binding")
	}
	if _, err = d.load(s.Server, "one", "another"); err == nil {
		t.Fatal("cross-folder binding")
	}
	if _, err = d.r.Lstat("missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}
