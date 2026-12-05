package nodes

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"dikaricloud/backend/internal/config"
	"dikaricloud/backend/internal/media"
	"dikaricloud/backend/internal/middleware"
	"dikaricloud/backend/internal/modules/audit"
	"dikaricloud/backend/internal/pkg/response"
	"dikaricloud/backend/internal/storage"
)

const maxPreviewTextBytes = 2 * 1024 * 1024 // 2 MiB safe preview cap

type TrashMover interface {
	TrashNodes(r *http.Request, userID string, nodeIDs []string) (int, error)
	TrashDuplicates(r *http.Request, userID string, copies []DuplicateCopy) (int, error)
}

type Handler struct {
	blockIndexSlot chan struct{}
	svc            *Service
	cfg            *config.Config
	thumbs         *media.ThumbnailService
	audit          *audit.Service
	trashMover     TrashMover
}

func NewHandler(svc *Service, cfg *config.Config, thumbs *media.ThumbnailService, auditSvc *audit.Service, trashMover TrashMover) *Handler {
	return &Handler{
		blockIndexSlot: make(chan struct{}, 1),
		svc:            svc,
		cfg:            cfg,
		thumbs:         thumbs,
		audit:          auditSvc,
		trashMover:     trashMover,
	}
}

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	pageSize, _ := strconv.Atoi(q.Get("pageSize"))

	category := q.Get("type")
	if category == "" {
		category = q.Get("category")
	}

	res, meta, err := h.svc.ListNodes(r.Context(), ListParams{
		ChildrenOnly: q.Get("scope") == "children",
		UserID:       u.ID,
		ParentID:     q.Get("parentId"),
		Query:        q.Get("q"),
		Category:     category,
		SortBy:       q.Get("sortBy"),
		SortOrder:    q.Get("sortOrder"),
		Page:         page,
		PageSize:     pageSize,
	})
	if err != nil {
		h.writeServiceErr(w, err)
		return
	}
	response.JSONWithMeta(w, http.StatusOK, res, meta)
}

func (h *Handler) Recent(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, err := h.svc.ListRecent(r.Context(), u.ID, limit)
	if err != nil {
		response.InternalError(w)
		return
	}
	response.JSON(w, http.StatusOK, items)
}

func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	nodeID := chi.URLParam(r, "id")
	node, err := h.svc.GetActiveNode(r.Context(), u.ID, nodeID)
	if err != nil {
		h.writeServiceErr(w, err)
		return
	}
	response.JSON(w, http.StatusOK, node)
}

type createFolderRequest struct {
	ParentID *string `json:"parentId"`
	Name     string  `json:"name"`
}

func (h *Handler) CreateFolder(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	var req createFolderRequest
	if err := response.DecodeJSON(w, r, &req, 16*1024); err != nil {
		response.BadRequest(w, "INVALID_JSON", err.Error())
		return
	}
	node, err := h.svc.CreateFolder(r.Context(), u.ID, req.ParentID, req.Name)
	if err != nil {
		h.writeServiceErr(w, err)
		return
	}
	h.audit.Log(r.Context(), audit.Entry{
		ActorUserID: &u.ID,
		Action:      "FOLDER_CREATE",
		TargetType:  "NODE",
		TargetID:    node.ID,
		IPAddress:   middleware.ClientIP(r),
		UserAgent:   r.UserAgent(),
		Metadata:    map[string]any{"name": node.Name, "relPath": node.RelPath},
	})
	response.JSON(w, http.StatusCreated, node)
}

type renameRequest struct {
	Name string `json:"name"`
}

