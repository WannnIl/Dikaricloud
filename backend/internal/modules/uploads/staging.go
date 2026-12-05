package uploads

import (
	"context"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"dikaricloud/backend/internal/modules/nodes"
	"dikaricloud/backend/internal/storage"
)

// ReserveStaging accounts for short-lived multipart requests alongside resumable uploads.
// A negative maximum reserves the remaining space for a request of unknown length.
func (s *Service) ReserveStaging(ctx context.Context, ownerID string, maximum int64) (int64, func(), error) {
	s.staging.Lock()
	defer s.staging.Unlock()

	disk, err := storage.GetDiskUsage(s.cfg.UploadsDir())
	if err != nil {
		return 0, nil, err
	}
	var pending int64
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(total_size-COALESCE(staged_bytes,0)), 0)
		FROM upload_sessions WHERE expires_at > ?`, time.Now().UTC().Format(time.RFC3339)).Scan(&pending); err != nil {
		return 0, nil, err
	}
	diskBudget := int64(min(disk.FreeBytes, uint64(math.MaxInt64))) - nodes.UploadDiskMargin
	reserved := max(diskBudget-pending-s.transientStagingBytes, 0)
	if ownerID != "" {
		available, err := s.nodesSvc.AvailableUploadBytes(ctx, ownerID)
		if err != nil {
			return 0, nil, err
		}
		reserved = min(reserved, available)
	}
	if maximum >= 0 {
		reserved = min(reserved, maximum)
	}
	s.transientStagingBytes += reserved
	var once sync.Once
	return reserved, func() {
		once.Do(func() {
			s.staging.Lock()
			s.transientStagingBytes -= reserved
			s.staging.Unlock()
		})
	}, nil
}

const stagingUUID = "[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}"

var (
	transientStageFile = regexp.MustCompile(`^(?:batch-[0-9]{1,10}|shared-` + stagingUUID + `)\.part$`)
	transientCopyDir   = regexp.MustCompile(`^shared-copy-` + stagingUUID + `$`)
)

// RecoverTransientStaging runs after move recovery and before the server accepts uploads.
func RecoverTransientStaging(uploadsDir string) error {
	dir, err := os.Open(uploadsDir)
	if err != nil {
		return err
	}
	defer dir.Close()
	var cleanupErr error
	for {
		entries, readErr := dir.ReadDir(128)
		for _, entry := range entries {
			path := filepath.Join(uploadsDir, entry.Name())
			switch {
			case entry.Type().IsRegular() && transientStageFile.MatchString(entry.Name()):
				err = os.Remove(path)
			case entry.IsDir() && transientCopyDir.MatchString(entry.Name()):
				err = os.RemoveAll(path)
			default:
				continue
			}
			if err != nil && !errors.Is(err, os.ErrNotExist) && cleanupErr == nil {
				cleanupErr = err
			}
		}
		if errors.Is(readErr, io.EOF) {
			return cleanupErr
		}
		if readErr != nil {
			return errors.Join(cleanupErr, readErr)
		}
	}
}
