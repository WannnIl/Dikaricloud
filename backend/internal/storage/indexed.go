package storage

import (
	"context"
	"database/sql"
	"errors"
	"os"
)

func OpenIndexedFile(ctx context.Context, db *sql.DB, dataDir, owner, nodeID, revision, expectedPath string, guards ...func(*sql.Tx, string) error) (*os.File, error) {
	var f *os.File
	err := WithIndexedFile(ctx, db, dataDir, owner, nodeID, revision, expectedPath, false, func(p string) error {
		var openErr error
		f, openErr = openMovableFile(p)
		return openErr
	}, guards...)
	return f, err
}

// WithIndexedFile pins the catalog entry while the caller opens its bytes.
// Application writers replace files by rename, so the opened handle stays on
// the same revision after this short lock is released.
func WithIndexedFile(ctx context.Context, db *sql.DB, dataDir, owner, nodeID, revision, expectedPath string, includeTrash bool, visit func(string) error, guards ...func(*sql.Tx, string) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Start a SQLite write transaction without updating a row or firing triggers.
	if _, err = tx.ExecContext(ctx, "UPDATE nodes SET thumb_status=thumb_status WHERE 0"); err != nil {
		return err
	}
	var rel string
	var trashed bool
	err = tx.QueryRowContext(ctx, `SELECT rel_path,is_trashed FROM nodes WHERE user_id=? AND id=? AND sha256=?
		AND type='FILE' AND (is_trashed=0 OR ?)`, owner, nodeID, revision, includeTrash).Scan(&rel, &trashed)
	if err != nil {
		return err
	}
	if expectedPath != "" && expectedPath != rel {
		return sql.ErrNoRows
	}
	for _, guard := range guards {
		if err = guard(tx, rel); err != nil {
			return err
		}
	}
	var p string
	if trashed {
		err = tx.QueryRowContext(ctx, `WITH RECURSIVE chain(id,parent_id,root,path) AS (
			SELECT id,parent_id,trash_root_item,CASE WHEN trash_root_item=1 THEN id ELSE name END
			FROM nodes WHERE user_id=? AND id=?
			UNION ALL
			SELECT p.id,p.parent_id,p.trash_root_item,(CASE WHEN p.trash_root_item=1 THEN p.id ELSE p.name END)||'/'||c.path
			FROM nodes p JOIN chain c ON p.id=c.parent_id WHERE p.user_id=? AND p.is_trashed=1 AND c.root=0)
			SELECT path FROM chain WHERE root=1`, owner, nodeID, owner).Scan(&rel)
		if err != nil {
			return err
		}
		p, err = ResolveUserTrashPath(dataDir, owner, rel)
	} else {
		p, err = ResolveUserFile(dataDir, owner, rel)
	}
	if err != nil {
		return err
	}
	info, err := os.Lstat(p)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("file indeks bukan file biasa")
	}
	return visit(p)
}
