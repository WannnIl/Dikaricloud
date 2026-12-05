package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type fileMove struct {
	Source, Destination string
	Backup              string `json:",omitempty"`
}

// The transaction must stay open until the disk rename and catalog commit agree,
// even when the original HTTP request disconnects.
func CommitFileMove(ctx context.Context, db *sql.DB, tx *sql.Tx, dataDir, src, dst string) error {
	return commitFileMove(ctx, db, tx, dataDir, src, dst, "")
}

// CommitFileReplacement moves the former destination to trash in the same
// recoverable operation that installs the new file.
func CommitFileReplacement(ctx context.Context, db *sql.DB, tx *sql.Tx, dataDir, src, dst, backup string) error {
	return commitFileMove(ctx, db, tx, dataDir, src, dst, backup)
}

func commitFileMove(ctx context.Context, db *sql.DB, tx *sql.Tx, dataDir, src, dst, backup string) error {
	dataDir, err := filepath.EvalSymlinks(dataDir)
	if err != nil {
		return err
	}
	dataDir, err = filepath.Abs(dataDir)
	if err != nil {
		return err
	}
	source, err := filepath.Rel(dataDir, src)
	if err != nil || !filepath.IsLocal(source) {
		return ErrPathTraversal
	}
	destination, err := filepath.Rel(dataDir, dst)
	if err != nil || !filepath.IsLocal(destination) {
		return ErrPathTraversal
	}
	dir := filepath.Join(dataDir, ".moves")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err := syncMoveDir(dataDir); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0750); err != nil {
		return err
	}
	from, err := os.Lstat(src)
	if err != nil {
		return err
	}
	into, err := os.Lstat(dst)
	var backupRel string
	if backup != "" {
		if err != nil {
			return err
		}
		if !from.Mode().IsRegular() || !into.Mode().IsRegular() || source == destination {
			return fs.ErrInvalid
		}
		backupRel, err = filepath.Rel(dataDir, backup)
		if err != nil || !filepath.IsLocal(backupRel) || backupRel == source || backupRel == destination {
			return ErrPathTraversal
		}
		if _, err := os.Lstat(backup); err == nil {
			return fs.ErrExist
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(backup), 0750); err != nil {
			return err
		}
	} else if err == nil && !(runtime.GOOS == "windows" && strings.EqualFold(src, dst) && os.SameFile(from, into)) {
		return fs.ErrExist
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	tmp, err := os.CreateTemp(dir, "intent-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	err = json.NewEncoder(tmp).Encode(fileMove{Source: source, Destination: destination, Backup: backupRel})
	if err == nil {
		err = tmp.Sync()
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	marker := tmp.Name() + ".json"
	key := filepath.Base(marker)
	if _, err := tx.ExecContext(ctx, "INSERT INTO completed_file_moves(id) VALUES(?)", key); err != nil {
		return err
	}
	if err = durableRename(tmp.Name(), marker); err != nil {
		return err
	}
	if backup != "" {
		if err = durableRename(dst, backup); err != nil {
			_ = tx.Rollback()
			return errors.Join(err, recoverFileMove(context.WithoutCancel(ctx), db, dataDir, marker))
		}
	}
	if err = durableRename(src, dst); err != nil {
		_ = tx.Rollback()
		return errors.Join(err, recoverFileMove(context.WithoutCancel(ctx), db, dataDir, marker))
	}
	// A commit error can be ambiguous. The committed marker decides recovery.
	if err = tx.Commit(); err != nil {
		_ = tx.Rollback()
		return errors.Join(err, recoverFileMove(context.WithoutCancel(ctx), db, dataDir, marker))
	}
	if err = removeMoveIntent(marker); err == nil {
		_, _ = db.ExecContext(ctx, "DELETE FROM completed_file_moves WHERE id=?", key)
	}
	return nil
}

// RecoverFileMoves runs before any request or maintenance worker can touch the catalog.
func RecoverFileMoves(ctx context.Context, db *sql.DB, dataDir string) error {
	dir := filepath.Join(dataDir, ".moves")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Type().IsRegular() && strings.HasPrefix(entry.Name(), "intent-") && strings.HasSuffix(entry.Name(), ".json") {
			if err := recoverFileMove(ctx, db, dataDir, filepath.Join(dir, entry.Name())); err != nil {
				return fmt.Errorf("recover file move %s: %w", entry.Name(), err)
			}
		}
	}
	_, err = db.ExecContext(ctx, "DELETE FROM completed_file_moves")
	return err
}

func recoverFileMove(ctx context.Context, db *sql.DB, dataDir, marker string) error {
	var committed bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM completed_file_moves WHERE id=?)", filepath.Base(marker)).Scan(&committed); err != nil {
		return err
	}
	if !committed {
		raw, err := os.ReadFile(marker)
		if err != nil {
			return err
		}
		var move fileMove
		if err := json.Unmarshal(raw, &move); err != nil {
			return err
		}
		root, err := os.OpenRoot(dataDir)
		if err != nil {
			return err
		}
		defer root.Close()
		if move.Backup != "" {
			if err := recoverFileReplacement(root, dataDir, move); err != nil {
				return err
			}
			return removeMoveIntent(marker)
		}
		from, fromErr := root.Lstat(move.Source)
		into, intoErr := root.Lstat(move.Destination)
		switch {
		case fromErr == nil && errors.Is(intoErr, fs.ErrNotExist):
			// The physical rename never happened.
		case errors.Is(fromErr, fs.ErrNotExist) && intoErr == nil,
			runtime.GOOS == "windows" && fromErr == nil && intoErr == nil && strings.EqualFold(move.Source, move.Destination) && os.SameFile(from, into):
			if err := root.Rename(move.Destination, move.Source); err != nil {
				return err
			}
			if err := syncMoveParents(filepath.Join(dataDir, move.Source), filepath.Join(dataDir, move.Destination)); err != nil {
				return err
			}
		default:
			return fmt.Errorf("status lokasi file tidak dapat direkonsiliasi: %s dan %s", move.Source, move.Destination)
		}
	}
	return removeMoveIntent(marker)
}

func recoverFileReplacement(root *os.Root, dataDir string, move fileMove) error {
	_, srcErr := root.Lstat(move.Source)
	_, dstErr := root.Lstat(move.Destination)
	_, backupErr := root.Lstat(move.Backup)
	rename := func(from, to string) error {
		if err := root.Rename(from, to); err != nil {
			return err
		}
		return syncMoveParents(filepath.Join(dataDir, from), filepath.Join(dataDir, to))
	}
	switch {
	case srcErr == nil && dstErr == nil && errors.Is(backupErr, fs.ErrNotExist):
		return nil
	case srcErr == nil && errors.Is(dstErr, fs.ErrNotExist) && backupErr == nil:
		return rename(move.Backup, move.Destination)
	case errors.Is(srcErr, fs.ErrNotExist) && dstErr == nil && backupErr == nil:
		if err := rename(move.Destination, move.Source); err != nil {
			return err
		}
		return rename(move.Backup, move.Destination)
	default:
		return fmt.Errorf("status penggantian file tidak dapat direkonsiliasi: %s dan %s", move.Source, move.Destination)
	}
}

func syncMoveParents(src, dst string) error {
	if filepath.Dir(src) == filepath.Dir(dst) {
		return syncMoveDir(filepath.Dir(src))
	}
	return errors.Join(syncMoveDir(filepath.Dir(src)), syncMoveDir(filepath.Dir(dst)))
}

func removeMoveIntent(marker string) error {
	if err := os.Remove(marker); err != nil {
		return err
	}
	return syncMoveDir(filepath.Dir(marker))
}
