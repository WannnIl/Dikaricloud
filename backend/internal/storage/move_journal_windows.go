package storage

import (
	"errors"
	"syscall"

	"golang.org/x/sys/windows"
)

func durableRename(src, dst string) error {
	from, err := windows.UTF16PtrFromString(src)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(dst)
	if err != nil {
		return err
	}
	err = windows.MoveFileEx(from, to, windows.MOVEFILE_WRITE_THROUGH)
	if errors.Is(err, windows.ERROR_NOT_SAME_DEVICE) {
		return syscall.EXDEV
	}
	return err
}

// SyncDirectory persists changes to directory entries where supported.
func SyncDirectory(string) error { return nil }
