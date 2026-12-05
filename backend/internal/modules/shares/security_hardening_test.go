package shares

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"dikaricloud/backend/internal/middleware"
	"dikaricloud/backend/internal/modules/audit"
	"dikaricloud/backend/internal/modules/auth"
	"dikaricloud/backend/internal/modules/nodes"
	"dikaricloud/backend/internal/pkg/id"
	"dikaricloud/backend/internal/storage"
)

func TestPublicShareTransferLimit(t *testing.T) {
	s, db, cfg := testDrive(t)
	ctx := context.Background()
	folder, err := s.nodesSvc.CreateFolder(ctx, "owner", nil, "Album")
	if err != nil {
		t.Fatal(err)
	}
	editor, err := s.CreateInternalShare(ctx, "owner", CreateInternalShareInput{NodeID: folder.ID, RecipientUsername: "recipient", Permission: "EDITOR"})
	if err != nil {
		t.Fatal(err)
	}
	var photo bytes.Buffer
	if err := png.Encode(&photo, image.NewGray(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	data := photo.Bytes()
	media, _, _, err := s.UploadSharedFile(ctx, "recipient", editor.ID, folder.ID, "foto.png", bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := s.nodesSvc.CreateTextFile(ctx, "owner", &folder.ID, "catatan.txt", "contoh")
	if err != nil {
		t.Fatal(err)
	}

	h := NewHandler(s, cfg, nil, audit.NewService(db))
	router := chi.NewRouter()
	router.Get("/{token}", h.PublicGet)
	router.Get("/{token}/preview-text", h.PublicPreviewText)
	router.Get("/{token}/thumbnail", h.PublicThumbnail)
	router.Get("/{token}/stream", h.PublicStream)
	router.Get("/{token}/download", h.PublicDownload)
	router.Head("/{token}/download", h.PublicDownload)

	t.Run("responses without file bytes preserve quota", func(t *testing.T) {
		link, err := s.CreateShare(ctx, "owner", CreateShareInput{NodeID: media.ID, MaxDownloads: 1, Permission: "ALLOW_DOWNLOAD"})
		if err != nil {
			t.Fatal(err)
		}
		download := func(headers map[string]string, want int) *httptest.ResponseRecorder {
			t.Helper()
			req := httptest.NewRequest(http.MethodGet, "/"+link.Token+"/download", nil)
			for key, value := range headers {
				req.Header.Set(key, value)
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != want {
				t.Fatalf("got %d, want %d: %s", w.Code, want, w.Body.String())
			}
			return w
		}

		head := httptest.NewRecorder()
		router.ServeHTTP(head, httptest.NewRequest(http.MethodHead, "/"+link.Token+"/download", nil))
		if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Length") == "" {
			t.Fatalf("HEAD returned %d, headers %v and body %q", head.Code, head.Header(), head.Body.String())
		}
		download(map[string]string{"Range": "bytes=10000-"}, http.StatusRequestedRangeNotSatisfiable)
		download(map[string]string{"If-None-Match": "*"}, http.StatusNotModified)
		w := download(nil, http.StatusOK)
		if !bytes.Equal(w.Body.Bytes(), data) {
			t.Fatal("attachment bytes differ")
		}
		download(nil, http.StatusGone)
	})

	for _, max := range []int{1, 2} {
		t.Run(fmt.Sprintf("preview and download with limit %d", max), func(t *testing.T) {
			for _, item := range []struct {
				preview string
				node    *nodes.Node
				content []byte
			}{{"stream", media, data}, {"preview-text", doc, []byte("contoh")}} {
				link, err := s.CreateShare(ctx, "owner", CreateShareInput{NodeID: item.node.ID, MaxDownloads: max, Permission: "ALLOW_DOWNLOAD"})
				if err != nil {
					t.Fatal(err)
				}
				get := func(endpoint string, cookies []*http.Cookie, want int) *httptest.ResponseRecorder {
					t.Helper()
					req := httptest.NewRequest(http.MethodGet, "/"+link.Token+"/"+endpoint, nil)
					for _, cookie := range cookies {
						req.AddCookie(cookie)
					}
					w := httptest.NewRecorder()
					router.ServeHTTP(w, req)
					if w.Code != want {
						t.Fatalf("%s got %d, want %d: %s", endpoint, w.Code, want, w.Body.String())
					}
					return w
				}
				for i := 0; i < max; i++ {
					preview := get(item.preview, nil, http.StatusOK)
					file := get("download", preview.Result().Cookies(), http.StatusOK)
					if !bytes.Equal(file.Body.Bytes(), item.content) {
						t.Fatal("preview download bytes differ")
					}
					if i == max-1 {
						get("download", preview.Result().Cookies(), http.StatusGone)
					}
				}
				get("download", nil, http.StatusGone)
			}
		})
	}

	t.Run("busy archive preserves the last download", func(t *testing.T) {
		link, err := s.CreateShare(ctx, "owner", CreateShareInput{NodeID: folder.ID, MaxDownloads: 1, Permission: "ALLOW_DOWNLOAD"})
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 3; i++ {
			release, err := storage.AcquireZipSlot(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/"+link.Token+"/download", nil))
		if w.Code != http.StatusServiceUnavailable || w.Header().Get("Content-Disposition") != "" || !strings.Contains(w.Body.String(), "ARCHIVE_BUSY") {
			t.Fatalf("busy archive returned %d: %s", w.Code, w.Body.String())
		}
		resolved, err := s.ResolvePublicShare(ctx, link.Token)
		if err != nil || resolved.DownloadCount != 0 {
			t.Fatalf("busy archive consumed quota: %v", err)
		}
	})

	for _, tc := range []struct{ endpoint, initialRange string }{
		{"stream", ""}, {"stream", "bytes=0-5"}, {"stream", "bytes=2-5"}, {"download", "bytes=2-5"}, {"preview-text", ""},
	} {
		endpoint := tc.endpoint
		t.Run(endpoint+"/"+tc.initialRange, func(t *testing.T) {
			link, err := s.CreateShare(ctx, "owner", CreateShareInput{NodeID: folder.ID, MaxDownloads: 1, Permission: "ALLOW_DOWNLOAD"})
			if err != nil {
				t.Fatal(err)
			}
			check := func(path, byteRange, ifRange string, cookie *http.Cookie, status int) *httptest.ResponseRecorder {
				t.Helper()
				req := httptest.NewRequest(http.MethodGet, "/"+link.Token+path, nil)
				if byteRange != "" {
					req.Header.Set("Range", byteRange)
				}
				if ifRange != "" {
					req.Header.Set("If-Range", ifRange)
				}
				if cookie != nil {
					req.AddCookie(cookie)
				}
				w := httptest.NewRecorder()
				router.ServeHTTP(w, req)
				if w.Code != status {
					t.Fatalf("GET %s %q: got %d, want %d (%s)", path, byteRange, w.Code, status, w.Body.String())
				}
				return w
			}
			preview := "/preview-text?nodeId=" + doc.ID
			check("/preview-text?nodeId="+media.ID, "", "", nil, http.StatusUnsupportedMediaType)
			if endpoint == "preview-text" {
				check(preview, "", "", nil, http.StatusOK)
			} else {
				path := "/" + endpoint + "?nodeId=" + media.ID
				status := http.StatusPartialContent
				if tc.initialRange == "" {
					status = http.StatusOK
				}
				first := check(path, tc.initialRange, "", nil, status)
				if first.Header().Get("ETag") == "" || first.Header().Get("Cache-Control") != "private, no-store" {
					t.Fatal("missing limited transfer headers")
				}
				var cookie *http.Cookie
				for _, candidate := range first.Result().Cookies() {
					if strings.HasPrefix(candidate.Name, "dikaricloud_st_") {
						cookie = candidate
					}
				}
				if cookie == nil || !cookie.HttpOnly {
					t.Fatal("missing transfer cookie")
				}
				rest := check(path, "bytes=6-10", first.Header().Get("ETag"), cookie, http.StatusPartialContent)
				if len(rest.Result().Cookies()) != 0 {
					t.Fatal("a continuation extended the reservation")
				}
				if !bytes.Equal(rest.Body.Bytes(), data[6:11]) {
					t.Fatal("incorrect continuation bytes")
				}
				expired := *cookie
				expired.Value = s.signGuestGrant(link.ID, transferFingerprint(endpoint, media), time.Now().Add(-time.Second))
				check(path, "bytes=6-", "", &expired, http.StatusGone)
				check(path, "", "", cookie, http.StatusGone)
				check(path, "bytes=0-", "", cookie, http.StatusGone)
				check(path, "bytes=6-", `"outdated"`, cookie, http.StatusGone)
				check(path, "bytes=6-", "", nil, http.StatusGone)
				check("/"+endpoint+"?nodeId="+doc.ID, "bytes=2-", "", cookie, http.StatusGone)
				other := "stream"
				if endpoint == "stream" {
					other = "download"
				}
				check("/"+other+"?nodeId="+media.ID, "bytes=6-", "", cookie, http.StatusGone)
			}
			for _, path := range []string{"", "/stream?nodeId=" + media.ID, preview, "/thumbnail?nodeId=" + media.ID, "/download?nodeId=" + media.ID} {
				check(path, "", "", nil, http.StatusGone)
			}
		})
	}
}

func TestSharedNodePrivacyAndDeletionAuditTarget(t *testing.T) {
	s, db, cfg := testDrive(t)
	ctx := context.Background()
	private, err := s.nodesSvc.CreateFolder(ctx, "owner", nil, "Pribadi")
	if err != nil {
		t.Fatal(err)
	}
	root, err := s.nodesSvc.CreateFolder(ctx, "owner", &private.ID, "Tim")
	if err != nil {
		t.Fatal(err)
	}
	grant, err := s.CreateInternalShare(ctx, "owner", CreateInternalShareInput{NodeID: root.ID, RecipientUsername: "recipient", Permission: "EDITOR"})
	if err != nil {
		t.Fatal(err)
	}

	check := func(n *nodes.Node, path string, parent *string) {
		t.Helper()
		if n == nil || n.UserID != "" || n.IsStarred || n.RelPath != path ||
			(parent == nil) != (n.ParentID == nil) || (parent != nil && *parent != *n.ParentID) {
			t.Fatalf("unexpected shared metadata for %s: %+v", path, n)
		}
	}
	child, owner, err := s.CreateSharedSubfolder(ctx, "recipient", grant.ID, root.ID, "Rapat")
	if err != nil || owner != "owner" {
		t.Fatalf("create folder: %q %v", owner, err)
	}
	check(child, "Tim/Rapat", &root.ID)
	doc, owner, err := s.CreateSharedTextFile(ctx, "recipient", grant.ID, child.ID, "agenda.txt", "satu")
	if err != nil || owner != "owner" {
		t.Fatalf("create file: %q %v", owner, err)
	}
	check(doc, "Tim/Rapat/agenda.txt", &child.ID)
	doc, owner, err = s.UpdateSharedTextContent(ctx, "recipient", grant.ID, doc.ID, "dua", nil)
	if err != nil || owner != "owner" {
		t.Fatalf("update file: %q %v", owner, err)
	}
	check(doc, "Tim/Rapat/agenda.txt", &child.ID)
	upload, diskPath, owner, err := s.UploadSharedFile(ctx, "recipient", grant.ID, root.ID, "catatan.txt", strings.NewReader("isi"), 3)
	if err != nil || owner != "owner" || diskPath != "Pribadi/Tim/catatan.txt" {
		t.Fatalf("upload: %q %q %v", owner, diskPath, err)
	}
	check(upload, "Tim/catatan.txt", &root.ID)
	if _, err := db.Exec("UPDATE nodes SET is_starred = 1 WHERE user_id = 'owner'"); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListSharedWithMe(ctx, "recipient")
	if err != nil || len(list) != 1 {
		t.Fatalf("list: %v %v", list, err)
	}
	check(&list[0].Node, "Tim", nil)
	browse, err := s.BrowseSharedWithMe(ctx, "recipient", grant.ID, child.ID)
	if err != nil || len(browse.Items) != 1 {
		t.Fatalf("browse: %v %v", browse, err)
	}
	check(&browse.RootNode, "Tim", nil)
	check(&browse.CurrentFolder, "Tim/Rapat", &root.ID)
	check(&browse.Items[0], "Tim/Rapat/agenda.txt", &child.ID)
	expiry := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	if _, err := db.Exec("INSERT INTO sessions(id,user_id,token_hash,expires_at,created_at) VALUES ('session','recipient',?,?, '')", id.SHA256Hex("session-token"), expiry); err != nil {
		t.Fatal(err)
	}
	audits := audit.NewService(db)
	h := NewHandler(s, cfg, nil, audits)
	router := chi.NewRouter()
	router.Use(middleware.RequireAuth("session", auth.NewService(db, cfg)))
	router.Get("/{shareId}/download", h.DownloadSharedWithMe)
	router.Delete("/{id}", h.DeleteInternal)
	for _, tc := range []struct {
		method, path, action string
		node                 *nodes.Node
		status               int
	}{
		{http.MethodGet, "/" + grant.ID + "/download?nodeId=" + doc.ID, "INTERNAL_SHARE_DOWNLOAD", doc, http.StatusPartialContent},
		{http.MethodDelete, "/" + grant.ID, "INTERNAL_SHARE_DELETE", root, http.StatusOK},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.AddCookie(&http.Cookie{Name: "session", Value: "session-token"})
		req.Header.Set("User-Agent", "reader")
		req.RemoteAddr = "192.0.2.1:12345"
		if tc.method == http.MethodGet {
			req.Header.Set("Range", "bytes=1-")
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Fatalf("expected %d, got %d (%s)", tc.status, w.Code, w.Body.String())
		}
		records, _, err := audits.List(ctx, audit.Filter{UserID: "recipient", Action: tc.action})
		if err != nil || len(records) != 1 {
			t.Fatalf("audit %s: %+v %v", tc.action, records, err)
		}
		log := records[0]
		if log.UserAgent != "reader" || log.IPAddress != "192.0.2.1" || log.Metadata["ownerId"] != "owner" || log.Metadata["nodeId"] != tc.node.ID || log.Metadata["nodeName"] != tc.node.Name || log.Metadata["shareId"] != grant.ID {
			t.Fatalf("audit metadata: %+v", log)
		}
	}
}
