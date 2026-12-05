package uploads

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"dikaricloud/backend/internal/config"
	"dikaricloud/backend/internal/database"
	"dikaricloud/backend/internal/media"
	"dikaricloud/backend/internal/modules/nodes"
	"dikaricloud/backend/internal/pkg/id"
	"dikaricloud/backend/internal/pkg/streamblock"
	"dikaricloud/backend/internal/storage"
)

var (
	ErrUploadNotFound    = errors.New("sesi upload tidak ditemukan atau sudah kedaluwarsa")
	ErrInvalidChunkIndex = errors.New("indeks chunk di luar batas")
	ErrInvalidChunkSize  = errors.New("ukuran data chunk tidak sesuai dengan ekspektasi")
	ErrChunkHashMismatch = errors.New("checksum SHA-256 chunk tidak cocok (data korup saat transmisi)")
	ErrUploadIncomplete  = errors.New("belum seluruh chunk selesai diunggah")
	ErrInvalidTotalSize  = errors.New("ukuran total file tidak valid")
)

type InitInput struct {
	Replacement  *syncCondition `json:"replacement,omitempty"`
	UserID       string
	ParentID     *string `json:"parentId"`
	FileName     string  `json:"fileName"`
	RelativePath string  `json:"relativePath"`
	TotalSize    int64   `json:"totalSize"`
	MimeType     string  `json:"mimeType"`
	ChunkSize    int64   `json:"chunkSize"`
	Resume       *bool   `json:"resume"`
}

type SessionStatus struct {
	UploadID       string  `json:"uploadId"`
	FileName       string  `json:"fileName"`
	TargetParentID *string `json:"targetParentId"`
	TotalSize      int64   `json:"totalSize"`
	ChunkSize      int64   `json:"chunkSize"`
	TotalChunks    int     `json:"totalChunks"`
	UploadedChunks []int   `json:"uploadedChunks"`
	ProgressPct    float64 `json:"progressPct"`
	Resumed        bool    `json:"resumed"`
	ExpiresAt      string  `json:"expiresAt"`
}

type Service struct {
	db                    *sql.DB
	cfg                   *config.Config
	nodesSvc              *nodes.Service
	thumbs                *media.ThumbnailService
	staging               sync.RWMutex // Serialize physical reservation admission with acknowledged writes.
	transientStagingBytes int64
	locks                 [256]sync.Mutex // Stable even across late chunk retries and session expiry.
	stopOnce              sync.Once
	stopCh                chan struct{}
}

func NewService(db *sql.DB, cfg *config.Config, nodesSvc *nodes.Service, thumbs *media.ThumbnailService) *Service {
	svc := &Service{
		db:       db,
		cfg:      cfg,
		nodesSvc: nodesSvc,
		thumbs:   thumbs,
		stopCh:   make(chan struct{}),
	}
	go svc.gcLoop()
	return svc
}

func (s *Service) Stop() {
	s.stopOnce.Do(func() {
		close(s.stopCh)
	})
}

func (s *Service) lockFor(uploadID string) *sync.Mutex {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(uploadID))
	return &s.locks[hash.Sum32()%uint32(len(s.locks))]
}

