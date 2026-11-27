package uploads

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"dikaricloud/backend/internal/config"
	"dikaricloud/backend/internal/media"
	"dikaricloud/backend/internal/modules/nodes"
	"dikaricloud/backend/internal/pkg/id"
	"dikaricloud/backend/internal/storage"
)

var (
	ErrUploadNotFound      = errors.New("sesi upload tidak ditemukan atau sudah kedaluwarsa")
	ErrInvalidChunkIndex   = errors.New("indeks chunk di luar batas")
	ErrInvalidChunkSize    = errors.New("ukuran data chunk tidak sesuai dengan ekspektasi")
	ErrChunkHashMismatch   = errors.New("checksum SHA-256 chunk tidak cocok (data korup saat transmisi)")
	ErrUploadIncomplete    = errors.New("belum seluruh chunk selesai diunggah")
	ErrInvalidTotalSize    = errors.New("ukuran total file tidak valid")
)

type InitInput struct {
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
	db       *sql.DB
	cfg      *config.Config
	nodesSvc *nodes.Service
	thumbs   *media.ThumbnailService
	locks    sync.Map // map[uploadID]*sync.Mutex
	stopOnce sync.Once
	stopCh   chan struct{}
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
	val, _ := s.locks.LoadOrStore(uploadID, &sync.Mutex{})
	return val.(*sync.Mutex)
}

