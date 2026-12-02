package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const defaultStreamCache int64 = 4 << 30

func checkSyncOptions(mode string, cacheBytes int64) error {
	switch mode {
	case "", "mirror":
		return nil
	case "stream":
		if cacheBytes < 1<<20 || cacheBytes > 1<<50 {
			return errors.New("masukkan batas cache Stream minimal 1 MiB dan maksimal 1 PiB")
		}
		return nil
	default:
		return fmt.Errorf("mode sinkronisasi tidak dikenal: %q", mode)
	}
}

// CfUnregisterSyncRoot preserves full files and removes online-only placeholders.
// Catch dirty partial files before Windows starts that irreversible traversal.
func detachInstalledStream(dir string) error {
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		return removeExplorerStreamRoot(dir)
	} else if err != nil {
		return err
	}
	d, err := openModeDisk(dir, "stream")
	if err != nil {
		return err
	}
	defer d.close()
	err = filepath.WalkDir(dir, func(p string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == dir {
			return nil
		}
		if strings.EqualFold(entry.Name(), privateDir) && entry.IsDir() {
			return filepath.SkipDir
		}
		i, err := entry.Info()
		if err != nil {
			return err
		}
		if !reparse(i) {
			return nil
		}
		state, err := inspectCloudFile(p)
		if err != nil {
			return err
		}
		if state.Placeholder && state.Partial && !state.InSync {
			return fmt.Errorf("selesaikan sinkronisasi %s sebelum memutus folder ini", p)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return removeExplorerStreamRoot(dir)
}