func (s *Service) InitUpload(ctx context.Context, in InitInput) (*SessionStatus, error) {
	if in.TotalSize < 0 {
		return nil, ErrInvalidTotalSize
	}

	chunkSize := s.cfg.ChunkSizeBytes
	if in.ChunkSize >= 256*1024 && in.ChunkSize <= s.cfg.MaxChunkSizeBytes {
		chunkSize = in.ChunkSize
	}
	totalChunks := 0
	if in.TotalSize > 0 {
		count := 1 + (in.TotalSize-1)/chunkSize
		if count > 1<<20 {
			return nil, ErrInvalidTotalSize
		}
		totalChunks = int(count)
	}
	targetParentID := in.ParentID
	if targetParentID != nil && strings.TrimSpace(*targetParentID) == "" {
		targetParentID = nil
	}

	var cleanFileName string
	var cleanRelPath string

	if strings.TrimSpace(in.RelativePath) != "" {
		segs, err := storage.SplitCleanRelPath(in.RelativePath)
		if err != nil {
			return nil, err
		}
		if len(segs) == 0 {
			return nil, storage.ErrInvalidName
		}
		cleanFileName = segs[len(segs)-1]
		cleanRelPath = strings.Join(segs, "/")
		if len(segs) > 1 {
			resolvedParentID, _, err := s.nodesSvc.EnsureFolderHierarchy(ctx, in.UserID, targetParentID, segs[:len(segs)-1])
			if err != nil {
				return nil, err
			}
			targetParentID = resolvedParentID
		} else if targetParentID != nil {
			p, err := s.nodesSvc.GetActiveNode(ctx, in.UserID, *targetParentID)
			if err != nil {
				return nil, err
			}
			if p.Type != "FOLDER" {
				return nil, nodes.ErrNotAFolder
			}
		}
	} else {
		fn, err := storage.SanitizeUploadSegment(in.FileName)
		if err != nil {
			return nil, err
		}
		cleanFileName = fn
		if targetParentID != nil {
			pNode, err := s.nodesSvc.GetActiveNode(ctx, in.UserID, *targetParentID)
			if err != nil {
				return nil, err
			}
			if pNode.Type != "FOLDER" {
				return nil, nodes.ErrNotAFolder
			}
			targetParentID = &pNode.ID
		}
	}

	allowResume := true
	if in.Resume != nil {
		allowResume = *in.Resume
	}

	// Attempt to resume existing active upload session if identical file target & size exist
	if allowResume && in.Replacement == nil && in.TotalSize > 0 {
		if existing, err := s.findResumableSession(ctx, in.UserID, targetParentID, cleanFileName, in.TotalSize); err == nil && existing != nil {
			return existing, nil
		}
	}

	var credit int64
	var guard string
	if cond := in.Replacement; cond != nil {
		if cond.ExpectedNodeID == "" || !isSHA256(cond.ExpectedSHA256) || !isSHA256(cond.SHA256) {
			return nil, errSyncConflict
		}
		var priorSize int64
		err := s.db.QueryRowContext(ctx, `SELECT size_bytes FROM nodes
			WHERE id=? AND user_id=? AND type='FILE' AND is_trashed=0 AND sha256=?
			AND rel_path=? AND name=? AND parent_id IS ?`,
			cond.ExpectedNodeID, in.UserID, cond.ExpectedSHA256, cond.ExpectedPath, cleanFileName, targetParentID).Scan(&priorSize)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errSyncConflict
		}
		if err != nil {
			return nil, err
		}
		credit = min(priorSize, in.TotalSize)
		guard = cond.fingerprint()
	}
	s.staging.Lock()
	defer s.staging.Unlock()
	disk, err := storage.GetDiskUsage(s.cfg.UploadsDir())
	if err != nil {
		return nil, err
	}
	diskBudget := max(int64(min(disk.FreeBytes, uint64(math.MaxInt64)))-nodes.UploadDiskMargin-s.transientStagingBytes, 0)

	uploadID := id.NewUUID()
	tempPath := filepath.Join(s.cfg.UploadsDir(), uploadID+".part")

	f, err := os.OpenFile(tempPath, os.O_CREATE|os.O_RDWR|os.O_EXCL, 0o640)
	if err != nil {
		return nil, fmt.Errorf("create staging file: %w", err)
	}
	if err := errors.Join(f.Sync(), f.Close(), storage.SyncDirectory(s.cfg.UploadsDir())); err != nil {
		_ = os.Remove(tempPath)
		return nil, err
	}

	bitmap := newBitmap(totalChunks)
	bitmapHex := hex.EncodeToString(bitmap)

	now := time.Now().UTC()
	expiresAt := now.Add(s.cfg.UploadSessionTTL)
	mimeType := strings.TrimSpace(in.MimeType)
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}

	insert, err := s.db.ExecContext(ctx, `
		INSERT INTO upload_sessions (
			id, user_id, target_parent_id, file_name, relative_path, mime_type,
			total_size, chunk_size, total_chunks, uploaded_bitmap, temp_path, expires_at, created_at, updated_at,
			replacement_credit, replacement_guard, staged_bytes
		) SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0
		FROM users WHERE id = ? AND (quota_bytes <= 0 OR ? = 0 OR
			? <= quota_bytes - used_bytes - (SELECT COALESCE(SUM(total_size-replacement_credit), 0) FROM upload_sessions WHERE user_id = ? AND expires_at > ?))
		AND (? = 0 OR ? <= ? - (SELECT COALESCE(SUM(total_size-COALESCE(staged_bytes,0)), 0) FROM upload_sessions WHERE expires_at > ?))
	`,
		uploadID, in.UserID, targetParentID, cleanFileName, cleanRelPath, mimeType,
		in.TotalSize, chunkSize, totalChunks, bitmapHex, tempPath,
		expiresAt.Format(time.RFC3339), now.Format(time.RFC3339), now.Format(time.RFC3339),
		credit, guard, in.UserID, in.TotalSize-credit, in.TotalSize-credit, in.UserID, now.Format(time.RFC3339),
		in.TotalSize, in.TotalSize, diskBudget, now.Format(time.RFC3339),
	)
	if err == nil {
		var n int64
		n, err = insert.RowsAffected()
		if err == nil && n == 0 {
			err = nodes.ErrQuotaExceeded
		}
	}
	if err != nil {
		_ = os.Remove(tempPath)
		return nil, err
	}

	pct := 0.0
	if totalChunks == 0 {
		pct = 100.0
	}

	return &SessionStatus{
		UploadID:       uploadID,
		FileName:       cleanFileName,
		TargetParentID: targetParentID,
		TotalSize:      in.TotalSize,
		ChunkSize:      chunkSize,
		TotalChunks:    totalChunks,
		UploadedChunks: []int{},
		ProgressPct:    pct,
		Resumed:        false,
		ExpiresAt:      expiresAt.Format(time.RFC3339),
	}, nil
}