func (h *Handler) Rename(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	nodeID := chi.URLParam(r, "id")
	var req renameRequest
	if err := response.DecodeJSON(w, r, &req, 16*1024); err != nil {
		response.BadRequest(w, "INVALID_JSON", err.Error())
		return
	}
	updated, err := h.svc.RenameNode(r.Context(), u.ID, nodeID, req.Name)
	if err != nil {
		h.writeServiceErr(w, err)
		return
	}
	h.audit.Log(r.Context(), audit.Entry{
		ActorUserID: &u.ID,
		Action:      "NODE_RENAME",
		TargetType:  "NODE",
		TargetID:    updated.ID,
		IPAddress:   middleware.ClientIP(r),
		UserAgent:   r.UserAgent(),
		Metadata:    map[string]any{"newName": updated.Name},
	})
	response.JSON(w, http.StatusOK, updated)
}

type batchMoveCopyRequest struct {
	TransferOptions
	NodeIDs        []string `json:"nodeIds"`
	TargetParentID *string  `json:"targetParentId"`
}

func (h *Handler) Move(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	var req batchMoveCopyRequest
	if err := response.DecodeJSON(w, r, &req, 128*1024); err != nil {
		response.BadRequest(w, "INVALID_JSON", err.Error())
		return
	}
	moved, err := h.svc.MoveNodes(r.Context(), u.ID, req.NodeIDs, req.TargetParentID, req.TransferOptions)
	if err != nil {
		h.writeTransferErr(w, err)
		return
	}
	h.audit.Log(r.Context(), audit.Entry{
		ActorUserID: &u.ID,
		Action:      "NODE_MOVE",
		TargetType:  "NODE",
		TargetID:    strings.Join(req.NodeIDs, ","),
		IPAddress:   middleware.ClientIP(r),
		UserAgent:   r.UserAgent(),
		Metadata:    map[string]any{"count": len(moved), "targetParentId": req.TargetParentID},
	})
	response.JSON(w, http.StatusOK, moved)
}

func (h *Handler) Copy(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	var req batchMoveCopyRequest
	if err := response.DecodeJSON(w, r, &req, 128*1024); err != nil {
		response.BadRequest(w, "INVALID_JSON", err.Error())
		return
	}
	copied, err := h.svc.CopyNodes(r.Context(), u.ID, req.NodeIDs, req.TargetParentID, req.TransferOptions)
	if err != nil {
		h.writeTransferErr(w, err)
		return
	}
	h.audit.Log(r.Context(), audit.Entry{
		ActorUserID: &u.ID,
		Action:      "NODE_COPY",
		TargetType:  "NODE",
		TargetID:    strings.Join(req.NodeIDs, ","),
		IPAddress:   middleware.ClientIP(r),
		UserAgent:   r.UserAgent(),
		Metadata:    map[string]any{"count": len(copied), "targetParentId": req.TargetParentID},
	})
	response.JSON(w, http.StatusCreated, copied)
}

func (h *Handler) writeTransferErr(w http.ResponseWriter, err error) {
	var conflicts TransferConflicts
	if errors.As(err, &conflicts) {
		response.Error(w, http.StatusConflict, "NAME_CONFLICT", err.Error(), conflicts)
		return
	}
	h.writeServiceErr(w, err)
}

type DuplicateCopy struct {
	ID       string `json:"id"`
	KeeperID string `json:"keeperId"`
	SHA256   string `json:"sha256"`
}

type trashBatchRequest struct {
	NodeIDs    []string        `json:"nodeIds"`
	Duplicates []DuplicateCopy `json:"duplicates"`
}

