package main

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
)

func TestMirrorRecoveryPreservesDownloadsAndUserEdits(t *testing.T) {
	d, err := openDisk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()

	const recovery = privateDir + "/recovery"
	if err := d.r.MkdirAll(recovery, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, data string) {
		t.Helper()
		if err := d.r.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name, expected string) {
		t.Helper()
		b, err := d.r.ReadFile(name)
		if err != nil || string(b) != expected {
			t.Fatalf("%s: want %q, got %q: %v", name, expected, b, err)
		}
	}

	write(recovery+"/missing.txt", "last local version")
	finished := randomName("download-")
	write(finished, "downloaded bytes")
	if err := d.r.Link(finished, "finished.txt"); err != nil {
		t.Fatal(err)
	}
	write(recovery+"/changed.txt", "previous local edits")
	write("changed.txt", "newer local edits")

	if err := d.recoverMirrorFiles(); err != nil {
		t.Fatal(err)
	}
	read("missing.txt", "last local version")
	read("finished.txt", "downloaded bytes")
	read("changed.txt", "newer local edits")
	if _, err := d.r.Lstat(finished); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("staged hard link was not removed: %v", err)
	}
	file, err := d.openRegular("finished.txt")
	if err != nil {
		t.Fatal(err)
	}
	file.Close()

	entries, err := fs.ReadDir(d.r.FS(), privateDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "recovered-") {
			read(privateDir+"/"+entry.Name()+"/changed.txt", "previous local edits")
			if err := d.recoverMirrorFiles(); err != nil {
				t.Fatalf("retrying recovery: %v", err)
			}
			return
		}
	}
	t.Fatal("earlier local edits not preserved")
}