func (s *Service) GetStatus(ctx context.Context, userID, uploadID string) (*SessionStatus, error) {
	rec, err := s.loadSession(ctx, userID, uploadID)
	if err != nil {
		return nil, err
	}
	uploaded := listUploadedChunks(rec.bitmap, rec.totalChunks)
	pct := calcProgress(len(uploaded), rec.totalChunks)
	return &SessionStatus{
		UploadID:       rec.id,
		FileName:       rec.fileName,
		TargetParentID: rec.targetParentID,
		TotalSize:      rec.totalSize,
		ChunkSize:      rec.chunkSize,
		TotalChunks:    rec.totalChunks,
		UploadedChunks: uploaded,
		ProgressPct:    pct,
		Resumed:        false,
		ExpiresAt:      rec.expiresAt,
	}, nil
}

func (s *Service) ExpectedChunkLength(ctx context.Context, userID, uploadID string, chunkIndex int) (int64, error) {
	var totalSize, chunkSize int64
	var totalChunks int
	err := s.db.QueryRowContext(ctx, `SELECT total_size, chunk_size, total_chunks FROM upload_sessions
		WHERE id=? AND user_id=? AND expires_at>?`, uploadID, userID, time.Now().UTC().Format(time.RFC3339)).
		Scan(&totalSize, &chunkSize, &totalChunks)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrUploadNotFound
	}
	if err != nil {
		return 0, err
	}
	if chunkIndex < 0 || chunkIndex >= totalChunks {
		return 0, ErrInvalidChunkIndex
	}
	return min(chunkSize, totalSize-int64(chunkIndex)*chunkSize), nil
}