func (h *Handler) MoveToTrash(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	var req trashBatchRequest
	if err := response.DecodeJSON(w, r, &req, 128*1024); err != nil {
		response.BadRequest(w, "INVALID_JSON", err.Error())
		return
	}
	if req.Duplicates != nil {
		if len(req.NodeIDs) != 0 || len(req.Duplicates) > 250 {
			response.BadRequest(w, "INVALID_DUPLICATES", "Kirim maksimal 250 salinan per permintaan.")
			return
		}
		ids := make(map[string]bool, len(req.Duplicates))
		for _, c := range req.Duplicates {
			if c.ID == "" || c.KeeperID == "" || len(c.SHA256) != 64 || ids[c.ID] {
				response.BadRequest(w, "INVALID_DUPLICATES", "Data salinan duplikat tidak valid.")
				return
			}
			ids[c.ID] = true
		}
		for _, c := range req.Duplicates {
			if ids[c.KeeperID] {
				response.BadRequest(w, "INVALID_DUPLICATES", "Salinan yang dipertahankan tidak boleh dipindahkan.")
				return
			}
		}
		count, err := h.trashMover.TrashDuplicates(r, u.ID, req.Duplicates)
		if err != nil {
			h.writeServiceErr(w, err)
			return
		}
		response.JSON(w, http.StatusOK, map[string]any{"trashedCount": count, "skippedCount": len(req.Duplicates) - count})
		return
	}
	count, err := h.trashMover.TrashNodes(r, u.ID, req.NodeIDs)
	if err != nil {
		h.writeServiceErr(w, err)
		return
	}
	response.JSON(w, http.StatusOK, map[string]any{"trashedCount": count})
}

// Download forces Content-Disposition: attachment and supports resumable downloads.
func (h *Handler) Download(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	nodeID := chi.URLParam(r, "id")
	node, err := h.svc.GetActiveNode(r.Context(), u.ID, nodeID)
	if err != nil {
		h.writeServiceErr(w, err)
		return
	}

	diskPath, err := storage.ResolveUserFile(h.cfg.DataDir, u.ID, node.RelPath)
	if err != nil {
		response.Forbidden(w, "PATH_DENIED", err.Error())
		return
	}

	// If downloading a single folder directly, stream it as a .zip!
	if node.Type == "FOLDER" {
		releaseZip, err := storage.AcquireZipSlot(r.Context())
		if err != nil {
			response.Error(w, http.StatusServiceUnavailable, "ARCHIVE_BUSY", storage.ErrArchiveBusy.Error(), nil)
			return
		}
		defer releaseZip()
		entries, err := h.svc.ArchiveEntries(r.Context(), u.ID, []Node{*node})
		if err != nil {
			h.writeServiceErr(w, err)
			return
		}
		SetAttachmentHeaders(w, node.Name+".zip", "application/zip")
		if err := storage.StreamZip(r.Context(), w, entries); err != nil {
			panic(http.ErrAbortHandler)
		}
		return
	}

	f, stat, err := openRegularFile(diskPath)
	if err != nil {
		response.NotFound(w, "File fisik tidak ditemukan di penyimpanan.")
		return
	}
	defer f.Close()

	SetAttachmentHeaders(w, node.Name, "application/octet-stream")
	if node.SHA256 != "" {
		w.Header().Set("ETag", `"`+node.SHA256+`"`)
	}

	if r.Header.Get("Range") == "" {
		h.audit.Log(r.Context(), audit.Entry{
			ActorUserID: &u.ID,
			Action:      "FILE_DOWNLOAD",
			TargetType:  "NODE",
			TargetID:    node.ID,
			IPAddress:   middleware.ClientIP(r),
			UserAgent:   r.UserAgent(),
			Metadata:    map[string]any{"name": node.Name, "sizeBytes": node.SizeBytes},
		})
	}

	http.ServeContent(w, r, node.Name, stat.ModTime(), f)
}

