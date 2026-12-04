package shares

import (
	"context"
	"database/sql"
	"os"
	"strings"

	"dikaricloud/backend/internal/modules/nodes"
	"dikaricloud/backend/internal/storage"
)

func (s *Service) openSharedFile(ctx context.Context, target *nodes.Node, guard func(*sql.Tx, string) error) (*os.File, error) {
	return storage.OpenIndexedFile(ctx, s.db, s.cfg.DataDir, target.UserID, target.ID, target.SHA256, target.RelPath, guard)
}

func shareReadGuard(ctx context.Context, root *nodes.Node, shareID, recipient string, public *ResolvedShare) func(*sql.Tx, string) error {
	return func(tx *sql.Tx, rel string) error {
		var current string
		err := tx.QueryRowContext(ctx, "SELECT n.rel_path FROM nodes n JOIN users u ON u.id=n.user_id WHERE n.id=? AND n.user_id=? AND n.is_trashed=0 AND u.is_active=1", root.ID, root.UserID).Scan(&current)
		if err != nil {
			return err
		}
		if rel != current && (root.Type != "FOLDER" || !strings.HasPrefix(rel, current+"/")) {
			return sql.ErrNoRows
		}
		var active int
		if public == nil {
			return tx.QueryRowContext(ctx, "SELECT 1 FROM user_shares WHERE id=? AND node_id=? AND owner_id=? AND (recipient_id=? OR is_family_wide=1)", shareID, root.ID, root.UserID, recipient).Scan(&active)
		}
		return tx.QueryRowContext(ctx, "SELECT 1 FROM shares WHERE id=? AND node_id=? AND creator_id=? AND is_active=1 AND password_hash IS ? AND permission=? AND (expires_at IS NULL OR unixepoch(expires_at)>unixepoch())",
			public.ID, root.ID, root.UserID, public.PasswordHash, public.Permission).Scan(&active)
	}
}