func (s *Service) WriteChunk(ctx context.Context, userID, uploadID string, chunkIndex int, data []byte, expectedSHA256 string, includeStatus bool) (*SessionStatus, error) {
	mu := s.lockFor(uploadID)
	mu.Lock()
	defer mu.Unlock()
	rec, err := s.loadSession(ctx, userID, uploadID)
	if err != nil {
		return nil, err
	}
	if chunkIndex < 0 || chunkIndex >= rec.totalChunks {
		return nil, ErrInvalidChunkIndex
	}

	expectedLen := rec.chunkSize
	if chunkIndex == rec.totalChunks-1 {
		expectedLen = rec.totalSize - int64(chunkIndex)*rec.chunkSize
	}
	if int64(len(data)) != expectedLen {
		return nil, fmt.Errorf("%w: diterima %d byte, seharusnya %d byte", ErrInvalidChunkSize, len(data), expectedLen)
	}

	if cleanHash := strings.ToLower(strings.TrimSpace(expectedSHA256)); cleanHash != "" {
		sum := sha256.Sum256(data)
		actual := hex.EncodeToString(sum[:])
		if actual != cleanHash {
			return nil, ErrChunkHashMismatch
		}
	}

	s.staging.RLock()
	defer s.staging.RUnlock()

	now := time.Now().UTC()
	newExpires := now.Add(s.cfg.UploadSessionTTL).Format(time.RFC3339)
	staged := rec.stagedBytes.Int64
	if !rec.stagedBytes.Valid {
		uploaded := listUploadedChunks(rec.bitmap, rec.totalChunks)
		staged = stagedChunkBytes(len(uploaded), hasChunkBit(rec.bitmap, rec.totalChunks-1), rec.totalSize, rec.chunkSize, rec.totalChunks)
	}
	save := func() error {
		result, err := s.db.ExecContext(ctx, `
			UPDATE upload_sessions
			SET uploaded_bitmap = ?, staged_bytes = ?, expires_at = ?, updated_at = ?
			WHERE id = ? AND user_id = ?
		`, hex.EncodeToString(rec.bitmap), staged, newExpires, now.Format(time.RFC3339), uploadID, userID)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return errors.Join(ErrUploadNotFound, err)
		}
		return nil
	}
	if hasChunkBit(rec.bitmap, chunkIndex) {
		// A retry may replace the bytes. Clear the old acknowledgement before modifying them.
		rec.bitmap[chunkIndex/8] &^= 1 << (chunkIndex % 8)
		staged -= expectedLen
		if err := save(); err != nil {
			return nil, err
		}
	}

	f, err := os.OpenFile(rec.tempPath, os.O_WRONLY, 0o640)
	if err != nil {
		return nil, ErrUploadNotFound
	}
	offset := int64(chunkIndex) * rec.chunkSize
	_, writeErr := f.WriteAt(data, offset)
	if writeErr == nil {
		writeErr = f.Sync()
	}
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return nil, fmt.Errorf("persist chunk at offset %d: %w", offset, err)
	}

	setChunkBit(rec.bitmap, chunkIndex)
	staged += expectedLen
	if err := save(); err != nil {
		return nil, err
	}
	if !includeStatus {
		return nil, nil
	}
	uploaded := listUploadedChunks(rec.bitmap, rec.totalChunks)
	return &SessionStatus{
		UploadID:       rec.id,
		FileName:       rec.fileName,
		TargetParentID: rec.targetParentID,
		TotalSize:      rec.totalSize,
		ChunkSize:      rec.chunkSize,
		TotalChunks:    rec.totalChunks,
		UploadedChunks: uploaded,
		ProgressPct:    calcProgress(len(uploaded), rec.totalChunks),
		ExpiresAt:      newExpires,
	}, nil
}

func (s *Service) CompleteUpload(ctx context.Context, userID, uploadID, conflictPolicy string) (*nodes.Node, error) {
	return s.completeUpload(ctx, userID, uploadID, conflictPolicy, nil)
}