// Archive streams multiple selected files/folders as an on-the-fly .zip without RAM buffering.
func (h *Handler) Archive(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	var nodeIDs []string

	if r.Method == http.MethodGet {
		raw := r.URL.Query().Get("ids")
		for _, part := range strings.Split(raw, ",") {
			if s := strings.TrimSpace(part); s != "" {
				nodeIDs = append(nodeIDs, s)
			}
		}
	} else {
		var req trashBatchRequest
		if err := response.DecodeJSON(w, r, &req, 128*1024); err != nil {
			response.BadRequest(w, "INVALID_JSON", err.Error())
			return
		}
		nodeIDs = req.NodeIDs
	}

	if len(nodeIDs) == 0 {
		response.BadRequest(w, "EMPTY_SELECTION", "Pilih minimal satu file atau folder untuk diunduh.")
		return
	}

	topNodes, err := h.svc.loadUniqueTopLevelNodes(r.Context(), u.ID, nodeIDs)
	if err != nil {
		h.writeServiceErr(w, err)
		return
	}

	zipName := "dikaricloud-archive.zip"
	if len(topNodes) == 1 {
		zipName = topNodes[0].Name + ".zip"
	}

	releaseZip, err := storage.AcquireZipSlot(r.Context())
	if err != nil {
		response.Error(w, http.StatusServiceUnavailable, "ARCHIVE_BUSY", storage.ErrArchiveBusy.Error(), nil)
		return
	}
	defer releaseZip()
	entries, err := h.svc.ArchiveEntries(r.Context(), u.ID, topNodes)
	if err != nil {
		h.writeServiceErr(w, err)
		return
	}

	h.audit.Log(r.Context(), audit.Entry{
		ActorUserID: &u.ID,
		Action:      "FILE_ARCHIVE_DOWNLOAD",
		TargetType:  "NODE",
		TargetID:    strings.Join(nodeIDs, ","),
		IPAddress:   middleware.ClientIP(r),
		UserAgent:   r.UserAgent(),
		Metadata:    map[string]any{"count": len(topNodes)},
	})

	SetAttachmentHeaders(w, zipName, "application/zip")
	if err := storage.StreamZip(r.Context(), w, entries); err != nil {
		panic(http.ErrAbortHandler)
	}
}

// Stream serves safe passive media (video, audio, images, PDF) with native HTTP 206 Partial Content Range support.
func (h *Handler) Stream(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	nodeID := chi.URLParam(r, "id")
	node, err := h.svc.GetActiveNode(r.Context(), u.ID, nodeID)
	if err != nil {
		h.writeServiceErr(w, err)
		return
	}
	if node.Type != "FILE" {
		response.BadRequest(w, "NOT_A_FILE", "Hanya file yang dapat di-stream.")
		return
	}

	if node.SHA256 != "" {
		w.Header().Set("ETag", `"`+node.SHA256+`"`)
	}
	ServeSafeInlineStream(w, r, h.cfg.DataDir, u.ID, node.RelPath, node.Name, node.MimeType, node.Extension)
}

// PreviewText serves text/markdown/code (including .html/.svg/.js source safely) strictly as text/plain with sandboxed CSP.
func (h *Handler) PreviewText(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	nodeID := chi.URLParam(r, "id")
	node, err := h.svc.GetActiveNode(r.Context(), u.ID, nodeID)
	if err != nil {
		h.writeServiceErr(w, err)
		return
	}
	if node.Type != "FILE" {
		response.BadRequest(w, "NOT_A_FILE", "Hanya file yang dapat ditampilkan pratinjaunya.")
		return
	}
	if !storage.IsTextPreviewable(node.MimeType, node.Extension) {
		response.Error(w, http.StatusUnsupportedMediaType, "UNSUPPORTED_TEXT_PREVIEW", "Format file ini tidak didukung untuk pratinjau teks.", nil)
		return
	}

	if r.URL.Query().Get("excerpt") == "1" {
		servePlainTextPreview(w, h.cfg.DataDir, u.ID, node.RelPath, 512)
		return
	}
	ServeSafePlainTextPreview(w, h.cfg.DataDir, u.ID, node.RelPath)
}

func (h *Handler) Thumbnail(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	nodeID := chi.URLParam(r, "id")
	node, err := h.svc.GetActiveNode(r.Context(), u.ID, nodeID)
	if err != nil {
		h.writeServiceErr(w, err)
		return
	}
	if node.ThumbStatus != "READY" {
		response.NotFound(w, "Thumbnail belum tersedia untuk file ini.")
		return
	}

	thumbPath := h.thumbs.ThumbPath(node.ID, node.SHA256)
	f, stat, err := openRegularFile(thumbPath)
	if err != nil {
		response.NotFound(w, "File thumbnail tidak ditemukan.")
		return
	}
	defer f.Close()

	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; sandbox")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, node.ID+".jpg", stat.ModTime(), f)
}

