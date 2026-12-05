package main

import (
	"encoding/hex"
	"errors"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const mirrorRecoveryDir = privateDir + "/recovery"

// A stopped Mirror leaves only disposable cloud downloads and local versions
// that were temporarily set aside. Recover both while holding the root lock.
func (d *disk) recoverMirrorFiles() error {
	entries, err := fs.ReadDir(d.r.FS(), privateDir)
	if err != nil {
		return err
	}
	var firstErr error
	for _, entry := range entries {
		suffix, ok := strings.CutPrefix(entry.Name(), "download-")
		if !ok || len(suffix) != 32 {
			continue
		}
		if _, err := hex.DecodeString(suffix); err != nil {
			continue
		}
		info, err := entry.Info()
		if err == nil && info.Mode().IsRegular() && !reparse(info) {
			err = d.r.Remove(privateDir + "/" + entry.Name())
		}
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if _, err := d.r.Lstat(mirrorRecoveryDir); errors.Is(err, os.ErrNotExist) {
		return firstErr
	} else if err != nil {
		return errors.Join(firstErr, err)
	}
	err = fs.WalkDir(d.r.FS(), mirrorRecoveryDir, func(backup string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if reparse(info) {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		rel := strings.TrimPrefix(backup, mirrorRecoveryDir+"/")
		if !safePath(rel) {
			return nil
		}
		if err := d.recoverMirrorFile(rel, backup, info); err != nil && firstErr == nil {
			firstErr = err
		}
		return nil
	})
	return errors.Join(firstErr, err)
}

func (d *disk) recoverMirrorFile(rel, backup string, info fs.FileInfo) error {
	// Do not overwrite a file created by the user while Mirror was stopped.
	current, err := d.r.Lstat(rel)
	switch {
	case err == nil:
		if current.Mode().IsRegular() && !reparse(current) && os.SameFile(info, current) {
			return d.r.Remove(backup)
		}
	case errors.Is(err, os.ErrNotExist):
		release, lockErr := lockStreamParents(d.r.Name(), rel)
		if lockErr == nil {
			defer release()
			if err := d.r.Link(backup, rel); err == nil {
				return d.r.Remove(backup)
			} else if !errors.Is(err, os.ErrExist) {
				return err
			}
		}
	default:
		return err
	}

	// A missing parent or a conflicting destination leaves the old bytes in a
	// separate recovery copy so a later download can reuse the staging path.
	recovered := randomName("recovered-") + "/" + rel
	if err := d.r.MkdirAll(path.Dir(recovered), 0700); err != nil {
		return err
	}
	if err := d.r.Rename(backup, recovered); err != nil {
		return err
	}
	log.Printf("Salinan Mirror dipulihkan ke %q", filepath.Join(d.r.Name(), filepath.FromSlash(recovered)))
	return nil
}
