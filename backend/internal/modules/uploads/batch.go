package uploads

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"regexp"

	"dikaricloud/backend/internal/middleware"
	"dikaricloud/backend/internal/modules/audit"
	"dikaricloud/backend/internal/modules/nodes"
	"dikaricloud/backend/internal/pkg/response"
	"dikaricloud/backend/internal/storage"
)

const (
	maxBatchFiles     = 64
	maxBatchFileBytes = 2 << 20
	maxBatchBytes     = 8 << 20
	maxManifestBytes  = 384 << 10
)

var (
	validRequestID     = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	errInvalidBatch    = errors.New("manifest atau urutan berkas unggahan tidak valid")
	errBatchLimit      = errors.New("batas jumlah atau ukuran berkas per kelompok terlampaui")
	errReceiptMismatch = errors.New("ID unggahan telah digunakan untuk berkas lain")
)

type stagedFile struct {
	ID           string `json:"id"`
	RelativePath string `json:"relativePath"`
	Size         int64  `json:"size"`
	Directory    bool   `json:"directory"`
	prepared     *storage.PreparedDedup
	tempPath     string
	sha256       string
	mime, ext    string
}

type batchManifest struct {
	ParentID *string      `json:"parentId"`
	Files    []stagedFile `json:"files"`
}

type batchResult struct {
	ID     string `json:"id"`
	NodeID string `json:"nodeId,omitempty"`
	Error  string `json:"error,omitempty"`
}

func (h *Handler) Batch(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBatchBytes+maxManifestBytes+(256<<10))
	defer r.Body.Close()
	reader, err := r.MultipartReader()
	if err != nil {
		h.writeErr(w, errInvalidBatch)
		return
	}
	var manifest batchManifest
	var release func()
	defer func() {
		for _, file := range manifest.Files {
			if file.tempPath != "" {
				_ = os.Remove(file.tempPath)
			}
		}
		if release != nil {
			release()
		}
	}()
	if err := manifest.read(reader, h.cfg.UploadsDir(), func(total int64) error {
		available, done, err := h.svc.ReserveStaging(r.Context(), "", total)
		release = done
		if err == nil && available < total {
			return nodes.ErrQuotaExceeded
		}
		return err
	}); err != nil {
		h.writeErr(w, err)
		return
	}
	u := middleware.CurrentUser(r)
	results, err := h.svc.storeBatch(r.Context(), u.ID, manifest)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	var accepted []string
	for _, result := range results {
		if result.NodeID != "" {
			accepted = append(accepted, result.NodeID)
		}
	}
	if len(accepted) > 0 {
		h.audit.Log(r.Context(), audit.Entry{ActorUserID: &u.ID, Action: "FOLDER_UPLOAD", TargetType: "NODE",
			IPAddress: middleware.ClientIP(r), UserAgent: r.UserAgent(), Metadata: map[string]any{"nodeIds": accepted}})
	}
	response.JSON(w, http.StatusOK, map[string]any{"results": results})
}

func (m *batchManifest) read(reader *multipart.Reader, tempDir string, admit func(int64) error) error {
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "manifest" {
		return errInvalidBatch
	}
	raw, err := io.ReadAll(io.LimitReader(part, maxManifestBytes+1))
	if err != nil || len(raw) > maxManifestBytes || json.Unmarshal(raw, m) != nil {
		return errInvalidBatch
	}
	if len(m.Files) == 0 || len(m.Files) > maxBatchFiles {
		return errBatchLimit
	}
	var total int64
	seen := make(map[string]bool, len(m.Files))
	for _, file := range m.Files {
		if !validRequestID.MatchString(file.ID) || seen[file.ID] || file.Directory && file.Size != 0 {
			return errInvalidBatch
		}
		seen[file.ID] = true
		if file.Size < 0 || file.Size > maxBatchFileBytes || len(file.RelativePath) > 4096 {
			return errBatchLimit
		}
		total += file.Size
	}
	if total > maxBatchBytes {
		return errBatchLimit
	}
	if err := admit(total); err != nil {
		return err
	}
	for i := range m.Files {
		part, err = reader.NextPart()
		if err != nil || part.FormName() != "file" {
			return errInvalidBatch
		}
		if err := m.Files[i].stage(part, tempDir); err != nil {
			return err
		}
	}
	if _, err := reader.NextPart(); err != io.EOF {
		return errInvalidBatch
	}
	return nil
}

func (file *stagedFile) stage(part io.Reader, tempDir string) error {
	if file.Directory {
		n, err := io.Copy(io.Discard, io.LimitReader(part, 1))
		if err != nil || n != 0 {
			return errInvalidBatch
		}
		return nil
	}
	tmp, err := os.CreateTemp(tempDir, "batch-*.part")
	if err != nil {
		return err
	}
	file.tempPath = tmp.Name()
	hash := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(tmp, hash), io.LimitReader(part, file.Size+1))
	closeErr := tmp.Close()
	if copyErr != nil || n != file.Size {
		return errInvalidBatch
	}
	if closeErr != nil {
		return closeErr
	}
	file.sha256 = hex.EncodeToString(hash.Sum(nil))
	return nil
}
