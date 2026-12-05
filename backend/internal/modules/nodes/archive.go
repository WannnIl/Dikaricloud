package nodes

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path"
	"strings"

	"dikaricloud/backend/internal/storage"
)

type ArchiveSource struct {
	Root    Node
	OwnerID string
	Guards  []func(*sql.Tx, string) error
}

func (s *Service) ArchiveEntries(ctx context.Context, owner string, roots []Node, guards ...func(*sql.Tx, string) error) ([]storage.ZipEntry, error) {
	sources := make([]ArchiveSource, 0, len(roots))
	for _, root := range roots {
		sources = append(sources, ArchiveSource{Root: root, OwnerID: owner, Guards: guards})
	}
	return s.ArchiveSelection(ctx, sources)
}

// ArchiveSelection walks the indexed tree with each root's owner and read guards.
// A file's indexed revision and guards are checked again when its bytes are opened.
func (s *Service) ArchiveSelection(ctx context.Context, sources []ArchiveSource) ([]storage.ZipEntry, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var entries []storage.ZipEntry
	names := make(map[string]bool, len(sources))
	for _, source := range sources {
		root, owner, guards := source.Root, source.OwnerID, source.Guards
		name := root.Name
		ext := path.Ext(name)
		for i := 1; names[strings.ToLower(name)]; i++ {
			name = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(root.Name, ext), i, ext)
		}
		names[strings.ToLower(name)] = true
		for _, guard := range guards {
			if err := guard(tx, root.RelPath); err != nil {
				return nil, ErrNodeChanged
			}
		}
		rows, err := tx.QueryContext(ctx, `WITH RECURSIVE tree(id,type,rel,rev,name) AS (
			SELECT id,type,rel_path,sha256,? FROM nodes WHERE id=? AND user_id=? AND rel_path=? AND is_trashed=0
			UNION ALL
			SELECT c.id,c.type,c.rel_path,c.sha256,tree.name||'/'||c.name FROM nodes c
			JOIN tree ON tree.id=c.parent_id WHERE c.user_id=? AND c.is_trashed=0)
			SELECT id,type,rel,rev,name FROM tree ORDER BY name`, name, root.ID, owner, root.RelPath, owner)
		if err != nil {
			return nil, err
		}
		start := len(entries)
		for rows.Next() {
			var id, kind, rel, rev, archiveName string
			if err = rows.Scan(&id, &kind, &rel, &rev, &archiveName); err != nil {
				rows.Close()
				return nil, err
			}
			entry := storage.ZipEntry{ArchiveName: archiveName, IsDir: kind == "FOLDER"}
			if !entry.IsDir {
				entry.Open = func() (*os.File, error) {
					return storage.OpenIndexedFile(ctx, s.db, s.cfg.DataDir, owner, id, rev, rel, guards...)
				}
			}
			entries = append(entries, entry)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
		if start == len(entries) {
			return nil, ErrNodeChanged
		}
	}
	return entries, nil
}