func (s *Service) InitUpload(ctx context.Context, in InitInput) (*SessionStatus, error) {
	if in.TotalSize < 0 {
		return nil, ErrInvalidTotalSize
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
			if _, err := s.nodesSvc.GetActiveNode(ctx, in.UserID, *targetParentID); err != nil {
				return nil, err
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
	if allowResume && in.TotalSize > 0 {
		if existing, err := s.findResumableSession(ctx, in.UserID, targetParentID, cleanFileName, in.TotalSize); err == nil && existing != nil {
			return existing, nil
		}
	}

	if err := s.nodesSvc.CheckQuotaAvailable(ctx, in.UserID, in.TotalSize); err != nil {
		return nil, err
	}

	chunkSize := s.cfg.ChunkSizeBytes
	if in.ChunkSize >= 256*1024 && in.ChunkSize <= s.cfg.MaxChunkSizeBytes {
		chunkSize = in.ChunkSize
	}

	totalChunks := 0
	if in.TotalSize > 0 {
		totalChunks = int((in.TotalSize + chunkSize - 1) / chunkSize)
	}

	uploadID := id.NewUUID()
	tempPath := filepath.Join(s.cfg.UploadsDir(), uploadID+".part")

	f, err := os.OpenFile(tempPath, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o640)
	if err != nil {
		return nil, fmt.Errorf("create staging file: %w", err)
	}
	_ = f.Close()

	bitmap := newBitmap(totalChunks)
	bitmapHex := hex.EncodeToString(bitmap)

	now := time.Now().UTC()
	expiresAt := now.Add(s.cfg.UploadSessionTTL)
	mimeType := strings.TrimSpace(in.MimeType)
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO upload_sessions (
			id, user_id, target_parent_id, file_name, relative_path, mime_type,
			total_size, chunk_size, total_chunks, uploaded_bitmap, temp_path, expires_at, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		uploadID, in.UserID, targetParentID, cleanFileName, cleanRelPath, mimeType,
		in.TotalSize, chunkSize, totalChunks, bitmapHex, tempPath,
		expiresAt.Format(time.RFC3339), now.Format(time.RFC3339), now.Format(time.RFC3339),
	)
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
	rec, err := s.loadSession(ctx, userID, uploadID)
	if err != nil {
		return 0, err
	}
	if chunkIndex < 0 || chunkIndex >= rec.totalChunks {
		return 0, ErrInvalidChunkIndex
	}
	if chunkIndex == rec.totalChunks-1 {
		return rec.totalSize - int64(chunkIndex)*rec.chunkSize, nil
	}
	return rec.chunkSize, nil
}

func (s *Service) WriteChunk(ctx context.Context, userID, uploadID string, chunkIndex int, data []byte, expectedSHA256 string) (*SessionStatus, error) {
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

	// Direct offset WriteAt onto staging .part file (zero post-upload concatenation required!)
	f, err := os.OpenFile(rec.tempPath, os.O_WRONLY, 0o640)
	if err != nil {
		return nil, ErrUploadNotFound
	}
	offset := int64(chunkIndex) * rec.chunkSize
	_, wErr := f.WriteAt(data, offset)
	_ = f.Close()
	if wErr != nil {
		return nil, fmt.Errorf("write chunk at offset %d: %w", offset, wErr)
	}

	// Serialize bitmap update per uploadId so concurrent chunk PUTs never clobber bits
	mu := s.lockFor(uploadID)
	mu.Lock()
	defer mu.Unlock()

	fresh, err := s.loadSession(ctx, userID, uploadID)
	if err != nil {
		return nil, err
	}
	setChunkBit(fresh.bitmap, chunkIndex)
	bitmapHex := hex.EncodeToString(fresh.bitmap)
	now := time.Now().UTC()
	newExpires := now.Add(s.cfg.UploadSessionTTL).Format(time.RFC3339)

	_, err = s.db.ExecContext(ctx, `
		UPDATE upload_sessions
		SET uploaded_bitmap = ?, expires_at = ?, updated_at = ?
		WHERE id = ? AND user_id = ?
	`, bitmapHex, newExpires, now.Format(time.RFC3339), uploadID, userID)
	if err != nil {
		return nil, err
	}

	uploaded := listUploadedChunks(fresh.bitmap, fresh.totalChunks)
	return &SessionStatus{
		UploadID:       fresh.id,
		FileName:       fresh.fileName,
		TargetParentID: fresh.targetParentID,
		TotalSize:      fresh.totalSize,
		ChunkSize:      fresh.chunkSize,
		TotalChunks:    fresh.totalChunks,
		UploadedChunks: uploaded,
		ProgressPct:    calcProgress(len(uploaded), fresh.totalChunks),
		ExpiresAt:      newExpires,
	}, nil
}

func (s *Service) CompleteUpload(ctx context.Context, userID, uploadID, conflictPolicy string) (*nodes.Node, error) {
	mu := s.lockFor(uploadID)
	mu.Lock()
	defer func() {
		mu.Unlock()
		s.locks.Delete(uploadID)
	}()

	rec, err := s.loadSession(ctx, userID, uploadID)
	if err != nil {
		return nil, err
	}

	if !allChunksUploaded(rec.bitmap, rec.totalChunks) {
		return nil, ErrUploadIncomplete
	}

	f, err := os.OpenFile(rec.tempPath, os.O_RDWR, 0o640)
	if err != nil {
		return nil, ErrUploadNotFound
	}
	if err := f.Truncate(rec.totalSize); err != nil {
		_ = f.Close()
		return nil, err
	}
	_ = f.Sync()
	_ = f.Close()

	var parentRel string
	if rec.targetParentID != nil && *rec.targetParentID != "" {
		pNode, err := s.nodesSvc.GetActiveNode(ctx, userID, *rec.targetParentID)
		if err != nil {
			return nil, err
		}
		if pNode.Type != "FOLDER" {
			return nil, nodes.ErrNotAFolder
		}
		parentRel = pNode.RelPath
	}

	realMime, ext := storage.DetectMimeAndExt(rec.tempPath, rec.fileName)
	now := time.Now().UTC().Format(time.RFC3339)

	// Optional overwrite mode if requested and an active FILE with the exact name exists
	if strings.EqualFold(conflictPolicy, "overwrite") {
		if existingNode, err := s.findExistingSiblingFile(ctx, userID, rec.targetParentID, rec.fileName); err == nil && existingNode != nil {
			return s.overwriteExistingFile(ctx, userID, rec, existingNode, realMime, ext, now)
		}
	}

	finalName, err := s.nodesSvc.FindUniqueSiblingName(ctx, userID, rec.targetParentID, rec.fileName, "")
	if err != nil {
		return nil, err
	}
	finalRelPath := finalName
	if parentRel != "" {
		finalRelPath = parentRel + "/" + finalName
	}

	dstDisk, err := storage.ResolveUserFile(s.cfg.DataDir, userID, finalRelPath)
	if err != nil {
		return nil, err
	}

	shaHex, _ := storage.ComputeFileSHA256(rec.tempPath)

	if err := storage.AtomicMove(rec.tempPath, dstDisk); err != nil {
		return nil, fmt.Errorf("finalize file move: %w", err)
	}

	nodeID := id.NewUUID()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		_ = os.Remove(dstDisk)
		return nil, err
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO nodes (id, user_id, parent_id, name, type, rel_path, size_bytes, mime_type, extension, sha256, thumb_status, is_trashed, created_at, updated_at)
		VALUES (?, ?, ?, ?, 'FILE', ?, ?, ?, ?, ?, 'NONE', 0, ?, ?)
	`, nodeID, userID, rec.targetParentID, finalName, finalRelPath, rec.totalSize, realMime, ext, shaHex, now, now)
	if err != nil {
		_ = tx.Rollback()
		_ = os.Remove(dstDisk)
		return nil, err
	}

	if _, err := tx.ExecContext(ctx, "UPDATE users SET used_bytes = used_bytes + ?, updated_at = ? WHERE id = ?", rec.totalSize, now, userID); err != nil {
		_ = tx.Rollback()
		_ = os.Remove(dstDisk)
		return nil, err
	}

	if _, err := tx.ExecContext(ctx, "DELETE FROM upload_sessions WHERE id = ?", rec.id); err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	if s.thumbs != nil {
		s.thumbs.Enqueue(media.Job{
			NodeID:   nodeID,
			UserID:   userID,
			RelPath:  finalRelPath,
			MimeType: realMime,
			Ext:      ext,
		})
	}

	return s.nodesSvc.GetActiveNode(ctx, userID, nodeID)
}

func (s *Service) CancelUpload(ctx context.Context, userID, uploadID string) (bool, error) {
	mu := s.lockFor(uploadID)
	mu.Lock()
	defer func() {
		mu.Unlock()
		s.locks.Delete(uploadID)
	}()

	var tempPath string
	err := s.db.QueryRowContext(ctx, "SELECT temp_path FROM upload_sessions WHERE id = ? AND user_id = ?", uploadID, userID).Scan(&tempPath)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	if _, err := s.db.ExecContext(ctx, "DELETE FROM upload_sessions WHERE id = ? AND user_id = ?", uploadID, userID); err != nil {
		return false, err
	}
	if tempPath != "" {
		_ = os.Remove(tempPath)
	}
	return true, nil
}

type sessionRow struct {
	id             string
	userID         string
	targetParentID *string
	fileName       string
	totalSize      int64
	chunkSize      int64
	totalChunks    int
	bitmap         []byte
	tempPath       string
	expiresAt      string
}

func (s *Service) loadSession(ctx context.Context, userID, uploadID string) (*sessionRow, error) {
	var r sessionRow
	var bitmapHex string
	nowStr := time.Now().UTC().Format(time.RFC3339)

	err := s.db.QueryRowContext(ctx, `
		SELECT id, user_id, target_parent_id, file_name, total_size, chunk_size, total_chunks, uploaded_bitmap, temp_path, expires_at
		FROM upload_sessions
		WHERE id = ? AND user_id = ? AND expires_at > ?
	`, uploadID, userID, nowStr).Scan(
		&r.id, &r.userID, &r.targetParentID, &r.fileName,
		&r.totalSize, &r.chunkSize, &r.totalChunks, &bitmapHex, &r.tempPath, &r.expiresAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUploadNotFound
	}
	if err != nil {
		return nil, err
	}
	bm, err := hex.DecodeString(bitmapHex)
	if err != nil || len(bm) < (r.totalChunks+7)/8 {
		bm = newBitmap(r.totalChunks)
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
			WHERE user_id = ? AND target_parent_id IS NULL AND file_name = ? AND total_size = ? AND expires_at > ?
			ORDER BY updated_at DESC LIMIT 1
		`, userID, fileName, totalSize, nowStr).Scan(&uploadID)
	} else {
		err = s.db.QueryRowContext(ctx, `
			SELECT id FROM upload_sessions
			WHERE user_id = ? AND target_parent_id = ? AND file_name = ? AND total_size = ? AND expires_at > ?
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

func (s *Service) findExistingSiblingFile(ctx context.Context, userID string, parentID *string, name string) (*nodes.Node, error) {
	var existingID string
	var err error
	if parentID == nil || *parentID == "" {
		err = s.db.QueryRowContext(ctx, `
			SELECT id FROM nodes WHERE user_id = ? AND parent_id IS NULL AND is_trashed = 0 AND type = 'FILE' AND name = ? COLLATE NOCASE
		`, userID, name).Scan(&existingID)
	} else {
		err = s.db.QueryRowContext(ctx, `
			SELECT id FROM nodes WHERE user_id = ? AND parent_id = ? AND is_trashed = 0 AND type = 'FILE' AND name = ? COLLATE NOCASE
		`, userID, *parentID, name).Scan(&existingID)
	}
	if err != nil {
		return nil, err
	}
	return s.nodesSvc.GetActiveNode(ctx, userID, existingID)
}

func (s *Service) overwriteExistingFile(ctx context.Context, userID string, rec *sessionRow, existing *nodes.Node, realMime, ext, now string) (*nodes.Node, error) {
	dstDisk, err := storage.ResolveUserFile(s.cfg.DataDir, userID, existing.RelPath)
	if err != nil {
		return nil, err
	}
	shaHex, _ := storage.ComputeFileSHA256(rec.tempPath)
	if err := storage.AtomicMove(rec.tempPath, dstDisk); err != nil {
		return nil, err
	}

	delta := rec.totalSize - existing.SizeBytes
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE nodes SET size_bytes = ?, mime_type = ?, extension = ?, sha256 = ?, thumb_status = 'NONE', updated_at = ?
		WHERE id = ? AND user_id = ?
	`, rec.totalSize, realMime, ext, shaHex, now, existing.ID, userID)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE users SET used_bytes = MAX(0, used_bytes + ?), updated_at = ? WHERE id = ?
	`, delta, now, userID)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	_, _ = tx.ExecContext(ctx, "DELETE FROM upload_sessions WHERE id = ?", rec.id)
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	if s.thumbs != nil {
		s.thumbs.DeleteThumb(existing.ID)
		s.thumbs.Enqueue(media.Job{
			NodeID:   existing.ID,
			UserID:   userID,
			RelPath:  existing.RelPath,
			MimeType: realMime,
			Ext:      ext,
		})
	}

	return s.nodesSvc.GetActiveNode(ctx, userID, existing.ID)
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
	rows, err := s.db.QueryContext(ctx, "SELECT id, temp_path FROM upload_sessions WHERE expires_at <= ?", nowStr)
	if err != nil {
		return
	}
	type expiredItem struct{ id, path string }
	var expired []expiredItem
	for rows.Next() {
		var it expiredItem
		if rows.Scan(&it.id, &it.path) == nil {
			expired = append(expired, it)
		}
	}
	rows.Close()

	for _, it := range expired {
		_, _ = s.db.ExecContext(ctx, "DELETE FROM upload_sessions WHERE id = ?", it.id)
		if it.path != "" {
			_ = os.Remove(it.path)
		}
		s.locks.Delete(it.id)
		log.Printf("[UPLOAD-GC] Cleaned abandoned upload session id=%s", it.id)
	}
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
