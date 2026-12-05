package uploads

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"golang.org/x/sync/semaphore"

	"dikaricloud/backend/internal/config"
	"dikaricloud/backend/internal/middleware"
	"dikaricloud/backend/internal/modules/audit"
	"dikaricloud/backend/internal/modules/nodes"
	"dikaricloud/backend/internal/pkg/response"
	"dikaricloud/backend/internal/storage"
)

type Handler struct {
	svc         *Service
	cfg         *config.Config
	audit       *audit.Service
	chunkLimit  int64
	chunkBudget *semaphore.Weighted
}

func NewHandler(svc *Service, cfg *config.Config, auditSvc *audit.Service) *Handler {
	chunkLimit := max(int64(128<<20), cfg.MaxChunkSizeBytes)
	return &Handler{svc: svc, cfg: cfg, audit: auditSvc, chunkLimit: chunkLimit, chunkBudget: semaphore.NewWeighted(chunkLimit)}
}

func (h *Handler) Init(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	var req InitInput
	if err := response.DecodeJSON(w, r, &req, 64*1024); err != nil {
		response.BadRequest(w, "INVALID_JSON", err.Error())
		return
	}
	req.UserID = u.ID

	status, err := h.svc.InitUpload(r.Context(), req)
	if err != nil {
		h.writeErr(w, err)
		return
	}

	code := http.StatusCreated
	if status.Resumed {
		code = http.StatusOK
	}
	response.JSON(w, code, status)
}

func (h *Handler) GetStatus(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	uploadID := chi.URLParam(r, "uploadId")

	status, err := h.svc.GetStatus(r.Context(), u.ID, uploadID)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	response.JSON(w, http.StatusOK, status)
}

func (h *Handler) UploadChunk(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	uploadID := chi.URLParam(r, "uploadId")
	idxStr := chi.URLParam(r, "index")
	idx, err := strconv.Atoi(idxStr)
	if err != nil || idx < 0 {
		response.BadRequest(w, "INVALID_CHUNK_INDEX", "Indeks chunk harus berupa angka >= 0.")
		return
	}

	expectedLen, err := h.svc.ExpectedChunkLength(r.Context(), u.ID, uploadID, idx)
	if err != nil {
		h.writeErr(w, err)
		return
	}

	if expectedLen <= 0 || expectedLen > h.chunkLimit || (r.ContentLength >= 0 && r.ContentLength != expectedLen) {
		h.writeErr(w, ErrInvalidChunkSize)
		return
	}
	wait, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	err = h.chunkBudget.Acquire(wait, expectedLen)
	cancel()
	if err != nil {
		w.Header().Set("Retry-After", "1")
		response.Error(w, http.StatusServiceUnavailable, "UPLOAD_BUSY", "Server sedang menerima beberapa unggahan. Coba lagi sebentar.", nil)
		return
	}
	defer h.chunkBudget.Release(expectedLen)

	data, err := readChunkBody(w, r, expectedLen)
	if err != nil {
		response.BadRequest(w, "CHUNK_READ_ERROR", "Gagal membaca stream data chunk.")
		return
	}

	checksum := r.Header.Get("X-Chunk-SHA256")
	status, err := h.svc.WriteChunk(r.Context(), u.ID, uploadID, idx, data, checksum, r.URL.Query().Get("ack") != "compact")
	if err != nil {
		h.writeErr(w, err)
		return
	}

	response.JSON(w, http.StatusOK, status)
}

func readChunkBody(w http.ResponseWriter, r *http.Request, expectedLen int64) ([]byte, error) {
	body := http.MaxBytesReader(w, r.Body, expectedLen)
	defer body.Close()
	data := make([]byte, expectedLen)
	if _, err := io.ReadFull(body, data); err != nil {
		return nil, err
	}
	var extra [1]byte
	if n, err := io.ReadFull(body, extra[:]); n != 0 || err != io.EOF {
		return nil, ErrInvalidChunkSize
	}
	return data, nil
}

type completeRequest struct {
	ConflictPolicy string `json:"conflictPolicy"` // "rename" (default) | "overwrite"
}

func (h *Handler) Complete(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	uploadID := chi.URLParam(r, "uploadId")

	var req completeRequest
	if r.ContentLength > 0 {
		_ = response.DecodeJSON(w, r, &req, 8*1024)
	}

	node, err := h.svc.CompleteUpload(r.Context(), u.ID, uploadID, req.ConflictPolicy)
	h.writeCompleted(w, r, node, err)
}

func (h *Handler) writeCompleted(w http.ResponseWriter, r *http.Request, node *nodes.Node, err error) {
	u := middleware.CurrentUser(r)
	if err != nil {
		h.writeErr(w, err)
		return
	}

	h.audit.Log(r.Context(), audit.Entry{
		ActorUserID: &u.ID,
		Action:      "FILE_UPLOAD",
		TargetType:  "NODE",
		TargetID:    node.ID,
		IPAddress:   middleware.ClientIP(r),
		UserAgent:   r.UserAgent(),
		Metadata: map[string]any{
			"name":      node.Name,
			"sizeBytes": node.SizeBytes,
			"mimeType":  node.MimeType,
		},
	})

	response.JSON(w, http.StatusCreated, node)
}

func (h *Handler) Cancel(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	uploadID := chi.URLParam(r, "uploadId")

	cancelled, err := h.svc.CancelUpload(r.Context(), u.ID, uploadID)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	if !cancelled {
		response.NotFound(w, "Sesi upload tidak ditemukan.")
		return
	}
	response.JSON(w, http.StatusOK, map[string]bool{"cancelled": true})
}

func (h *Handler) writeErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errSyncConflict):
		response.Conflict(w, "SYNC_CONFLICT", err.Error())
	case errors.Is(err, errSyncDigest):
		response.ValidationError(w, err.Error(), nil)
	case errors.Is(err, errInvalidBatch):
		response.BadRequest(w, "INVALID_BATCH", err.Error())
	case errors.Is(err, errBatchLimit):
		response.Error(w, http.StatusRequestEntityTooLarge, "BATCH_TOO_LARGE", err.Error(), nil)
	case errors.Is(err, nodes.ErrNotAFolder):
		response.ValidationError(w, err.Error(), nil)
	case errors.Is(err, nodes.ErrNameConflict):
		response.Conflict(w, "NAME_CONFLICT", err.Error())
	case errors.Is(err, ErrUploadNotFound), errors.Is(err, nodes.ErrNodeNotFound):
		response.NotFound(w, err.Error())
	case errors.Is(err, nodes.ErrQuotaExceeded):
		response.QuotaExceeded(w, err.Error())
	case errors.Is(err, ErrInvalidChunkIndex), errors.Is(err, ErrInvalidChunkSize), errors.Is(err, ErrInvalidTotalSize):
		response.BadRequest(w, "INVALID_UPLOAD_PARAM", err.Error())
	case errors.Is(err, ErrChunkHashMismatch), errors.Is(err, ErrUploadIncomplete), errors.Is(err, storage.ErrInvalidName):
		response.ValidationError(w, err.Error(), nil)
	case errors.Is(err, storage.ErrPathTraversal):
		response.Forbidden(w, "PATH_TRAVERSAL_BLOCKED", err.Error())
	default:
		response.InternalError(w)
	}
}
