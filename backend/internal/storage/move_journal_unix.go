//go:build !windows

package storage

import (
	"errors"
	"os"
)

func durableRename(src, dst string) error {
	if err := os.Rename(src, dst); err != nil {
		return err
	}
	return syncMoveParents(src, dst)
}

// SyncDirectory persists changes to directory entries where supported.
func SyncDirectory(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}
