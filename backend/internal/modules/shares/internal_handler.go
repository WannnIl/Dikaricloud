package shares

import (
	"errors"
	"io"
	"math"
	"net/http"
	"os"
	"strings"

	"github.com/go-chi/chi/v5"

	"dikaricloud/backend/internal/media"
	"dikaricloud/backend/internal/middleware"
	"dikaricloud/backend/internal/modules/audit"
	"dikaricloud/backend/internal/modules/nodes"
	"dikaricloud/backend/internal/pkg/response"
	"dikaricloud/backend/internal/storage"
)

func (h *Handler) ListMembers(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	members, err := h.svc.ListFamilyMembers(r.Context(), u.ID)
	if err != nil {
		response.InternalError(w)
		return
	}
	response.JSON(w, http.StatusOK, members)
}

func (h *Handler) ListInternal(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	nodeID := r.URL.Query().Get("nodeId")
	items, err := h.svc.ListOwnerInternalShares(r.Context(), u.ID, nodeID)
	if err != nil {
		response.InternalError(w)
		return
	}
	response.JSON(w, http.StatusOK, items)
}

func (h *Handler) CreateInternal(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	var req CreateInternalShareInput
	if err := response.DecodeJSON(w, r, &req, 16*1024); err != nil {
		response.BadRequest(w, "INVALID_JSON", err.Error())
		return
	}
	created, err := h.svc.CreateInternalShare(r.Context(), u.ID, req)
	if err != nil {
		switch {
		case errors.Is(err, nodes.ErrNodeNotFound), errors.Is(err, ErrRecipientNotFound):
			response.NotFound(w, err.Error())
		case errors.Is(err, ErrCannotShareToSelf):
			response.ValidationError(w, err.Error(), nil)
		default:
			response.ValidationError(w, err.Error(), nil)
		}
		return
	}
	h.audit.Log(r.Context(), audit.Entry{
		ActorUserID: &u.ID,
		Action:      "INTERNAL_SHARE_CREATE",
		TargetType:  "USER_SHARE",
		TargetID:    created.ID,
		IPAddress:   middleware.ClientIP(r),
		UserAgent:   r.UserAgent(),
		Metadata: map[string]any{
			"nodeId":       created.NodeID,
			"isFamilyWide": created.IsFamilyWide,
			"permission":   created.Permission,
		},
	})
	response.JSON(w, http.StatusCreated, created)
}

