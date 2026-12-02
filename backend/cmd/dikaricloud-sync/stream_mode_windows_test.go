package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestModeBindingProtectsExistingFiles(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(file, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if d, e := openModeDisk(dir, "stream"); e == nil {
		d.close()
		t.Fatal("accepted populated directory for streaming")
	}
	if b, e := os.ReadFile(file); e != nil || string(b) != "keep" {
		t.Fatal("existing file changed")
	}
	mirror, e := openDisk(dir)
	if e != nil {
		t.Fatal(e)
	}
	mirror.close()
	if d, e := openModeDisk(dir, "stream"); e == nil {
		d.close()
		t.Fatal("accepted mirror folder for streaming")
	}
	dir = t.TempDir()
	stream, e := openModeDisk(dir, "stream")
	if e != nil {
		t.Fatal(e)
	}
	stream.close()
	if d, e := openDisk(dir); e == nil {
		d.close()
		t.Fatal("mirror accepted existing streaming folder")
	}
	stream, e = openModeDisk(dir, "stream")
	if e != nil {
		t.Fatal(e)
	}
	stream.close()
}