func (s *Service) completeUpload(ctx context.Context, userID, uploadID, conflictPolicy string, condition *syncCondition) (*nodes.Node, error) {
	mu := s.lockFor(uploadID)
	mu.Lock()
	defer mu.Unlock()

	rec, err := s.loadSession(ctx, userID, uploadID)
	if errors.Is(err, ErrUploadNotFound) {
		var nodeID, fingerprint string
		retryErr := s.db.QueryRowContext(ctx,
			"SELECT node_id, fingerprint FROM upload_receipts WHERE user_id=? AND request_key=?", userID, "chunk-"+uploadID).Scan(&nodeID, &fingerprint)
		if retryErr == nil {
			if condition != nil && condition.fingerprint() != fingerprint {
				return nil, errSyncConflict
			}
			return s.completedNode(ctx, userID, nodeID, condition)
		}
		if !errors.Is(retryErr, sql.ErrNoRows) {
			return nil, retryErr
		}
	}
	if err != nil {
		return nil, err
	}
	if rec.replacementGuard != "" && (condition == nil || condition.fingerprint() != rec.replacementGuard) {
		return nil, errSyncConflict
	}
	if !allChunksUploaded(rec.bitmap, rec.totalChunks) {
		return nil, ErrUploadIncomplete
	}
	info, err := os.Stat(rec.tempPath)
	if err != nil || info.Size() != rec.totalSize {
		return nil, ErrUploadIncomplete
	}
	var shaHex string
	var blocks []byte
	if rec.totalSize >= streamblock.Threshold {
		f, openErr := os.Open(rec.tempPath)
		if openErr != nil {
			return nil, openErr
		}
		shaHex, blocks, err = streamblock.Index(ctx, f)
		err = errors.Join(err, f.Close())
	} else {
		shaHex, err = storage.ComputeFileSHA256(rec.tempPath)
	}
	if err != nil {
		return nil, err
	}
	if condition != nil && condition.SHA256 != shaHex {
		return nil, errSyncDigest
	}
	mime, ext := storage.DetectMimeAndExt(rec.tempPath, rec.fileName)
	file := stagedFile{Size: rec.totalSize, tempPath: rec.tempPath, sha256: shaHex, mime: mime, ext: ext}
	if s.cfg.SmartDedupEnabled {
		file.prepared, err = storage.PrepareDedup(ctx, s.db, s.cfg.DataDir, shaHex, rec.totalSize)
		if err != nil {
			return nil, err
		}
		defer file.prepared.Close()
	}

	p, err := s.beginPublish(ctx, userID)
	if err != nil {
		return nil, err
	}
	defer p.close()
	parent, err := p.parent(rec.targetParentID)
	if err != nil {
		return nil, err
	}
	fingerprint := ""
	if condition != nil {
		if err := condition.check(p, parent, rec.fileName); err != nil {
			return nil, err
		}
		fingerprint = condition.fingerprint()
	}
	// Convert this session's existing reservation into actual usage in the same transaction.
	res, err := p.tx.ExecContext(ctx, "DELETE FROM upload_sessions WHERE id=? AND user_id=?", uploadID, userID)
	if err != nil {
		return nil, err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return nil, ErrUploadNotFound
	}
	var nodeID string
	if strings.EqualFold(conflictPolicy, "overwrite") {
		nodeID, err = p.replaceExisting(parent, rec.fileName, file)
		if err != nil {
			return nil, err
		}
	}
	if nodeID == "" {
		if err := nodes.ChargeQuota(ctx, p.tx, userID, rec.totalSize); err != nil {
			return nil, err
		}
		nodeID, err = p.publishNew(parent, rec.fileName, file)
		if err != nil {
			return nil, err
		}
	}
	if len(blocks) > 0 {
		if err := streamblock.Save(ctx, p.tx, nodeID, shaHex, blocks); err != nil {
			return nil, err
		}
	}
	if err := p.remember("chunk-"+uploadID, fingerprint, nodeID); err != nil {
		return nil, err
	}
	if err := p.commit(); err != nil {
		return nil, err
	}
	return s.completedNode(ctx, userID, nodeID, condition)
}