func (h *Handler) DeleteInternal(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	shareID := chi.URLParam(r, "id")
	deleted, err := h.svc.DeleteInternalShare(r.Context(), u.ID, shareID)
	if err != nil {
		response.InternalError(w)
		return
	}
	if deleted == nil {
		response.NotFound(w, "Berbagi internal tidak ditemukan.")
		return
	}
	h.audit.Log(r.Context(), audit.Entry{
		ActorUserID: &u.ID,
		Action:      "INTERNAL_SHARE_DELETE",
		TargetType:  "USER_SHARE",
		TargetID:    shareID,
		IPAddress:   middleware.ClientIP(r),
		UserAgent:   r.UserAgent(),
		Metadata:    map[string]any{"shareId": shareID, "ownerId": deleted.OwnerID, "nodeId": deleted.NodeID, "nodeName": deleted.NodeName},
	})
	response.JSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (h *Handler) ListSharedWithMe(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	items, err := h.svc.ListSharedWithMe(r.Context(), u.ID)
	if err != nil {
		response.InternalError(w)
		return
	}
	response.JSON(w, http.StatusOK, items)
}

func (h *Handler) BrowseSharedWithMe(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	shareID := chi.URLParam(r, "shareId")
	folderID := r.URL.Query().Get("folderId")
	res, err := h.svc.BrowseSharedWithMe(r.Context(), u.ID, shareID, folderID)
	if err != nil {
		h.writeInternalShareErr(w, err)
		return
	}
	response.JSON(w, http.StatusOK, res)
}

func (h *Handler) StreamSharedWithMe(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	shareID := chi.URLParam(r, "shareId")
	nodeID := r.URL.Query().Get("nodeId")
	_, _, _, root, target, err := h.svc.ResolveSharedWithMeTarget(r.Context(), u.ID, shareID, nodeID)
	if err != nil {
		h.writeInternalShareErr(w, err)
		return
	}
	if target.Type != "FILE" {
		response.BadRequest(w, "NOT_A_FILE", "Hanya file yang dapat di-stream.")
		return
	}
	if target.SHA256 != "" {
		w.Header().Set("ETag", `"`+target.SHA256+`"`)
	}
	f, err := h.svc.openSharedFile(r.Context(), target, shareReadGuard(r.Context(), root, shareID, u.ID, nil))
	if err != nil {
		response.NotFound(w, "File tidak ditemukan atau telah berubah.")
		return
	}
	defer f.Close()
	nodes.ServeSafeInlineHandle(w, r, f, target.Name, target.MimeType, target.Extension)
}

func (h *Handler) PreviewTextSharedWithMe(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	shareID := chi.URLParam(r, "shareId")
	nodeID := r.URL.Query().Get("nodeId")
	_, _, _, root, target, err := h.svc.ResolveSharedWithMeTarget(r.Context(), u.ID, shareID, nodeID)
	if err != nil {
		h.writeInternalShareErr(w, err)
		return
	}
	if target.Type != "FILE" {
		response.BadRequest(w, "NOT_A_FILE", "Hanya file yang dapat ditampilkan pratinjaunya.")
		return
	}
	if !storage.IsTextPreviewable(target.MimeType, target.Extension) {
		response.Error(w, http.StatusUnsupportedMediaType, "UNSUPPORTED_TEXT_PREVIEW", "Format file ini tidak didukung untuk pratinjau teks.", nil)
		return
	}
	f, err := h.svc.openSharedFile(r.Context(), target, shareReadGuard(r.Context(), root, shareID, u.ID, nil))
	if err != nil {
		response.NotFound(w, "File tidak ditemukan atau telah berubah.")
		return
	}
	defer f.Close()
	nodes.ServeSafePlainTextHandle(w, f, r.URL.Query().Get("excerpt") == "1")
}

func (h *Handler) ThumbnailSharedWithMe(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	shareID := chi.URLParam(r, "shareId")
	nodeID := r.URL.Query().Get("nodeId")
	_, _, _, _, target, err := h.svc.ResolveSharedWithMeTarget(r.Context(), u.ID, shareID, nodeID)
	if err != nil {
		h.writeInternalShareErr(w, err)
		return
	}
	if target.ThumbStatus != "READY" {
		response.NotFound(w, "Thumbnail belum tersedia.")
		return
	}
	f, err := os.Open(h.thumbs.ThumbPath(target.ID, target.SHA256))
	if err != nil {
		response.NotFound(w, "Thumbnail tidak ditemukan.")
		return
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		response.NotFound(w, "Thumbnail tidak ditemukan.")
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; sandbox")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeContent(w, r, target.ID+".jpg", stat.ModTime(), f)
}

func (h *Handler) logSharedNodeAction(r *http.Request, action, shareID, ownerID string, node *nodes.Node) {
	h.audit.Log(r.Context(), audit.Entry{
		ActorUserID: &middleware.CurrentUser(r).ID,
		Action:      action,
		TargetType:  "NODE",
		TargetID:    node.ID,
		IPAddress:   middleware.ClientIP(r),
		UserAgent:   r.UserAgent(),
		Metadata:    map[string]any{"shareId": shareID, "ownerId": ownerID, "nodeId": node.ID, "nodeName": node.Name, "targetType": node.Type, "sizeBytes": node.SizeBytes},
	})
}

func (h *Handler) DownloadSharedWithMe(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	shareID := chi.URLParam(r, "shareId")
	nodeID := r.URL.Query().Get("nodeId")
	rec, _, _, root, target, err := h.svc.ResolveSharedWithMeTarget(r.Context(), u.ID, shareID, nodeID)
	if err != nil {
		h.writeInternalShareErr(w, err)
		return
	}
	guard := shareReadGuard(r.Context(), root, shareID, u.ID, nil)
	if target.Type == "FOLDER" {
		releaseZip, slotErr := storage.AcquireZipSlot(r.Context())
		if slotErr != nil {
			response.Error(w, http.StatusServiceUnavailable, "ARCHIVE_BUSY", storage.ErrArchiveBusy.Error(), nil)
			return
		}
		defer releaseZip()
		entries, err := h.svc.nodesSvc.ArchiveEntries(r.Context(), rec.OwnerID, []nodes.Node{*target}, guard)
		if err != nil {
			h.writeInternalShareErr(w, err)
			return
		}
		h.logSharedNodeAction(r, "INTERNAL_SHARE_DOWNLOAD", shareID, rec.OwnerID, target)
		nodes.SetAttachmentHeaders(w, target.Name+".zip", "application/zip")
		if err := storage.StreamZip(r.Context(), w, entries); err != nil {
			panic(http.ErrAbortHandler)
		}
		return
	}
	f, err := h.svc.openSharedFile(r.Context(), target, guard)
	if err != nil {
		response.NotFound(w, "File fisik tidak ditemukan.")
		return
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil || !stat.Mode().IsRegular() {
		response.NotFound(w, "File fisik tidak ditemukan.")
		return
	}
	h.logSharedNodeAction(r, "INTERNAL_SHARE_DOWNLOAD", shareID, rec.OwnerID, target)
	nodes.SetAttachmentHeaders(w, target.Name, "application/octet-stream")
	if target.SHA256 != "" {
		w.Header().Set("ETag", `"`+target.SHA256+`"`)
	}
	http.ServeContent(w, r, target.Name, stat.ModTime(), f)
}

type sharedContentReq struct {
	NodeID         string  `json:"nodeId"`
	Content        string  `json:"content"`
	ExpectedSHA256 *string `json:"expectedSha256"`
}

func (h *Handler) UpdateContentSharedWithMe(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	shareID := chi.URLParam(r, "shareId")
	var req sharedContentReq
	if err := response.DecodeJSON(w, r, &req, 6*1024*1024); err != nil {
		response.BadRequest(w, "INVALID_JSON", err.Error())
		return
	}
	updated, ownerID, err := h.svc.UpdateSharedTextContent(r.Context(), u.ID, shareID, req.NodeID, req.Content, req.ExpectedSHA256)
	if err != nil {
		h.writeInternalShareErr(w, err)
		return
	}
	h.logSharedNodeAction(r, "INTERNAL_SHARE_FILE_UPDATE", shareID, ownerID, updated)
	response.JSON(w, http.StatusOK, updated)
}

type sharedFolderReq struct {
	ParentID string `json:"parentId"`
	Name     string `json:"name"`
}

func (h *Handler) CreateFolderSharedWithMe(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	shareID := chi.URLParam(r, "shareId")
	var req sharedFolderReq
	if err := response.DecodeJSON(w, r, &req, 16*1024); err != nil {
		response.BadRequest(w, "INVALID_JSON", err.Error())
		return
	}
	created, ownerID, err := h.svc.CreateSharedSubfolder(r.Context(), u.ID, shareID, req.ParentID, req.Name)
	if err != nil {
		h.writeInternalShareErr(w, err)
		return
	}
	h.logSharedNodeAction(r, "INTERNAL_SHARE_FOLDER_CREATE", shareID, ownerID, created)
	response.JSON(w, http.StatusCreated, created)
}

type sharedFileReq struct {
	ParentID string `json:"parentId"`
	Name     string `json:"name"`
	Content  string `json:"content"`
}

func (h *Handler) CreateFileSharedWithMe(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	shareID := chi.URLParam(r, "shareId")
	var req sharedFileReq
	if err := response.DecodeJSON(w, r, &req, 6*1024*1024); err != nil {
		response.BadRequest(w, "INVALID_JSON", err.Error())
		return
	}
	created, ownerID, err := h.svc.CreateSharedTextFile(r.Context(), u.ID, shareID, req.ParentID, req.Name, req.Content)
	if err != nil {
		h.writeInternalShareErr(w, err)
		return
	}
	h.logSharedNodeAction(r, "INTERNAL_SHARE_FILE_CREATE", shareID, ownerID, created)
	response.JSON(w, http.StatusCreated, created)
}

func (h *Handler) UploadFileSharedWithMe(w http.ResponseWriter, r *http.Request) {
	u := middleware.CurrentUser(r)
	shareID := chi.URLParam(r, "shareId")

	rec, _, _, root, _, err := h.svc.ResolveSharedWithMeTarget(r.Context(), u.ID, shareID, "")
	if err != nil {
		h.writeInternalShareErr(w, err)
		return
	}
	if rec.Permission != "EDITOR" || root.Type != "FOLDER" {
		h.writeInternalShareErr(w, ErrEditorRequired)
		return
	}
	available, release, err := h.svc.reserveSharedUpload(r.Context(), rec.OwnerID, r.ContentLength)
	if err != nil {
		response.InternalError(w)
		return
	}
	defer release()
	const formOverhead = 1 << 20
	bodyLimit := min(available, math.MaxInt64-formOverhead) + formOverhead
	if r.ContentLength > bodyLimit {
		h.writeInternalShareErr(w, nodes.ErrQuotaExceeded)
		return
	}
	body := sharedUploadBody{ReadCloser: r.Body, response: http.NewResponseController(w)}
	r.Body = http.MaxBytesReader(w, body, bodyLimit)
	reader, err := r.MultipartReader()
	if err != nil {
		response.BadRequest(w, "INVALID_MULTIPART", "Gagal membaca form upload file.")
		return
	}
	parentID := strings.TrimSpace(r.URL.Query().Get("parentId"))
	var tmpPath, cleanName string
	var written int64
	defer func() {
		if tmpPath != "" {
			_ = os.Remove(tmpPath)
		}
	}()
	for {
		part, nextErr := reader.NextPart()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			h.writeSharedMultipartError(w, nextErr)
			return
		}
		switch part.FormName() {
		case "parentId":
			value, readErr := io.ReadAll(io.LimitReader(part, 257))
			if readErr != nil || len(value) > 256 {
				h.writeSharedMultipartError(w, readErr)
				return
			}
			parentID = strings.TrimSpace(string(value))
		case "file":
			if tmpPath != "" || part.FileName() == "" {
				h.writeSharedMultipartError(w, nil)
				return
			}
			cleanName, err = storage.SanitizeUploadSegment(part.FileName())
			if err != nil {
				h.writeInternalShareErr(w, err)
				return
			}
			tmpPath, written, err = h.svc.stageSharedUpload(part, min(available, math.MaxInt64-formOverhead))
			if err != nil {
				if errors.Is(err, nodes.ErrQuotaExceeded) {
					h.writeInternalShareErr(w, err)
				} else {
					h.writeSharedMultipartError(w, err)
				}
				return
			}
		default:
			h.writeSharedMultipartError(w, nil)
			return
		}
	}
	if tmpPath == "" {
		response.BadRequest(w, "MISSING_FILE", "Field file wajib disertakan.")
		return
	}
	rec, _, _, currentRoot, folder, err := h.svc.ResolveSharedWithMeTarget(r.Context(), u.ID, shareID, parentID)
	if err != nil {
		h.writeInternalShareErr(w, err)
		return
	}
	if rec.Permission != "EDITOR" {
		h.writeInternalShareErr(w, ErrEditorRequired)
		return
	}
	if folder.Type != "FOLDER" {
		h.writeInternalShareErr(w, nodes.ErrNotAFolder)
		return
	}
	created, _, ownerID, err := h.svc.publishSharedUpload(r.Context(), u.ID, rec, currentRoot, folder, cleanName, tmpPath, written)
	if err != nil {
		h.writeInternalShareErr(w, err)
		return
	}

	if h.thumbs != nil && created != nil {
		h.thumbs.Enqueue(media.Job{
			NodeID:   created.ID,
			UserID:   ownerID,
			Revision: created.SHA256,
			MimeType: created.MimeType,
			Ext:      created.Extension,
		})
	}
	if created != nil {
		h.logSharedNodeAction(r, "INTERNAL_SHARE_UPLOAD", shareID, ownerID, created)
	}
	response.JSON(w, http.StatusCreated, created)
}

func (h *Handler) writeSharedMultipartError(w http.ResponseWriter, err error) {
	if errors.Is(err, os.ErrDeadlineExceeded) {
		response.Error(w, http.StatusRequestTimeout, "UPLOAD_TIMEOUT", "Tidak ada data unggahan yang diterima dalam batas waktu.", nil)
		return
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		h.writeInternalShareErr(w, nodes.ErrQuotaExceeded)
		return
	}
	response.BadRequest(w, "INVALID_MULTIPART", "Gagal membaca form upload file.")
}

func (h *Handler) writeInternalShareErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, nodes.ErrNodeNotFound):
		response.NotFound(w, err.Error())
	case errors.Is(err, ErrEditorRequired), errors.Is(err, ErrInternalShareDenied), errors.Is(err, storage.ErrPathTraversal):
		response.Forbidden(w, "SHARE_PERMISSION_DENIED", err.Error())
	case errors.Is(err, nodes.ErrQuotaExceeded):
		response.QuotaExceeded(w, "Kuota pemilik folder bersama atau ruang disk bersama tidak mencukupi.")
	case errors.Is(err, nodes.ErrNameConflict):
		response.Conflict(w, "NAME_CONFLICT", err.Error())
	case errors.Is(err, nodes.ErrNodeChanged):
		response.Conflict(w, "NODE_CHANGED", err.Error())
	default:
		response.ValidationError(w, err.Error(), nil)
	}
}
