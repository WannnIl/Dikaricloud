package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const localModeFile = privateDir + "/mode"

// A Cloud Files tag is not a name-surrogate reparse point. Only reopen an
// already bound stream root. Never follow a junction to find its marker.
func managedCloudRoot(path string) bool {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var tag struct{ Attr, Tag uint32 }
	if err := windows.GetFileInformationByHandleEx(h, windows.FileAttributeTagInfo, (*byte)(unsafe.Pointer(&tag)), uint32(unsafe.Sizeof(tag))); err != nil || tag.Tag&^0x0000f000 != 0x9000001a {
		return false
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return false
	}
	defer root.Close()
	mode, err := readBoundMode(root)
	return err == nil && mode == "stream"
}

func readBoundMode(root *os.Root) (string, error) {
	f, err := root.Open(localModeFile)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 16))
	if err != nil {
		return "", err
	}
	m := strings.TrimSpace(string(b))
	if m != "stream" && m != "mirror" {
		return "", errors.New("metadata mode sinkronisasi tidak valid")
	}
	return m, nil
}

func openDisk(dir string) (*disk, error) { return openModeDisk(dir, "mirror") }

func openModeDisk(dir, mode string) (*disk, error) {
	if mode == "" {
		mode = "mirror"
	}
	if mode != "mirror" && mode != "stream" {
		return nil, fmt.Errorf("mode sinkronisasi tidak dikenal: %q", mode)
	}
	d, err := openBaseDisk(dir, mode == "stream")
	if err != nil {
		return nil, err
	}
	if err := d.bindMode(mode); err != nil {
		d.close()
		return nil, err
	}
	return d, nil
}

func (d *disk) bindMode(mode string) error {
	stored, err := readBoundMode(d.r)
	if err == nil {
		if stored != mode {
			return errors.New("folder sudah memakai mode sinkronisasi lain. Pilih folder kosong yang berbeda")
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if mode == "stream" {
		if _, e := d.r.Lstat(privateDir + "/state.json"); e == nil {
			return errors.New("folder ini sudah memiliki indeks Mirror. Pilih folder kosong baru untuk Stream Files")
		} else if !errors.Is(e, os.ErrNotExist) {
			return e
		}
		f, err := d.r.Open(".")
		if err != nil {
			return err
		}
		entries, err := f.Readdirnames(2)
		f.Close()
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		for _, e := range entries {
			if !strings.EqualFold(e, privateDir) {
				return errors.New("untuk mulai Stream Files, pilih folder lokal khusus yang kosong")
			}
		}
	}
	tmp := randomName("mode-")
	f, err := d.r.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer d.r.Remove(tmp)
	_, err = f.WriteString(mode + "\n")
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return d.r.Rename(filepath.ToSlash(tmp), localModeFile)
}