func (s *Service) CancelUpload(ctx context.Context, userID, uploadID string) (bool, error) {
	mu := s.lockFor(uploadID)
	mu.Lock()
	defer mu.Unlock()

	result, err := s.db.ExecContext(ctx, "DELETE FROM upload_sessions WHERE id = ? AND user_id = ?", uploadID, userID)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	if err != nil || n == 0 {
		return false, err
	}
	if err := database.RemoveUploadStaging(ctx, s.db, s.cfg.UploadsDir(), uploadID); err != nil {
		log.Printf("[UPLOAD-GC] Deferred cancellation cleanup: %v", err)
	}
	return true, nil
}

type sessionRow struct {
	replacementGuard string
	id               string
	userID           string
	targetParentID   *string
	fileName         string
	totalSize        int64
	chunkSize        int64
	totalChunks      int
	bitmap           []byte
	stagedBytes      sql.NullInt64
	tempPath         string
	expiresAt        string
}

func (s *Service) loadSession(ctx context.Context, userID, uploadID string) (*sessionRow, error) {
	var r sessionRow
	var bitmapHex string
	nowStr := time.Now().UTC().Format(time.RFC3339)

	err := s.db.QueryRowContext(ctx, `
		SELECT id, user_id, target_parent_id, file_name, total_size, chunk_size, total_chunks, uploaded_bitmap, expires_at, replacement_guard, staged_bytes
		FROM upload_sessions
		WHERE id = ? AND user_id = ? AND expires_at > ?
	`, uploadID, userID, nowStr).Scan(
		&r.id, &r.userID, &r.targetParentID, &r.fileName,
		&r.totalSize, &r.chunkSize, &r.totalChunks, &bitmapHex, &r.expiresAt, &r.replacementGuard, &r.stagedBytes,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUploadNotFound
	}
	if err != nil {
		return nil, err
	}
	r.tempPath, err = database.UploadStagingPath(s.cfg.UploadsDir(), r.id)
	if err != nil {
		return nil, err
	}
	bm, err := hex.DecodeString(bitmapHex)
	if err != nil || len(bm) < (r.totalChunks+7)/8 {
		bm = newBitmap(r.totalChunks)
		r.stagedBytes = sql.NullInt64{}
	}
	r.bitmap = bm
	return &r, nil
}

func (s *Service) findResumableSession(ctx context.Context, userID string, parentID *string, fileName string, totalSize int64) (*SessionStatus, error) {
	nowStr := time.Now().UTC().Format(time.RFC3339)
	var uploadID string
	var err error
	if parentID == nil {
		err = s.db.QueryRowContext(ctx, `
			SELECT id FROM upload_sessions
			WHERE user_id = ? AND target_parent_id IS NULL AND file_name = ? AND total_size = ? AND expires_at > ? AND replacement_guard = ''
			ORDER BY updated_at DESC LIMIT 1
		`, userID, fileName, totalSize, nowStr).Scan(&uploadID)
	} else {
		err = s.db.QueryRowContext(ctx, `
			SELECT id FROM upload_sessions
			WHERE user_id = ? AND target_parent_id = ? AND file_name = ? AND total_size = ? AND expires_at > ? AND replacement_guard = ''
			ORDER BY updated_at DESC LIMIT 1
		`, userID, *parentID, fileName, totalSize, nowStr).Scan(&uploadID)
	}
	if err != nil || uploadID == "" {
		return nil, sql.ErrNoRows
	}

	rec, err := s.loadSession(ctx, userID, uploadID)
	if err != nil {
		return nil, err
	}
	if _, statErr := os.Stat(rec.tempPath); statErr != nil {
		_, _ = s.db.ExecContext(ctx, "DELETE FROM upload_sessions WHERE id = ?", uploadID)
		return nil, statErr
	}

	uploaded := listUploadedChunks(rec.bitmap, rec.totalChunks)
	return &SessionStatus{
		UploadID:       rec.id,
		FileName:       rec.fileName,
		TargetParentID: rec.targetParentID,
		TotalSize:      rec.totalSize,
		ChunkSize:      rec.chunkSize,
		TotalChunks:    rec.totalChunks,
		UploadedChunks: uploaded,
		ProgressPct:    calcProgress(len(uploaded), rec.totalChunks),
		Resumed:        true,
		ExpiresAt:      rec.expiresAt,
	}, nil
}

