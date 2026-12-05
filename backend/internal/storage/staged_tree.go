package storage

import (
	"io/fs"
	"path/filepath"
)

// SyncStagedTree persists the directory entries of a staged copy before publishing it.
func SyncStagedTree(root string) error {
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() {
			return err
		}
		return SyncDirectory(path)
	})
}
