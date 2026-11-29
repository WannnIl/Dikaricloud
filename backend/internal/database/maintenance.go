package database

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type BackupInfo struct {
	Name      string `json:"name"`
	SizeBytes int64  `json:"sizeBytes"`
	CreatedAt string `json:"createdAt"`
}

func CreateOnlineBackup(ctx context.Context, db *sql.DB, dataDir string, keepLast int) (*BackupInfo, error) {
	if keepLast <= 0 {
		keepLast = 7
	}
	backupsDir := filepath.Join(dataDir, "backups")
	if err := os.MkdirAll(backupsDir, 0o750); err != nil {
		return nil, fmt.Errorf("create backups dir: %w", err)
	}

	tmp, err := os.CreateTemp(backupsDir, ".backup-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", tmp.Name()); err != nil {
		return nil, fmt.Errorf("vacuum into backup: %w", err)
	}
	stamp := time.Now().UTC().Format("20060102-150405.000000000")
	suffix := strings.TrimPrefix(filepath.Base(tmp.Name()), ".backup-")
	name := "dikaricloud-backup-" + stamp + "-" + suffix + ".db"
	dstPath := filepath.Join(backupsDir, name)
	if err := os.Rename(tmp.Name(), dstPath); err != nil {
		return nil, err
	}

	fi, err := os.Stat(dstPath)
	if err != nil {
		return nil, fmt.Errorf("stat backup: %w", err)
	}

	// Prune old backups beyond keepLast
	if existing, err := ListBackups(dataDir); err == nil && len(existing) > keepLast {
		for _, old := range existing[keepLast:] {
			_ = os.Remove(filepath.Join(backupsDir, old.Name))
		}
	}

	return &BackupInfo{
		Name:      name,
		SizeBytes: fi.Size(),
		CreatedAt: fi.ModTime().UTC().Format(time.RFC3339),
	}, nil
}

func ListBackups(dataDir string) ([]BackupInfo, error) {
	backupsDir := filepath.Join(dataDir, "backups")
	entries, err := os.ReadDir(backupsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []BackupInfo{}, nil
		}
		return nil, err
	}

	out := make([]BackupInfo, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "dikaricloud-backup-") || !strings.HasSuffix(e.Name(), ".db") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, BackupInfo{
			Name:      e.Name(),
			SizeBytes: info.Size(),
			CreatedAt: info.ModTime().UTC().Format(time.RFC3339),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Name > out[j].Name
	})
	return out, nil
}

func OptimizeAndReconcile(ctx context.Context, db *sql.DB, uploadsDir string) (map[string]any, error) {
	nowStr := time.Now().UTC().Format(time.RFC3339)

	sessRes, err := db.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at <= ?", nowStr)
	if err != nil {
		return nil, fmt.Errorf("purge expired sessions: %w", err)
	}
	expiredSessions, _ := sessRes.RowsAffected()

	var expiredUploads int64
	rows, err := db.QueryContext(ctx, "SELECT id, temp_path FROM upload_sessions WHERE expires_at <= ?", nowStr)
	if err == nil {
		type expUp struct{ id, path string }
		var items []expUp
		for rows.Next() {
			var it expUp
			if rows.Scan(&it.id, &it.path) == nil {
				items = append(items, it)
			}
		}
		rows.Close()

		for _, it := range items {
			res, err := db.ExecContext(ctx, "DELETE FROM upload_sessions WHERE id = ? AND expires_at <= ?", it.id, nowStr)
			if err != nil {
				return nil, err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				continue
			}
			expiredUploads++
			if it.path != "" {
				_ = os.Remove(it.path)
			} else if uploadsDir != "" {
				_ = os.Remove(filepath.Join(uploadsDir, it.id+".part"))
			}
		}
	}

	reconcileRes, err := db.ExecContext(ctx, `
		UPDATE users
		SET used_bytes = COALESCE((
			SELECT SUM(n.size_bytes) FROM nodes n WHERE n.user_id = users.id AND n.type = 'FILE'
		), 0),
		updated_at = ?
	`, nowStr)
	if err != nil {
		return nil, fmt.Errorf("reconcile user quotas: %w", err)
	}
	reconciledUsers, _ := reconcileRes.RowsAffected()

	_, _ = db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
	_, _ = db.ExecContext(ctx, "PRAGMA optimize")

	return map[string]any{
		"expiredSessionsPurged": expiredSessions,
		"expiredUploadsPurged":  expiredUploads,
		"reconciledUsers":       reconciledUsers,
		"optimizedAt":           nowStr,
	}, nil
}