func (s *Service) gcLoop() {
	ticker := time.NewTicker(30 * time.Minute)
	defer ticker.Stop()
	s.cleanExpiredUploads()
	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			s.cleanExpiredUploads()
		}
	}
}

func (s *Service) cleanExpiredUploads() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	nowStr := time.Now().UTC().Format(time.RFC3339)
	_, _ = s.db.ExecContext(ctx, "DELETE FROM upload_receipts WHERE expires_at <= ?", nowStr)
	if _, err := database.PurgeUploadStaging(ctx, s.db, s.cfg.UploadsDir(), nowStr); err != nil {
		log.Printf("[UPLOAD-GC] %v", err)
	}
	if err := s.backfillStagedBytes(ctx); err != nil {
		log.Printf("[UPLOAD-GC] Count bytes for existing sessions: %v", err)
	}
}

func (s *Service) backfillStagedBytes(ctx context.Context) error {
	var after string
	for {
		rows, err := s.db.QueryContext(ctx, `SELECT id,total_size,chunk_size,total_chunks,uploaded_bitmap
			FROM upload_sessions WHERE staged_bytes IS NULL AND id>? ORDER BY id LIMIT 32`, after)
		if err != nil {
			return err
		}
		type sessionBytes struct {
			id   string
			size int64
		}
		var missing []sessionBytes
		for rows.Next() {
			var entry sessionBytes
			var total, chunk int64
			var count int
			var encoded string
			if err := rows.Scan(&entry.id, &total, &chunk, &count, &encoded); err != nil {
				rows.Close()
				return err
			}
			if bitmap, err := hex.DecodeString(encoded); err == nil {
				uploaded := listUploadedChunks(bitmap, count)
				entry.size = stagedChunkBytes(len(uploaded), hasChunkBit(bitmap, count-1), total, chunk, count)
			}
			missing = append(missing, entry)
		}
		err = rows.Err()
		rows.Close()
		if err != nil || len(missing) == 0 {
			return err
		}
		for _, entry := range missing {
			s.staging.RLock()
			_, err := s.db.ExecContext(ctx, "UPDATE upload_sessions SET staged_bytes=? WHERE id=? AND staged_bytes IS NULL", entry.size, entry.id)
			s.staging.RUnlock()
			if err != nil {
				return err
			}
			after = entry.id
		}
	}
}

func stagedChunkBytes(uploaded int, includesTail bool, total, chunk int64, count int) int64 {
	staged := int64(uploaded) * chunk
	if includesTail {
		staged = int64(uploaded-1)*chunk + total - int64(count-1)*chunk
	}
	return staged
}

func newBitmap(totalChunks int) []byte {
	if totalChunks <= 0 {
		return []byte{}
	}
	return make([]byte, (totalChunks+7)/8)
}

func setChunkBit(bm []byte, idx int) {
	byteIdx := idx / 8
	bitIdx := uint(idx % 8)
	if byteIdx >= 0 && byteIdx < len(bm) {
		bm[byteIdx] |= 1 << bitIdx
	}
}

func hasChunkBit(bm []byte, idx int) bool {
	byteIdx := idx / 8
	bitIdx := uint(idx % 8)
	if byteIdx < 0 || byteIdx >= len(bm) {
		return false
	}
	return (bm[byteIdx] & (1 << bitIdx)) != 0
}

func listUploadedChunks(bm []byte, totalChunks int) []int {
	out := make([]int, 0)
	for i := 0; i < totalChunks; i++ {
		if hasChunkBit(bm, i) {
			out = append(out, i)
		}
	}
	return out
}

func allChunksUploaded(bm []byte, totalChunks int) bool {
	for i := 0; i < totalChunks; i++ {
		if !hasChunkBit(bm, i) {
			return false
		}
	}
	return true
}

func calcProgress(done, total int) float64 {
	if total <= 0 {
		return 100.0
	}
	return float64(done) * 100.0 / float64(total)
}
