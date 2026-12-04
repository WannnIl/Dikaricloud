package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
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

var uploadSessionID = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

// UploadStagingPath uses the current data mount even after a backup is relocated.
func UploadStagingPath(uploadsDir, uploadID string) (string, error) {
	if uploadsDir == "" || !uploadSessionID.MatchString(uploadID) {
		return "", errors.New("invalid upload staging path")
	}
	return filepath.Join(uploadsDir, uploadID+".part"), nil
}

func RemoveUploadStaging(ctx context.Context, db *sql.DB, uploadsDir, uploadID string) error {
	path, err := UploadStagingPath(uploadsDir, uploadID)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_, err = db.ExecContext(ctx, "DELETE FROM upload_staging_cleanup WHERE upload_id = ?", uploadID)
	return err
}

func PurgeUploadStaging(ctx context.Context, db *sql.DB, uploadsDir, expiredBefore string) (int64, error) {
	result, err := db.ExecContext(ctx, "DELETE FROM upload_sessions WHERE expires_at <= ?", expiredBefore)
	if err != nil {
		return 0, err
	}
	expired, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}

	var cleanupErr error
	var after string
	for {
		rows, err := db.QueryContext(ctx, `SELECT upload_id FROM upload_staging_cleanup
			WHERE upload_id > ? ORDER BY upload_id LIMIT 256`, after)
		if err != nil {
			return expired, errors.Join(cleanupErr, err)
		}
		var pending []string
		for rows.Next() {
			var uploadID string
			if err := rows.Scan(&uploadID); err != nil {
				rows.Close()
				return expired, errors.Join(cleanupErr, err)
			}
			pending = append(pending, uploadID)
		}
		err = rows.Err()
		rows.Close()
		if err != nil || len(pending) == 0 {
			return expired, errors.Join(cleanupErr, err)
		}
		for _, uploadID := range pending {
			// Failed or interrupted unlinks keep their queue entry for the next pass.
			if err := RemoveUploadStaging(ctx, db, uploadsDir, uploadID); err != nil && cleanupErr == nil {
				cleanupErr = fmt.Errorf("remove staging for upload %s: %w", uploadID, err)
			}
			after = uploadID
		}
	}
}

func OptimizeAndReconcile(ctx context.Context, db *sql.DB, uploadsDir string) (map[string]any, error) {
	nowStr := time.Now().UTC().Format(time.RFC3339)

	sessRes, err := db.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at <= ?", nowStr)
	if err != nil {
		return nil, fmt.Errorf("purge expired sessions: %w", err)
	}
	expiredSessions, _ := sessRes.RowsAffected()

	expiredUploads, err := PurgeUploadStaging(ctx, db, uploadsDir, nowStr)
	if err != nil {
		return nil, err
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