// ServeSafeInlineStream is shared between authenticated nodes and unlocked public shares.
func ServeSafeInlineStream(w http.ResponseWriter, r *http.Request, dataDir, ownerUserID, relPath, fileName, mimeType, ext string) {
	diskPath, err := storage.ResolveUserFile(dataDir, ownerUserID, relPath)
	if err != nil {
		response.Forbidden(w, "PATH_DENIED", err.Error())
		return
	}
	ServeSafeInlineStreamFile(w, r, diskPath, fileName, mimeType, ext)
}

// ServeSafeInlineStreamFile serves a resolved physical file safely inline after re-checking magic bytes.
func ServeSafeInlineStreamFile(w http.ResponseWriter, r *http.Request, diskPath, fileName, mimeType, ext string) {
	f, _, err := openRegularFile(diskPath)
	if err != nil {
		response.NotFound(w, "File fisik tidak ditemukan.")
		return
	}
	defer f.Close()
	ServeSafeInlineHandle(w, r, f, fileName, mimeType, ext)
}

func ServeSafeInlineHandle(w http.ResponseWriter, r *http.Request, f *os.File, fileName, mimeType, ext string) {
	if !storage.IsSafeInlineStreamMime(mimeType, ext) {
		response.Error(w, http.StatusUnsupportedMediaType, "UNSAFE_INLINE_MEDIA",
			"Tipe file ini diblokir dari render langsung demi mencegah Stored XSS. Gunakan pratinjau teks atau unduh file.", nil)
		return
	}

	// Re-verify magic bytes against active HTML/SVG polyglots before serving inline
	realMime, _ := storage.DetectOpenFileMime(f, fileName)
	if !storage.IsSafeInlineStreamMime(realMime, ext) {
		response.Error(w, http.StatusUnsupportedMediaType, "UNSAFE_INLINE_MEDIA",
			"Konten file terdeteksi berpotensi aktif dan tidak diizinkan dirender langsung.", nil)
		return
	}

	stat, err := f.Stat()
	if err != nil {
		response.NotFound(w, "File fisik tidak ditemukan.")
		return
	}

	hdr := w.Header()
	hdr.Set("Content-Type", realMime)
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Content-Disposition", formatContentDisposition("inline", fileName))
	if realMime == "application/pdf" {
		hdr.Set("Content-Security-Policy", "default-src 'none'; object-src 'self'; frame-ancestors 'self'")
	} else {
		hdr.Set("Content-Security-Policy", "default-src 'none'; media-src 'self'; img-src 'self'; frame-ancestors 'self'")
	}

	http.ServeContent(w, r, fileName, stat.ModTime(), f)
}

// ServeSafePlainTextPreview safely serves up to 2 MiB as strict text/plain with CSP sandbox.
func ServeSafePlainTextPreview(w http.ResponseWriter, dataDir, ownerUserID, relPath string) {
	servePlainTextPreview(w, dataDir, ownerUserID, relPath, maxPreviewTextBytes)
}

// ServeSafePlainTextExcerpt safely serves a 512-byte text snippet as strict text/plain with CSP sandbox.
func ServeSafePlainTextExcerpt(w http.ResponseWriter, dataDir, ownerUserID, relPath string) {
	servePlainTextPreview(w, dataDir, ownerUserID, relPath, 512)
}

func servePlainTextPreview(w http.ResponseWriter, dataDir, ownerUserID, relPath string, readLimit int64) {
	diskPath, err := storage.ResolveUserFile(dataDir, ownerUserID, relPath)
	if err != nil {
		response.Forbidden(w, "PATH_DENIED", err.Error())
		return
	}
	ServeSafePlainTextFile(w, diskPath, readLimit == 512)
}

