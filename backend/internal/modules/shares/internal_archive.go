package shares

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"dikaricloud/backend/internal/middleware"
	"dikaricloud/backend/internal/modules/audit"
	"dikaricloud/backend/internal/modules/nodes"
	"dikaricloud/backend/internal/pkg/response"
	"dikaricloud/backend/internal/storage"
)

// A form download uses an iframe to keep the file selection visible. Serve its
// errors as plain text so the parent can read the error envelope in any browser.
type archiveFrameResponse struct {
	http.ResponseWriter
}

func (w archiveFrameResponse) WriteHeader(status int) {
	if status >= 400 {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w archiveFrameResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (h *Handler) ArchiveSharedWithMe(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("frame") == "1" {
		w = archiveFrameResponse{w}
	}
	ctx := r.Context()
	user := middleware.CurrentUser(r)
	// A native browser form streams large archives directly to the download manager.
	r.Body = http.MaxBytesReader(w, r.Body, 256*1024)
	var items []sharedItemRef
	if err := r.ParseForm(); err != nil || json.Unmarshal([]byte(r.PostForm.Get("items")), &items) != nil {
		response.BadRequest(w, "INVALID_SELECTION", "Pilihan item bersama tidak valid.")
		return
	}
	if len(items) == 0 {
		response.BadRequest(w, "EMPTY_SELECTION", "Pilih minimal satu file atau folder untuk diunduh.")
		return
	}
	release, err := storage.AcquireZipSlot(ctx)
	if err != nil {
		response.Error(w, http.StatusServiceUnavailable, "ARCHIVE_BUSY", storage.ErrArchiveBusy.Error(), nil)
		return
	}
	defer release()

	sources := make([]nodes.ArchiveSource, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		if strings.TrimSpace(item.ShareID) == "" || strings.TrimSpace(item.NodeID) == "" {
			response.BadRequest(w, "INVALID_SELECTION", "Pilihan item bersama tidak valid.")
			return
		}
		rec, _, _, root, target, err := h.svc.ResolveSharedWithMeTarget(ctx, user.ID, item.ShareID, item.NodeID)
		if err != nil {
			if errors.Is(err, nodes.ErrNodeNotFound) {
				response.NotFound(w, nodes.ErrNodeNotFound.Error())
			} else {
				response.InternalError(w)
			}
			return
		}
		if !seen[target.ID] {
			seen[target.ID] = true
			sources = append(sources, nodes.ArchiveSource{
				Root: *target, OwnerID: rec.OwnerID,
				Guards: []func(*sql.Tx, string) error{shareReadGuard(ctx, root, rec.ID, user.ID, nil)},
			})
		}
	}

	entries, err := h.svc.nodesSvc.ArchiveSelection(ctx, sources)
	if err != nil {
		if errors.Is(err, nodes.ErrNodeChanged) {
			h.writeInternalShareErr(w, err)
		} else {
			response.InternalError(w)
		}
		return
	}

	h.audit.Log(ctx, audit.Entry{
		ActorUserID: &user.ID, Action: "INTERNAL_SHARE_ARCHIVE_DOWNLOAD", TargetType: "NODE",
		IPAddress: middleware.ClientIP(r), UserAgent: r.UserAgent(),
		Metadata: map[string]any{"count": len(sources)},
	})
	nodes.SetAttachmentHeaders(w, "dikaricloud-shared.zip", "application/zip")
	if err := storage.StreamZip(ctx, w, entries); err != nil {
		// Interrupt revoked or changed streams so the browser does not report a partial ZIP as a success.
		panic(http.ErrAbortHandler)
	}
}