// ServeSafePlainTextFile safely serves a resolved file (or 512-byte excerpt) as strict text/plain with CSP sandbox.
func ServeSafePlainTextFile(w http.ResponseWriter, diskPath string, excerpt bool) {
	f, _, err := openRegularFile(diskPath)
	if err != nil {
		response.NotFound(w, "File fisik tidak ditemukan.")
		return
	}
	defer f.Close()

	ServeSafePlainTextHandle(w, f, excerpt)
}

func ServeSafePlainTextHandle(w http.ResponseWriter, f *os.File, excerpt bool) {
	readLimit := int64(maxPreviewTextBytes)
	if excerpt {
		readLimit = 512
	}

	buf, err := io.ReadAll(io.LimitReader(f, readLimit+1))
	if err != nil {
		response.InternalError(w)
		return
	}

	truncated := int64(len(buf)) > readLimit
	if truncated {
		buf = buf[:readLimit]
		start := len(buf) - 1
		for start > 0 && !utf8.RuneStart(buf[start]) {
			start--
		}
		if !utf8.FullRune(buf[start:]) {
			buf = buf[:start]
		}
	}
	if bytes.IndexByte(buf, 0) >= 0 || !utf8.Valid(buf) {
		response.Error(w, http.StatusUnsupportedMediaType, "BINARY_FILE", "File biner tidak dapat ditampilkan sebagai teks.", nil)
		return
	}
	if !truncated && !excerpt {
		w.Header().Set("X-Content-SHA256", fmt.Sprintf("%x", sha256.Sum256(buf)))
	}

	hdr := w.Header()
	hdr.Set("Content-Type", "text/plain; charset=utf-8")
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	hdr.Set("X-Frame-Options", "DENY")
	if truncated {
		hdr.Set("X-Preview-Truncated", "true")
	} else {
		hdr.Set("X-Preview-Truncated", "false")
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf)
}

func SetAttachmentHeaders(w http.ResponseWriter, fileName, contentType string) {
	hdr := w.Header()
	hdr.Set("Content-Type", contentType)
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	hdr.Set("X-Frame-Options", "DENY")
	hdr.Set("Content-Disposition", formatContentDisposition("attachment", fileName))
}

func formatContentDisposition(disposition, fileName string) string {
	safeASCII := strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' || r == ';' {
			return '_'
		}
		return r
	}, fileName)
	if safeASCII == "" {
		safeASCII = "download"
	}
	escapedUTF8 := url.PathEscape(fileName)
	return fmt.Sprintf(`%s; filename="%s"; filename*=UTF-8''%s`, disposition, safeASCII, escapedUTF8)
}

func openRegularFile(diskPath string) (*os.File, os.FileInfo, error) {
	fi, err := os.Lstat(diskPath)
	if err != nil {
		return nil, nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, nil, errors.New("not a regular file")
	}
	f, err := os.Open(diskPath)
	if err != nil {
		return nil, nil, err
	}
	return f, fi, nil
}

func (h *Handler) writeServiceErr(w http.ResponseWriter, err error) {
	var partial *PartialCopyError
	switch {
	case errors.Is(err, ErrNodeNotFound):
		response.NotFound(w, err.Error())
	case errors.Is(err, ErrNameConflict):
		response.Conflict(w, "NAME_CONFLICT", err.Error())
	case errors.Is(err, ErrNodeChanged):
		response.Conflict(w, "NODE_CHANGED", err.Error())
	case errors.Is(err, ErrQuotaExceeded):
		response.QuotaExceeded(w, err.Error())
	case errors.Is(err, ErrCyclicMove), errors.Is(err, ErrNotAFolder), errors.Is(err, storage.ErrInvalidName), errors.Is(err, ErrTextTooLarge):
		response.ValidationError(w, err.Error(), nil)
	case errors.Is(err, storage.ErrPathTraversal):
		response.Forbidden(w, "PATH_TRAVERSAL_BLOCKED", err.Error())
	case errors.As(err, &partial):
		response.Error(w, http.StatusInternalServerError, "INTERNAL_ERROR",
			fmt.Sprintf("Penyalinan terhenti. %d item sudah tersimpan di folder tujuan.", partial.count), nil)
	default:
		response.InternalError(w)
	}
}

type createFileRequest struct {
	ParentID *string `json:"parentId"`
	Name     string  `json:"name"`
	Content  string  `json:"content"`
}

func (h *Handler) CreateFile(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	var req createFileRequest
	if err := response.DecodeJSON(w, r, &req, 6*1024*1024); err != nil {
		response.BadRequest(w, "INVALID_JSON", err.Error())
		return
	}
	node, err := h.svc.CreateTextFile(r.Context(), u.ID, req.ParentID, req.Name, req.Content)
	if err != nil {
		h.writeServiceErr(w, err)
		return
	}
	h.audit.Log(r.Context(), audit.Entry{
		ActorUserID: &u.ID,
		Action:      "FILE_CREATE_INLINE",
		TargetType:  "NODE",
		TargetID:    node.ID,
		IPAddress:   middleware.ClientIP(r),
		UserAgent:   r.UserAgent(),
		Metadata:    map[string]any{"name": node.Name, "sizeBytes": node.SizeBytes},
	})
	response.JSON(w, http.StatusCreated, node)
}

type updateContentRequest struct {
	Content        string  `json:"content"`
	ExpectedSHA256 *string `json:"expectedSha256"`
}

func (h *Handler) UpdateContent(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	nodeID := chi.URLParam(r, "id")
	var req updateContentRequest
	if err := response.DecodeJSON(w, r, &req, 6*1024*1024); err != nil {
		response.BadRequest(w, "INVALID_JSON", err.Error())
		return
	}
	updated, err := h.svc.UpdateTextContentChecked(r.Context(), u.ID, nodeID, req.Content, req.ExpectedSHA256, nil)
	if err != nil {
		if errors.Is(err, ErrNodeNotFound) || errors.Is(err, ErrNodeChanged) || errors.Is(err, ErrQuotaExceeded) || errors.Is(err, storage.ErrPathTraversal) {
			h.writeServiceErr(w, err)
			return
		}
		response.ValidationError(w, err.Error(), nil)
		return
	}
	h.audit.Log(r.Context(), audit.Entry{
		ActorUserID: &u.ID,
		Action:      "FILE_EDIT_INLINE",
		TargetType:  "NODE",
		TargetID:    updated.ID,
		IPAddress:   middleware.ClientIP(r),
		UserAgent:   r.UserAgent(),
		Metadata:    map[string]any{"name": updated.Name, "sizeBytes": updated.SizeBytes},
	})
	response.JSON(w, http.StatusOK, updated)
}

type starRequest struct {
	Starred bool `json:"starred"`
}

func (h *Handler) ToggleStar(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	nodeID := chi.URLParam(r, "id")
	var req starRequest
	if err := response.DecodeJSON(w, r, &req, 4*1024); err != nil {
		response.BadRequest(w, "INVALID_JSON", err.Error())
		return
	}
	updated, err := h.svc.SetStarred(r.Context(), u.ID, nodeID, req.Starred)
	if err != nil {
		h.writeServiceErr(w, err)
		return
	}
	response.JSON(w, http.StatusOK, updated)
}

func (h *Handler) Duplicates(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	groups, totalWasted, err := h.svc.FindDuplicates(r.Context(), u.ID)
	if err != nil {
		response.InternalError(w)
		return
	}
	response.JSON(w, http.StatusOK, map[string]any{
		"groups":           groups,
		"totalWastedBytes": totalWasted,
	})
}
