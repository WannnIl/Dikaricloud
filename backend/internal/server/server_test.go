package server_test

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dikaricloud/backend/internal/config"
	"dikaricloud/backend/internal/modules/auth"
	"dikaricloud/backend/internal/server"
)

func setupTestApp(t *testing.T) (*server.App, *httptest.Server) {
	t.Helper()
	tmp := t.TempDir()
	cfg := &config.Config{
		AppEnv:                     "test",
		Host:                       "127.0.0.1",
		Port:                       0,
		ConfigDir:                  filepath.Join(tmp, "config"),
		DataDir:                    filepath.Join(tmp, "data"),
		FrontendDistDir:            filepath.Join(tmp, "dist"),
		AppSecret:                  "super-secret-test-hmac-key-at-least-32-bytes-long",
		TrustedProxies:             []string{"127.0.0.0/8", "::1/128", "10.0.0.0/8", "100.64.0.0/10"},
		CookieName:                 "dikaricloud_session",
		SecureCookieMode:           "auto",
		SessionTTL:                 24 * time.Hour,
		ChunkSizeBytes:             256 * 1024, // 256 KiB chunk for fast tests
		MaxChunkSizeBytes:          4 * 1024 * 1024,
		UploadSessionTTL:           2 * time.Hour,
		TrashRetentionDays:         30,
		ThumbnailWorkers:           2,
		FFmpegEnabled:              false,
		FFmpegBin:                  "ffmpeg",
		LoginRateLimitPerMin:       4,
		ShareUnlockRateLimitPerMin: 3,
		DefaultUserQuotaBytes:      2 * 1024 * 1024, // 2 MiB default quota
		InitialAdminUser:           "admin",
		InitialAdminEmail:          "admin@dikaricloud.local",
		InitialAdminPassword:       "AdminStrongPass123!",
	}

	app, err := server.NewApp(cfg)
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	ts := httptest.NewServer(app.Router())
	t.Cleanup(func() {
		ts.Close()
		_ = app.Close()
	})
	return app, ts
}

func newClient(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar: %v", err)
	}
	return &http.Client{Jar: jar}
}

func doJSON(t *testing.T, client *http.Client, method, url string, body any, headers map[string]string) (*http.Response, map[string]any) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal json: %v", err)
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	for k, v := range headers {
		if v == "__DELETE__" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("do %s %s: %v", method, url, err)
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(resp.Body)
	var parsed map[string]any
	_ = json.Unmarshal(raw, &parsed)
	return resp, parsed
}

func TestSecurityAuthCSRFAndRateLimiting(t *testing.T) {
	_, ts := setupTestApp(t)
	adminClient := newClient(t)

	// 1. Login with X-Forwarded-Proto: https from trusted loopback proxy -> verify HttpOnly + Secure cookie
	resp, body := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]string{
		"identifier": "admin",
		"password":   "AdminStrongPass123!",
	}, map[string]string{
		"X-Forwarded-Proto": "https",
		"X-Forwarded-For":   "198.51.100.25",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 login, got %d: %v", resp.StatusCode, body)
	}

	foundCookie := false
	for _, c := range resp.Cookies() {
		if c.Name == "dikaricloud_session" {
			foundCookie = true
			if !c.HttpOnly {
				t.Errorf("expected HttpOnly cookie")
			}
			if !c.Secure {
				t.Errorf("expected Secure cookie when X-Forwarded-Proto=https")
			}
		}
	}
	if !foundCookie {
		t.Fatalf("session cookie not set")
	}

	// Re-login over plain HTTP test server so cookiejar sends cookie on subsequent http://127.0.0.1 requests
	resp, _ = doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]string{
		"identifier": "admin",
		"password":   "AdminStrongPass123!",
	}, map[string]string{"X-Forwarded-For": "198.51.100.26"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 plain login, got %d", resp.StatusCode)
	}

	// 2. Verify CSRF rejection when Cookie is present on POST without Origin or X-Requested-With
	csrfResp, csrfBody := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/v1/nodes/folders", map[string]any{
		"name": "CSRFTest",
	}, map[string]string{
		"X-Requested-With": "__DELETE__",
	})
	if csrfResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 CSRF rejection, got %d: %v", csrfResp.StatusCode, csrfBody)
	}

	// 3. Verify Rate Limiter triggers 429 after LoginRateLimitPerMin (4) attempts from same client IP
	attackerClient := newClient(t)
	got429 := false
	for i := 0; i < 6; i++ {
		r, _ := doJSON(t, attackerClient, http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]string{
			"identifier": "admin",
			"password":   "WrongPass999!",
		}, map[string]string{"X-Forwarded-For": "203.0.113.77"})
		if r.StatusCode == http.StatusTooManyRequests {
			got429 = true
			if r.Header.Get("Retry-After") == "" {
				t.Errorf("expected Retry-After header on 429")
			}
			break
		}
	}
	if !got429 {
		t.Fatalf("expected 429 rate limit on repeated failed logins")
	}
}

func TestEndToEndDriveFlowChunkedUploadRangeStreamXSSAndShares(t *testing.T) {
	_, ts := setupTestApp(t)
	adminClient := newClient(t)

	// Login Admin
	resp, _ := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]string{
		"identifier": "admin",
		"password":   "AdminStrongPass123!",
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin login failed: %d", resp.StatusCode)
	}

	// Create UserA with 1.5 MiB quota & UserB
	quota15MB := int64(1536 * 1024)
	resp, createA := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/v1/admin/users", map[string]any{
		"username":    "alice",
		"email":       "alice@drive.local",
		"displayName": "Alice",
		"password":    "AlicePass123!",
		"role":        "USER",
		"quotaBytes":  quota15MB,
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create alice failed: %d %v", resp.StatusCode, createA)
	}

	resp, _ = doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/v1/admin/users", map[string]any{
		"username":    "bob",
		"email":       "bob@drive.local",
		"displayName": "Bob",
		"password":    "BobPass12345!",
		"role":        "USER",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create bob failed: %d", resp.StatusCode)
	}

	// Login Alice & Bob
	aliceClient := newClient(t)
	doJSON(t, aliceClient, http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]string{
		"identifier": "alice", "password": "AlicePass123!",
	}, map[string]string{"X-Forwarded-For": "10.10.0.1"})

	bobClient := newClient(t)
	doJSON(t, bobClient, http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]string{
		"identifier": "bob", "password": "BobPass12345!",
	}, map[string]string{"X-Forwarded-For": "10.10.0.2"})

	// --- Security Check: Path Traversal Attempts ---
	for _, badName := range []string{"..", "../etc", `..\..\Windows`, "bad/slash"} {
		r, _ := doJSON(t, aliceClient, http.MethodPost, ts.URL+"/api/v1/nodes/folders", map[string]any{
			"name": badName,
		}, nil)
		if r.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422 for traversal folder name %q, got %d", badName, r.StatusCode)
		}
	}

	travResp, _ := doJSON(t, aliceClient, http.MethodPost, ts.URL+"/api/v1/uploads/init", map[string]any{
		"fileName":     "hack.txt",
		"relativePath": "../../etc/passwd",
		"totalSize":    12,
	}, nil)
	if travResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 PATH_TRAVERSAL_BLOCKED on relativePath ../../etc/passwd, got %d", travResp.StatusCode)
	}

	// --- Quota Enforcement Check ---
	overQuotaResp, _ := doJSON(t, aliceClient, http.MethodPost, ts.URL+"/api/v1/uploads/init", map[string]any{
		"fileName":  "huge.iso",
		"totalSize": 5 * 1024 * 1024, // 5 MiB > 1.5 MiB quota
	}, nil)
	if overQuotaResp.StatusCode != http.StatusInsufficientStorage {
		t.Fatalf("expected 507 QUOTA_EXCEEDED, got %d", overQuotaResp.StatusCode)
	}

	// --- Chunked Upload Out-of-Order WriteAt + SHA256 + Resume + HTTP 206 Streaming ---
	// Build synthetic 600 KiB MP4 payload (3 chunks: 256K, 256K, 88K)
	videoPayload := make([]byte, 600*1024)
	copy(videoPayload[:12], []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'm', 'p', '4', '2'})
	for i := 12; i < len(videoPayload); i++ {
		videoPayload[i] = byte((i * 31) % 251)
	}

	initResp, initBody := doJSON(t, aliceClient, http.MethodPost, ts.URL+"/api/v1/uploads/init", map[string]any{
		"fileName":     "holiday.mp4",
		"relativePath": "Videos/2026/holiday.mp4",
		"totalSize":    len(videoPayload),
		"mimeType":     "video/mp4",
	}, nil)
	if initResp.StatusCode != http.StatusCreated {
		t.Fatalf("init upload failed: %d %v", initResp.StatusCode, initBody)
	}
	uploadID := initBody["data"].(map[string]any)["uploadId"].(string)

	putChunk := func(idx int, slice []byte, shaHeader string) int {
		req, _ := http.NewRequest(http.MethodPut, fmt.Sprintf("%s/api/v1/uploads/%s/chunks/%d", ts.URL, uploadID, idx), bytes.NewReader(slice))
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		if shaHeader != "" {
			req.Header.Set("X-Chunk-SHA256", shaHeader)
		}
		r, err := aliceClient.Do(req)
		if err != nil {
			t.Fatalf("put chunk %d: %v", idx, err)
		}
		_ = r.Body.Close()
		return r.StatusCode
	}

	// Upload chunk 2 FIRST (out-of-order!)
	if code := putChunk(2, videoPayload[512*1024:], ""); code != http.StatusOK {
		t.Fatalf("chunk 2 expected 200, got %d", code)
	}
	// Test corrupted SHA-256 on chunk 0 -> must reject 422
	if code := putChunk(0, videoPayload[:256*1024], strings.Repeat("0", 64)); code != http.StatusUnprocessableEntity {
		t.Fatalf("corrupted checksum expected 422, got %d", code)
	}
	// Upload chunk 0 with valid SHA-256
	sum0 := sha256.Sum256(videoPayload[:256*1024])
	if code := putChunk(0, videoPayload[:256*1024], hex.EncodeToString(sum0[:])); code != http.StatusOK {
		t.Fatalf("chunk 0 expected 200, got %d", code)
	}

	// Simulate connection drop & Resume via InitUpload -> must return 200 with uploadedChunks [0, 2]
	resResp, resBody := doJSON(t, aliceClient, http.MethodPost, ts.URL+"/api/v1/uploads/init", map[string]any{
		"fileName":     "holiday.mp4",
		"relativePath": "Videos/2026/holiday.mp4",
		"totalSize":    len(videoPayload),
	}, nil)
	if resResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 resume, got %d %v", resResp.StatusCode, resBody)
	}
	resData := resBody["data"].(map[string]any)
	if resData["uploadId"].(string) != uploadID {
		t.Fatalf("expected resumed uploadId %s, got %v", uploadID, resData["uploadId"])
	}

	// Upload missing chunk 1 & Complete
	if code := putChunk(1, videoPayload[256*1024:512*1024], ""); code != http.StatusOK {
		t.Fatalf("chunk 1 expected 200, got %d", code)
	}
	compResp, compBody := doJSON(t, aliceClient, http.MethodPost, fmt.Sprintf("%s/api/v1/uploads/%s/complete", ts.URL, uploadID), map[string]string{}, nil)
	if compResp.StatusCode != http.StatusCreated {
		t.Fatalf("complete expected 201, got %d %v", compResp.StatusCode, compBody)
	}
	videoNode := compBody["data"].(map[string]any)
	videoNodeID := videoNode["id"].(string)

	// Verify User Isolation: Bob CANNOT access Alice's video
	bobResp, _ := doJSON(t, bobClient, http.MethodGet, ts.URL+"/api/v1/nodes/"+videoNodeID, nil, nil)
	if bobResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for Bob accessing Alice's file, got %d", bobResp.StatusCode)
	}

	// Verify HTTP 206 Partial Content Range Request on video stream
	rangeReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/nodes/"+videoNodeID+"/stream", nil)
	rangeReq.Header.Set("Range", "bytes=1000-1499")
	rangeResp, err := aliceClient.Do(rangeReq)
	if err != nil {
		t.Fatalf("range stream err: %v", err)
	}
	rangeBytes, _ := io.ReadAll(rangeResp.Body)
	_ = rangeResp.Body.Close()
	if rangeResp.StatusCode != http.StatusPartialContent {
		t.Fatalf("expected 206 Partial Content, got %d", rangeResp.StatusCode)
	}
	if !bytes.Equal(rangeBytes, videoPayload[1000:1500]) {
		t.Fatalf("range byte slice mismatch!")
	}
	if rangeResp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("missing nosniff on stream")
	}

	// Verify full download matches exact SHA-256 of 600 KiB payload
	dlResp, err := aliceClient.Get(ts.URL + "/api/v1/nodes/" + videoNodeID + "/download")
	if err != nil {
		t.Fatalf("download err: %v", err)
	}
	dlBytes, _ := io.ReadAll(dlResp.Body)
	_ = dlResp.Body.Close()
	if !bytes.Equal(dlBytes, videoPayload) {
		t.Fatalf("reconstructed chunked upload payload mismatch!")
	}
	if !strings.HasPrefix(dlResp.Header.Get("Content-Disposition"), "attachment;") {
		t.Errorf("expected Content-Disposition attachment, got %q", dlResp.Header.Get("Content-Disposition"))
	}

	// --- Stored XSS Mitigation Test: Upload evil.svg ---
	svgPayload := []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert('xss')"><circle r="10"/></svg>`)
	svgNodeID := uploadSmallFile(t, aliceClient, ts.URL, "evil.svg", svgPayload)

	// 1) /stream MUST refuse .svg inline rendering (415)
	svgStreamResp, _ := aliceClient.Get(ts.URL + "/api/v1/nodes/" + svgNodeID + "/stream")
	_ = svgStreamResp.Body.Close()
	if svgStreamResp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 blocking inline SVG XSS, got %d", svgStreamResp.StatusCode)
	}

	// 2) /preview-text MUST serve strictly as text/plain with sandbox CSP
	svgTextResp, _ := aliceClient.Get(ts.URL + "/api/v1/nodes/" + svgNodeID + "/preview-text")
	svgTextBody, _ := io.ReadAll(svgTextResp.Body)
	_ = svgTextResp.Body.Close()
	if svgTextResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on preview-text, got %d", svgTextResp.StatusCode)
	}
	if !strings.HasPrefix(svgTextResp.Header.Get("Content-Type"), "text/plain") {
		t.Fatalf("expected text/plain on preview-text, got %s", svgTextResp.Header.Get("Content-Type"))
	}
	if !strings.Contains(svgTextResp.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("expected sandbox CSP on preview-text, got %s", svgTextResp.Header.Get("Content-Security-Policy"))
	}
	if !bytes.Equal(svgTextBody, svgPayload) {
		t.Fatalf("preview-text content mismatch")
	}

	// --- Image Thumbnail Generation Test ---
	var pngBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 120, 80))
	for y := 0; y < 80; y++ {
		for x := 0; x < 120; x++ {
			img.Set(x, y, color.RGBA{R: 40, G: 120, B: 220, A: 255})
		}
	}
	_ = png.Encode(&pngBuf, img)
	pngNodeID := uploadSmallFile(t, aliceClient, ts.URL, "photo.png", pngBuf.Bytes())

	thumbReady := false
	for attempt := 0; attempt < 25; attempt++ {
		thResp, _ := aliceClient.Get(ts.URL + "/api/v1/nodes/" + pngNodeID + "/thumbnail")
		if thResp.StatusCode == http.StatusOK {
			_ = thResp.Body.Close()
			thumbReady = true
			break
		}
		_ = thResp.Body.Close()
		time.Sleep(80 * time.Millisecond)
	}
	if !thumbReady {
		t.Fatalf("expected generated JPEG thumbnail to become READY")
	}

	// --- Streaming Multi-File ZIP Test ---
	zipResp, err := aliceClient.Get(fmt.Sprintf("%s/api/v1/nodes/archive?ids=%s,%s", ts.URL, svgNodeID, pngNodeID))
	if err != nil {
		t.Fatalf("archive zip err: %v", err)
	}
	zipBytes, _ := io.ReadAll(zipResp.Body)
	_ = zipResp.Body.Close()
	if zipResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 archive zip, got %d", zipResp.StatusCode)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil || len(zr.File) != 2 {
		t.Fatalf("expected valid zip with 2 files, got err=%v count=%d", err, len(zr.File))
	}

	// --- Public Share Link (Password + VIEW_ONLY vs ALLOW_DOWNLOAD + Subtree Isolation) ---
	// Find Alice's "Videos" root folder ID
	_, rootList := doJSON(t, aliceClient, http.MethodGet, ts.URL+"/api/v1/nodes", nil, nil)
	items := rootList["data"].(map[string]any)["items"].([]any)
	var videosFolderID string
	for _, raw := range items {
		m := raw.(map[string]any)
		if m["name"] == "Videos" {
			videosFolderID = m["id"].(string)
		}
	}
	if videosFolderID == "" {
		t.Fatalf("Videos folder not found")
	}

	shResp, shBody := doJSON(t, aliceClient, http.MethodPost, ts.URL+"/api/v1/shares", map[string]any{
		"nodeId":     videosFolderID,
		"password":   "SecretShare123",
		"permission": "VIEW_ONLY",
	}, nil)
	if shResp.StatusCode != http.StatusCreated {
		t.Fatalf("create share failed: %d %v", shResp.StatusCode, shBody)
	}
	shareData := shBody["data"].(map[string]any)
	shareID := shareData["id"].(string)
	shareToken := shareData["token"].(string)

	guestClient := newClient(t)
	// Locked view should require password
	_, lockedPub := doJSON(t, guestClient, http.MethodGet, ts.URL+"/api/v1/public/shares/"+shareToken, nil, nil)
	if lockedPub["data"].(map[string]any)["requiresPassword"] != true {
		t.Fatalf("expected requiresPassword=true before unlock")
	}
	// Wrong password -> 401
	wrongUnlock, _ := doJSON(t, guestClient, http.MethodPost, ts.URL+"/api/v1/public/shares/"+shareToken+"/unlock", map[string]string{
		"password": "wrong",
	}, map[string]string{"X-Forwarded-For": "198.51.100.88"})
	if wrongUnlock.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 wrong share password, got %d", wrongUnlock.StatusCode)
	}
	// Correct password -> 200 + sets share cookie
	okUnlock, _ := doJSON(t, guestClient, http.MethodPost, ts.URL+"/api/v1/public/shares/"+shareToken+"/unlock", map[string]string{
		"password": "SecretShare123",
	}, map[string]string{"X-Forwarded-For": "198.51.100.89"})
	if okUnlock.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 share unlock, got %d", okUnlock.StatusCode)
	}

	// Guest can stream video inside shared Videos/2026 folder (206 Partial Content!)
	guestRangeReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/public/shares/"+shareToken+"/stream?nodeId="+videoNodeID, nil)
	guestRangeReq.Header.Set("Range", "bytes=0-99")
	guestStreamResp, _ := guestClient.Do(guestRangeReq)
	_ = guestStreamResp.Body.Close()
	if guestStreamResp.StatusCode != http.StatusPartialContent {
		t.Fatalf("expected 206 guest stream in VIEW_ONLY share, got %d", guestStreamResp.StatusCode)
	}

	// Guest CANNOT download when share is VIEW_ONLY (403)
	guestDlResp, _ := guestClient.Get(ts.URL + "/api/v1/public/shares/" + shareToken + "/download?nodeId=" + videoNodeID)
	_ = guestDlResp.Body.Close()
	if guestDlResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 SHARE_VIEW_ONLY on download, got %d", guestDlResp.StatusCode)
	}

	// Guest CANNOT escape shared folder subtree to access Alice's root pngNodeID!
	escapeResp, _ := guestClient.Get(ts.URL + "/api/v1/public/shares/" + shareToken + "/stream?nodeId=" + pngNodeID)
	_ = escapeResp.Body.Close()
	if escapeResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 blocking share subtree escape, got %d", escapeResp.StatusCode)
	}

	// Alice updates share permission to ALLOW_DOWNLOAD -> Guest can now download folder ZIP!
	doJSON(t, aliceClient, http.MethodPatch, ts.URL+"/api/v1/shares/"+shareID, map[string]any{
		"permission": "ALLOW_DOWNLOAD",
	}, nil)
	guestZipResp, _ := guestClient.Get(ts.URL + "/api/v1/public/shares/" + shareToken + "/download")
	_ = guestZipResp.Body.Close()
	if guestZipResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 folder zip download after switching to ALLOW_DOWNLOAD, got %d", guestZipResp.StatusCode)
	}

	// --- Trash Soft-Delete, Restore, & Permanent Delete Quota Release ---
	doJSON(t, aliceClient, http.MethodPost, ts.URL+"/api/v1/nodes/trash", map[string]any{
		"nodeIds": []string{videosFolderID},
	}, nil)

	_, trashList := doJSON(t, aliceClient, http.MethodGet, ts.URL+"/api/v1/trash", nil, nil)
	if len(trashList["data"].([]any)) != 1 {
		t.Fatalf("expected 1 root item in trash")
	}

	// Restore Videos folder
	resTrashResp, _ := doJSON(t, aliceClient, http.MethodPost, ts.URL+"/api/v1/trash/restore", map[string]any{
		"nodeIds": []string{videosFolderID},
	}, nil)
	if resTrashResp.StatusCode != http.StatusOK {
		t.Fatalf("restore trash failed: %d", resTrashResp.StatusCode)
	}

	// Trash again and permanently delete -> verify freedBytes >= 600 KiB
	doJSON(t, aliceClient, http.MethodPost, ts.URL+"/api/v1/nodes/trash", map[string]any{
		"nodeIds": []string{videosFolderID},
	}, nil)
	permResp, permBody := doJSON(t, aliceClient, http.MethodDelete, ts.URL+"/api/v1/trash?all=true", nil, nil)
	if permResp.StatusCode != http.StatusOK {
		t.Fatalf("permanent delete failed: %d %v", permResp.StatusCode, permBody)
	}
	freed := int64(permBody["data"].(map[string]any)["freedBytes"].(float64))
	if freed != int64(len(videoPayload)) {
		t.Fatalf("expected freedBytes=%d, got %d", len(videoPayload), freed)
	}

	// --- Admin RBAC, Real-Time Disk Stats & Audit Logs ---
	aliceAdminResp, _ := doJSON(t, aliceClient, http.MethodGet, ts.URL+"/api/v1/admin/stats", nil, nil)
	if aliceAdminResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin Alice on /admin/stats, got %d", aliceAdminResp.StatusCode)
	}

	statsResp, statsBody := doJSON(t, adminClient, http.MethodGet, ts.URL+"/api/v1/admin/stats", nil, nil)
	if statsResp.StatusCode != http.StatusOK {
		t.Fatalf("admin stats failed: %d", statsResp.StatusCode)
	}
	diskMap := statsBody["data"].(map[string]any)["disk"].(map[string]any)
	if diskMap["totalBytes"].(float64) <= 0 {
		t.Errorf("expected real OS disk totalBytes > 0, got %v", diskMap)
	}

	auditResp, auditBody := doJSON(t, adminClient, http.MethodGet, ts.URL+"/api/v1/admin/audit-logs?pageSize=50", nil, nil)
	if auditResp.StatusCode != http.StatusOK {
		t.Fatalf("audit logs failed: %d", auditResp.StatusCode)
	}
	if len(auditBody["data"].([]any)) < 5 {
		t.Errorf("expected rich audit trail entries, got %d", len(auditBody["data"].([]any)))
	}
}

func uploadSmallFile(t *testing.T, client *http.Client, baseURL, fileName string, content []byte) string {
	t.Helper()
	_, initBody := doJSON(t, client, http.MethodPost, baseURL+"/api/v1/uploads/init", map[string]any{
		"fileName":  fileName,
		"totalSize": len(content),
	}, nil)
	uid := initBody["data"].(map[string]any)["uploadId"].(string)
	if len(content) > 0 {
		req, _ := http.NewRequest(http.MethodPut, fmt.Sprintf("%s/api/v1/uploads/%s/chunks/0", baseURL, uid), bytes.NewReader(content))
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		r, err := client.Do(req)
		if err != nil || r.StatusCode != http.StatusOK {
			t.Fatalf("small chunk upload failed: err=%v", err)
		}
		_ = r.Body.Close()
	}
	r, compBody := doJSON(t, client, http.MethodPost, fmt.Sprintf("%s/api/v1/uploads/%s/complete", baseURL, uid), map[string]string{}, nil)
	if r.StatusCode != http.StatusCreated {
		t.Fatalf("complete small upload failed: %d %v", r.StatusCode, compBody)
	}
	return compBody["data"].(map[string]any)["id"].(string)
}

func TestSPAStaticAndFallbackServing(t *testing.T) {
	tmp := t.TempDir()
	realDist, err := filepath.Abs("../../../frontend/dist")
	if err != nil {
		t.Fatalf("resolve dist: %v", err)
	}
	if _, err := os.Stat(filepath.Join(realDist, "index.html")); err != nil {
		realDist = filepath.Join(tmp, "dist")
		if mkErr := os.MkdirAll(realDist, 0o755); mkErr != nil {
			t.Fatalf("mkdir fixture dist: %v", mkErr)
		}
		fixtures := map[string]string{
			"index.html":           "<!doctype html><html><body>Dikaricloud</body></html>",
			"manifest.webmanifest": `{"name":"Dikaricloud"}`,
			"sw.js":                "self.addEventListener('fetch', () => {});",
		}
		for name, body := range fixtures {
			if wErr := os.WriteFile(filepath.Join(realDist, name), []byte(body), 0o644); wErr != nil {
				t.Fatalf("write fixture %s: %v", name, wErr)
			}
		}
	}
	cfg := &config.Config{
		AppEnv:               "test",
		Host:                 "127.0.0.1",
		Port:                 0,
		ConfigDir:            filepath.Join(tmp, "config"),
		DataDir:              filepath.Join(tmp, "data"),
		FrontendDistDir:      realDist,
		AppSecret:            "super-secret-test-hmac-key-at-least-32-bytes-long",
		CookieName:           "dikaricloud_session",
		SessionTTL:           time.Hour,
		ChunkSizeBytes:       256 * 1024,
		MaxChunkSizeBytes:    1024 * 1024,
		UploadSessionTTL:     time.Hour,
		ThumbnailWorkers:     1,
		InitialAdminUser:     "admin",
		InitialAdminEmail:    "admin@dikaricloud.local",
		InitialAdminPassword: "AdminStrongPass123!",
	}
	app, err := server.NewApp(cfg)
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	ts := httptest.NewServer(app.Router())
	defer func() {
		ts.Close()
		_ = app.Close()
	}()

	// SPA deep routes (/drive, /s/token123) must serve index.html (200 OK)
	for _, route := range []string{"/", "/drive", "/s/sampletoken", "/manifest.webmanifest", "/sw.js"} {
		resp, err := http.Get(ts.URL + route)
		if err != nil {
			t.Fatalf("GET %s failed: %v", route, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 on %s, got %d", route, resp.StatusCode)
		}
	}

	// Unknown /api/* route must still return JSON 404 (not HTML!)
	apiResp, err := http.Get(ts.URL + "/api/v1/does-not-exist")
	if err != nil {
		t.Fatalf("GET unknown api: %v", err)
	}
	_ = apiResp.Body.Close()
	if apiResp.StatusCode != http.StatusNotFound || !strings.Contains(apiResp.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("expected JSON 404 on unknown API route, got %d (%s)", apiResp.StatusCode, apiResp.Header.Get("Content-Type"))
	}
}

func TestSecurity2FALockoutDuplicatesInlineEditAndMaintenance(t *testing.T) {
	_, ts := setupTestApp(t)
	adminClient := newClient(t)

	// 1. Login Admin & create user 'eve'
	resp, _ := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]string{
		"identifier": "admin",
		"password":   "AdminStrongPass123!",
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin login failed: %d", resp.StatusCode)
	}

	resp, _ = doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/v1/admin/users", map[string]any{
		"username":    "eve",
		"email":       "eve@drive.local",
		"displayName": "Eve",
		"password":    "EveStrongPass123!",
		"role":        "USER",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create eve failed: %d", resp.StatusCode)
	}

	// 2. Test Per-Account Brute-Force Lockout (5 wrong attempts from rotating IPs -> HTTP 423 Locked)
	for i := 0; i < 5; i++ {
		c := newClient(t)
		r, _ := doJSON(t, c, http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]string{
			"identifier": "eve",
			"password":   "WrongPass123!",
		}, map[string]string{"X-Forwarded-For": fmt.Sprintf("198.51.100.%d", 10+i)})
		if r.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 on wrong password attempt %d, got %d", i+1, r.StatusCode)
		}
	}

	lockedResp, _ := doJSON(t, newClient(t), http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]string{
		"identifier": "eve",
		"password":   "EveStrongPass123!",
	}, map[string]string{"X-Forwarded-For": "198.51.100.99"})
	if lockedResp.StatusCode != http.StatusLocked {
		t.Fatalf("expected 423 ACCOUNT_LOCKED after 5 failed attempts, got %d", lockedResp.StatusCode)
	}

	wrongPassword, _ := doJSON(t, newClient(t), http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]string{
		"identifier": "eve",
		"password":   "wrong-password",
	}, map[string]string{"X-Forwarded-For": "198.51.100.98"})
	if wrongPassword.StatusCode != http.StatusUnauthorized {
		t.Fatalf("incorrect password disclosed lock status: %d", wrongPassword.StatusCode)
	}

	// Admin unlocks Eve's account
	_, usersBody := doJSON(t, adminClient, http.MethodGet, ts.URL+"/api/v1/admin/users", nil, nil)
	var eveID string
	for _, raw := range usersBody["data"].([]any) {
		u := raw.(map[string]any)
		if u["username"] == "eve" {
			eveID = u["id"].(string)
			if u["isLocked"] != true {
				t.Fatalf("expected isLocked=true for eve")
			}
		}
	}
	unlockResp, _ := doJSON(t, adminClient, http.MethodPatch, ts.URL+"/api/v1/admin/users/"+eveID, map[string]any{
		"unlockAccount": true,
	}, nil)
	if unlockResp.StatusCode != http.StatusOK {
		t.Fatalf("admin unlock failed: %d", unlockResp.StatusCode)
	}

	// 3. Test 2FA TOTP Setup, Enable, Recovery Codes & 2-Step Login
	eveClient := newClient(t)
	r, _ := doJSON(t, eveClient, http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]string{
		"identifier": "eve",
		"password":   "EveStrongPass123!",
	}, map[string]string{"X-Forwarded-For": "198.51.100.100"})
	if r.StatusCode != http.StatusOK {
		t.Fatalf("eve login after unlock failed: %d", r.StatusCode)
	}

	setupResp, setupBody := doJSON(t, eveClient, http.MethodPost, ts.URL+"/api/v1/auth/2fa/setup", map[string]any{}, nil)
	if setupResp.StatusCode != http.StatusOK {
		t.Fatalf("2fa setup failed: %d", setupResp.StatusCode)
	}
	secret := setupBody["data"].(map[string]any)["secret"].(string)
	code, err := auth.GenerateTOTPCode(secret, time.Now().UTC())
	if err != nil {
		t.Fatalf("generate totp code: %v", err)
	}

	enableResp, enableBody := doJSON(t, eveClient, http.MethodPost, ts.URL+"/api/v1/auth/2fa/enable", map[string]string{
		"code": code, "password": "EveStrongPass123!",
	}, nil)
	if enableResp.StatusCode != http.StatusOK {
		t.Fatalf("2fa enable failed: %d %v", enableResp.StatusCode, enableBody)
	}
	recoveryCodes := enableBody["data"].(map[string]any)["recoveryCodes"].([]any)
	if len(recoveryCodes) != 8 {
		t.Fatalf("expected 8 recovery codes, got %d", len(recoveryCodes))
	}

	// Step 1 login without TOTP code -> returns requiresTwoFactor=true
	eveClient2 := newClient(t)
	step1Resp, step1Body := doJSON(t, eveClient2, http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]string{
		"identifier": "eve",
		"password":   "EveStrongPass123!",
	}, map[string]string{"X-Forwarded-For": "198.51.100.101"})
	if step1Resp.StatusCode != http.StatusOK || step1Body["data"].(map[string]any)["requiresTwoFactor"] != true {
		t.Fatalf("expected requiresTwoFactor=true, got %d %v", step1Resp.StatusCode, step1Body)
	}

	// Step 2 login using single-use recovery code -> succeeds!
	recCode := recoveryCodes[0].(string)
	step2Resp, _ := doJSON(t, eveClient2, http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]string{
		"identifier": "eve",
		"password":   "EveStrongPass123!",
		"totpCode":   recCode,
	}, map[string]string{"X-Forwarded-For": "198.51.100.102"})
	if step2Resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 login with recovery code, got %d", step2Resp.StatusCode)
	}

	// Reusing same recovery code must fail (401)
	reuseResp, _ := doJSON(t, newClient(t), http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]string{
		"identifier": "eve",
		"password":   "EveStrongPass123!",
		"totpCode":   recCode,
	}, map[string]string{"X-Forwarded-For": "198.51.100.103"})
	if reuseResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 reusing consumed recovery code, got %d", reuseResp.StatusCode)
	}

	// 4. Test Inline Text Create/Edit, Starred, Duplicates & ETag
	cfResp, cfBody := doJSON(t, eveClient2, http.MethodPost, ts.URL+"/api/v1/nodes/files", map[string]any{
		"name":    "notes.md",
		"content": "# Hello World\nInitial text",
	}, nil)
	if cfResp.StatusCode != http.StatusCreated {
		t.Fatalf("create inline text file failed: %d %v", cfResp.StatusCode, cfBody)
	}
	noteID := cfBody["data"].(map[string]any)["id"].(string)

	// Edit inline content
	edResp, edBody := doJSON(t, eveClient2, http.MethodPut, ts.URL+"/api/v1/nodes/"+noteID+"/content", map[string]any{
		"content": "# Hello World\nUpdated text content!",
	}, nil)
	if edResp.StatusCode != http.StatusOK {
		t.Fatalf("update inline content failed: %d %v", edResp.StatusCode, edBody)
	}

	// Star node & filter by starred
	starResp, _ := doJSON(t, eveClient2, http.MethodPatch, ts.URL+"/api/v1/nodes/"+noteID+"/star", map[string]any{
		"starred": true,
	}, nil)
	if starResp.StatusCode != http.StatusOK {
		t.Fatalf("star failed: %d", starResp.StatusCode)
	}
	_, starredList := doJSON(t, eveClient2, http.MethodGet, ts.URL+"/api/v1/nodes?type=starred", nil, nil)
	if len(starredList["data"].(map[string]any)["items"].([]any)) != 1 {
		t.Fatalf("expected 1 starred item")
	}

	// Duplicate detection: upload two identical binary payloads
	dupData := bytes.Repeat([]byte("DUPLICATE_BLOCK_DATA_"), 128)
	_ = uploadSmallFile(t, eveClient2, ts.URL, "copy1.bin", dupData)
	_ = uploadSmallFile(t, eveClient2, ts.URL, "copy2.bin", dupData)
	dupResp, dupBody := doJSON(t, eveClient2, http.MethodGet, ts.URL+"/api/v1/nodes/duplicates", nil, nil)
	if dupResp.StatusCode != http.StatusOK {
		t.Fatalf("duplicates endpoint failed: %d", dupResp.StatusCode)
	}
	dupDataMap := dupBody["data"].(map[string]any)
	if int64(dupDataMap["totalWastedBytes"].(float64)) != int64(len(dupData)) {
		t.Fatalf("expected totalWastedBytes=%d, got %v", len(dupData), dupDataMap["totalWastedBytes"])
	}

	// 5. Test Share Max Downloads Limit (maxDownloads = 1 -> 2nd download gets 410 Gone)
	shResp, shBody := doJSON(t, eveClient2, http.MethodPost, ts.URL+"/api/v1/shares", map[string]any{
		"nodeId":       noteID,
		"permission":   "ALLOW_DOWNLOAD",
		"maxDownloads": 1,
	}, nil)
	if shResp.StatusCode != http.StatusCreated {
		t.Fatalf("create limited share failed: %d %v", shResp.StatusCode, shBody)
	}
	shToken := shBody["data"].(map[string]any)["token"].(string)

	dl1, _ := http.Get(ts.URL + "/api/v1/public/shares/" + shToken + "/download")
	_ = dl1.Body.Close()
	if dl1.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on 1st limited share download, got %d", dl1.StatusCode)
	}
	dl2, _ := http.Get(ts.URL + "/api/v1/public/shares/" + shToken + "/download")
	_ = dl2.Body.Close()
	if dl2.StatusCode != http.StatusGone {
		t.Fatalf("expected 410 Gone after maxDownloads=1 reached, got %d", dl2.StatusCode)
	}

	// 6. Test Admin Online Backup (VACUUM INTO) & Optimize
	bkResp, bkBody := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/v1/admin/maintenance/backup", map[string]any{}, nil)
	if bkResp.StatusCode != http.StatusCreated {
		t.Fatalf("admin backup failed: %d %v", bkResp.StatusCode, bkBody)
	}
	optResp, optBody := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/v1/admin/maintenance/optimize", map[string]any{}, nil)
	if optResp.StatusCode != http.StatusOK {
		t.Fatalf("admin optimize failed: %d %v", optResp.StatusCode, optBody)
	}
}

func TestFamilyMultiUserStoragePoolInvitesAndInternalSharing(t *testing.T) {
	_, ts := setupTestApp(t)
	adminClient := newClient(t)

	// 1. Admin login
	resp, _ := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]string{
		"identifier": "admin",
		"password":   "AdminStrongPass123!",
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin login failed: %d", resp.StatusCode)
	}

	// 2. Admin creates Family Invite Code (Dynamic Shared Pool quotaBytes=0, maxUses=2)
	invResp, invBody := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/v1/admin/invites", map[string]any{
		"quotaBytes":    0,
		"maxUses":       2,
		"expiresInDays": 7,
		"note":          "Undangan Keluarga Inti",
	}, nil)
	if invResp.StatusCode != http.StatusCreated {
		t.Fatalf("create invite failed: %d %v", invResp.StatusCode, invBody)
	}
	inviteCode := invBody["data"].(map[string]any)["code"].(string)

	// Public GET invite info
	pubInvResp, pubInvBody := doJSON(t, newClient(t), http.MethodGet, ts.URL+"/api/v1/auth/invites/"+inviteCode, nil, nil)
	if pubInvResp.StatusCode != http.StatusOK || pubInvBody["data"].(map[string]any)["note"] != "Undangan Keluarga Inti" {
		t.Fatalf("get public invite failed: %d %v", pubInvResp.StatusCode, pubInvBody)
	}

	// 3. Two family members ('budi' and 'citra') self-register with the invite code
	budiClient := newClient(t)
	regBudi, regBudiBody := doJSON(t, budiClient, http.MethodPost, ts.URL+"/api/v1/auth/register-invite", map[string]string{
		"inviteCode":  inviteCode,
		"username":    "budi",
		"email":       "budi@family.local",
		"displayName": "Budi",
		"password":    "BudiSecretPass123!",
	}, map[string]string{"X-Forwarded-For": "10.20.0.1"})
	if regBudi.StatusCode != http.StatusCreated {
		t.Fatalf("budi self-register failed: %d %v", regBudi.StatusCode, regBudiBody)
	}
	if _, leaked := regBudiBody["data"].(map[string]any)["token"]; leaked {
		t.Fatal("browser registration exposed a bearer token")
	}

	citraClient := newClient(t)
	regCitra, _ := doJSON(t, citraClient, http.MethodPost, ts.URL+"/api/v1/auth/register-invite", map[string]string{
		"inviteCode":  inviteCode,
		"username":    "citra",
		"email":       "citra@family.local",
		"displayName": "Citra",
		"password":    "CitraSecretPass123!",
	}, map[string]string{"X-Forwarded-For": "10.20.0.2"})
	if regCitra.StatusCode != http.StatusCreated {
		t.Fatalf("citra self-register failed: %d", regCitra.StatusCode)
	}

	// 3rd registration must fail (maxUses=2)
	extraResp, _ := doJSON(t, newClient(t), http.MethodPost, ts.URL+"/api/v1/auth/register-invite", map[string]string{
		"inviteCode": inviteCode,
		"username":   "outsider",
		"email":      "out@family.local",
		"password":   "OutSecretPass123!",
	}, map[string]string{"X-Forwarded-For": "10.20.0.3"})
	if extraResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 INVITE_INVALID when maxUses exceeded, got %d", extraResp.StatusCode)
	}

	// 4. Budi creates private folder & private file; Citra creates private file
	_, budiPrivRes := doJSON(t, budiClient, http.MethodPost, ts.URL+"/api/v1/nodes/files", map[string]any{
		"name":    "gaji-rahasia-budi.txt",
		"content": "Rahasia Budi 123456",
	}, nil)
	if budiPrivRes["data"] == nil {
		t.Fatalf("budi create file failed: %v", budiPrivRes)
	}

	_, citraPrivRes := doJSON(t, citraClient, http.MethodPost, ts.URL+"/api/v1/nodes/files", map[string]any{
		"name":    "jurnal-pribadi-citra.md",
		"content": "Catatan Citra",
	}, nil)
	if citraPrivRes["data"] == nil {
		t.Fatalf("citra create file failed: %v", citraPrivRes)
	}

	// Verify Shared Storage Pool in /auth/me hides otherMembersBytes from non-admin Citra while Admin still sees aggregate usage
	_, citraMe := doJSON(t, citraClient, http.MethodGet, ts.URL+"/api/v1/auth/me", nil, nil)
	pool := citraMe["data"].(map[string]any)["storagePool"].(map[string]any)
	if int64(pool["otherMembersBytes"].(float64)) != 0 {
		t.Fatalf("expected non-admin otherMembersBytes to be hidden (0), got %v", pool)
	}
	if int64(pool["diskFreeBytes"].(float64)) <= 0 {
		t.Fatalf("expected diskFreeBytes > 0 in shared pool, got %v", pool)
	}
	_, adminMe := doJSON(t, adminClient, http.MethodGet, ts.URL+"/api/v1/auth/me", nil, nil)
	adminSharedPool := adminMe["data"].(map[string]any)["storagePool"].(map[string]any)
	if int64(adminSharedPool["otherMembersBytes"].(float64)) <= 0 {
		t.Fatalf("expected admin otherMembersBytes > 0 in shared pool, got %v", adminSharedPool)
	}

	// Verify Zero-Peek Privacy Shield: Admin /stats MUST return empty recentFiles
	_, adminStats := doJSON(t, adminClient, http.MethodGet, ts.URL+"/api/v1/admin/stats", nil, nil)
	recentFiles := adminStats["data"].(map[string]any)["recentFiles"].([]any)
	if len(recentFiles) != 0 {
		t.Fatalf("Privacy Shield violation: expected 0 recentFiles in admin stats, got %d", len(recentFiles))
	}

	// 5. Internal Sharing ("Shared with Me"): Budi shares a folder with Citra as EDITOR
	_, fldBody := doJSON(t, budiClient, http.MethodPost, ts.URL+"/api/v1/nodes/folders", map[string]any{
		"name": "Foto Liburan Keluarga",
	}, nil)
	sharedFolderID := fldBody["data"].(map[string]any)["id"].(string)

	isResp, isBody := doJSON(t, budiClient, http.MethodPost, ts.URL+"/api/v1/shares/internal", map[string]any{
		"nodeId":            sharedFolderID,
		"recipientUsername": "citra",
		"isFamilyWide":      false,
		"permission":        "EDITOR",
	}, nil)
	if isResp.StatusCode != http.StatusCreated {
		t.Fatalf("create internal share failed: %d %v", isResp.StatusCode, isBody)
	}
	internalShareID := isBody["data"].(map[string]any)["id"].(string)

	// Citra sees the share in /api/v1/shared-with-me
	_, swmBody := doJSON(t, citraClient, http.MethodGet, ts.URL+"/api/v1/shared-with-me", nil, nil)
	swmItems := swmBody["data"].([]any)
	if len(swmItems) != 1 {
		t.Fatalf("expected 1 shared-with-me item for citra, got %d", len(swmItems))
	}

	// Citra (EDITOR) creates a file inside Budi's shared folder & uploads a multipart file
	cfSharedResp, cfSharedBody := doJSON(t, citraClient, http.MethodPost, fmt.Sprintf("%s/api/v1/shared-with-me/%s/files", ts.URL, internalShareID), map[string]any{
		"parentId": sharedFolderID,
		"name":     "itinerary.md",
		"content":  "# Itinerary Bali",
	}, nil)
	if cfSharedResp.StatusCode != http.StatusCreated {
		t.Fatalf("citra create file in shared folder failed: %d %v", cfSharedResp.StatusCode, cfSharedBody)
	}

	// Multipart upload by Citra into Budi's shared folder
	var mpBuf bytes.Buffer
	mpw := multipart.NewWriter(&mpBuf)
	_ = mpw.WriteField("parentId", sharedFolderID)
	fw, _ := mpw.CreateFormFile("file", "tiket.txt")
	_, _ = fw.Write([]byte("KODE-BOOKING-XYZ"))
	_ = mpw.Close()
	upReq, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/api/v1/shared-with-me/%s/upload", ts.URL, internalShareID), &mpBuf)
	upReq.Header.Set("Content-Type", mpw.FormDataContentType())
	upReq.Header.Set("X-Requested-With", "XMLHttpRequest")
	upResp, err := citraClient.Do(upReq)
	if err != nil || upResp.StatusCode != http.StatusCreated {
		t.Fatalf("citra upload to shared folder failed: err=%v status=%v", err, upResp)
	}
	_ = upResp.Body.Close()

	// Admin (NOT a recipient of this private share!) must receive 404 when trying to browse it
	unauthBrowse, _ := doJSON(t, adminClient, http.MethodGet, fmt.Sprintf("%s/api/v1/shared-with-me/%s/browse", ts.URL, internalShareID), nil, nil)
	if unauthBrowse.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 blocking non-recipient access to internal share, got %d", unauthBrowse.StatusCode)
	}
}

func TestUploadThenPublicShareAndStoragePool(t *testing.T) {
	_, ts := setupTestApp(t)
	adminClient := newClient(t)

	// 1. Admin login (quotaBytes = 0 -> Pool Bersama mode)
	resp, _ := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]string{
		"identifier": "admin",
		"password":   "AdminStrongPass123!",
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin login failed: %d", resp.StatusCode)
	}

	meResp, meBody := doJSON(t, adminClient, http.MethodGet, ts.URL+"/api/v1/auth/me", nil, nil)
	if meResp.StatusCode != http.StatusOK {
		t.Fatalf("admin /auth/me failed: %d %v", meResp.StatusCode, meBody)
	}
	adminPool := meBody["data"].(map[string]any)["storagePool"].(map[string]any)
	if adminPool["diskTotalBytes"].(float64) <= 0 {
		t.Fatalf("expected diskTotalBytes > 0 in Pool Bersama mode, got %v", adminPool)
	}
	if adminPool["effectiveFreeBytes"].(float64) <= 0 {
		t.Fatalf("expected effectiveFreeBytes > 0 in Pool Bersama mode, got %v", adminPool)
	}

	// 2. Create capped user 'maya' (512 KiB quota) and verify /auth/me storagePool metrics
	quotaBytes := int64(512 * 1024)
	createResp, createBody := doJSON(t, adminClient, http.MethodPost, ts.URL+"/api/v1/admin/users", map[string]any{
		"username":    "maya",
		"email":       "maya@drive.local",
		"displayName": "Maya",
		"password":    "MayaSecretPass123!",
		"role":        "USER",
		"quotaBytes":  quotaBytes,
	}, nil)
	if createResp.StatusCode != http.StatusCreated {
		t.Fatalf("create maya failed: %d %v", createResp.StatusCode, createBody)
	}

	mayaClient := newClient(t)
	loginResp, _ := doJSON(t, mayaClient, http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]string{
		"identifier": "maya",
		"password":   "MayaSecretPass123!",
	}, map[string]string{"X-Forwarded-For": "10.30.0.1"})
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("maya login failed: %d", loginResp.StatusCode)
	}

	mayaMeResp, mayaMeBody := doJSON(t, mayaClient, http.MethodGet, ts.URL+"/api/v1/auth/me", nil, nil)
	if mayaMeResp.StatusCode != http.StatusOK {
		t.Fatalf("maya /auth/me failed: %d %v", mayaMeResp.StatusCode, mayaMeBody)
	}
	mayaPool := mayaMeBody["data"].(map[string]any)["storagePool"].(map[string]any)
	if mayaPool["diskTotalBytes"].(float64) <= 0 {
		t.Fatalf("expected diskTotalBytes > 0 for capped user, got %v", mayaPool)
	}
	if int64(mayaPool["effectiveFreeBytes"].(float64)) > quotaBytes {
		t.Fatalf("expected effectiveFreeBytes <= quotaBytes (%d), got %v", quotaBytes, mayaPool["effectiveFreeBytes"])
	}

	// 3. Chunked upload completion followed immediately by POST /api/v1/shares with .000Z expiresAt
	payload := bytes.Repeat([]byte("SHARE_POOL_TEST_"), 20*1024) // 320 KiB (2 chunks: 256 KiB + 64 KiB)
	initResp, initBody := doJSON(t, mayaClient, http.MethodPost, ts.URL+"/api/v1/uploads/init", map[string]any{
		"fileName":  "laporan.txt",
		"totalSize": len(payload),
		"mimeType":  "text/plain",
	}, nil)
	if initResp.StatusCode != http.StatusCreated {
		t.Fatalf("init upload failed: %d %v", initResp.StatusCode, initBody)
	}
	uploadID := initBody["data"].(map[string]any)["uploadId"].(string)

	for idx, chunk := range [][]byte{payload[:256*1024], payload[256*1024:]} {
		req, _ := http.NewRequest(http.MethodPut, fmt.Sprintf("%s/api/v1/uploads/%s/chunks/%d", ts.URL, uploadID, idx), bytes.NewReader(chunk))
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		putResp, err := mayaClient.Do(req)
		if err != nil || putResp.StatusCode != http.StatusOK {
			t.Fatalf("put chunk %d failed: err=%v resp=%v", idx, err, putResp)
		}
		_ = putResp.Body.Close()
	}

	compResp, compBody := doJSON(t, mayaClient, http.MethodPost, fmt.Sprintf("%s/api/v1/uploads/%s/complete", ts.URL, uploadID), map[string]string{}, nil)
	if compResp.StatusCode != http.StatusCreated {
		t.Fatalf("complete upload failed: %d %v", compResp.StatusCode, compBody)
	}
	nodeID := compBody["data"].(map[string]any)["id"].(string)

	expiresAtISO := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Millisecond).Format("2006-01-02T15:04:05.000Z")
	shareResp, shareBody := doJSON(t, mayaClient, http.MethodPost, ts.URL+"/api/v1/shares", map[string]any{
		"nodeId":     nodeID,
		"permission": "ALLOW_DOWNLOAD",
		"expiresAt":  expiresAtISO,
	}, nil)
	if shareResp.StatusCode != http.StatusCreated {
		t.Fatalf("create share with .000Z expiresAt failed: %d %v", shareResp.StatusCode, shareBody)
	}
	token := shareBody["data"].(map[string]any)["token"].(string)

	pubResp, pubBody := doJSON(t, newClient(t), http.MethodGet, ts.URL+"/api/v1/public/shares/"+token, nil, nil)
	if pubResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/public/shares/%s failed: %d %v", token, pubResp.StatusCode, pubBody)
	}
	pubData := pubBody["data"].(map[string]any)
	if pubData["share"].(map[string]any)["token"].(string) != token {
		t.Fatalf("unexpected public share token: %v", pubData)
	}
	if pubData["rootNode"].(map[string]any)["id"].(string) != nodeID {
		t.Fatalf("unexpected public share rootNode: %v", pubData)
	}

	// Verify /auth/me reflects updated usedBytes and remaining quota ceiling
	mayaAfterResp, mayaAfterBody := doJSON(t, mayaClient, http.MethodGet, ts.URL+"/api/v1/auth/me", nil, nil)
	if mayaAfterResp.StatusCode != http.StatusOK {
		t.Fatalf("maya /auth/me after upload failed: %d", mayaAfterResp.StatusCode)
	}
	mayaAfterPool := mayaAfterBody["data"].(map[string]any)["storagePool"].(map[string]any)
	if int64(mayaAfterPool["userUsedBytes"].(float64)) != int64(len(payload)) {
		t.Fatalf("expected userUsedBytes=%d, got %v", len(payload), mayaAfterPool["userUsedBytes"])
	}
	if mayaAfterPool["otherMembersBytes"] != float64(0) || mayaAfterPool["totalFamilyUsedBytes"] != float64(0) {
		t.Fatal("family usage is visible to a regular member")
	}
	if int64(mayaAfterPool["effectiveFreeBytes"].(float64)) > quotaBytes-int64(len(payload)) {
		t.Fatalf("expected effectiveFreeBytes <= %d after upload, got %v", quotaBytes-int64(len(payload)), mayaAfterPool["effectiveFreeBytes"])
	}
}

func TestDesktopBearerAuthAndShareGrantCompatibility(t *testing.T) {
	_, ts := setupTestApp(t)
	noCookieClient := &http.Client{}

	// 1a. User agent, X-Requested-With, and arbitrary client names cannot request a JSON token.
	webLoginResp, webLoginBody := doJSON(t, noCookieClient, http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]string{
		"identifier": "admin",
		"password":   "AdminStrongPass123!",
	}, map[string]string{
		"X-Forwarded-For":      "10.50.0.10",
		"X-Dikaricloud-Client": "unknown-client",
		"User-Agent":           "Dikaricloud Sync PC/1",
		"X-Requested-With":     "DikaricloudMobile",
	})
	if webLoginResp.StatusCode != http.StatusOK {
		t.Fatalf("web admin login failed: %d %v", webLoginResp.StatusCode, webLoginBody)
	}
	if _, leaked := webLoginBody["data"].(map[string]any)["token"]; leaked {
		t.Fatalf("expected web login JSON to omit raw bearer token, got %v", webLoginBody["data"])
	}

	// 1b. Explicit desktop login returns a bearer token and the session cookie.
	loginResp, loginBody := doJSON(t, noCookieClient, http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]string{
		"identifier": "admin",
		"password":   "AdminStrongPass123!",
	}, map[string]string{
		"X-Dikaricloud-Client": "sync-desktop",
		"X-Forwarded-For":      "10.50.0.11",
	})
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("admin login failed: %d %v", loginResp.StatusCode, loginBody)
	}
	loginData, ok := loginBody["data"].(map[string]any)
	if !ok {
		t.Fatalf("expected data object in login response: %v", loginBody)
	}
	adminToken, _ := loginData["token"].(string)
	if adminToken == "" {
		t.Fatalf("expected non-empty token in login JSON data, got %v", loginData)
	}
	hasSessionCookie := false
	for _, c := range loginResp.Cookies() {
		if c.Name == "dikaricloud_session" && c.HttpOnly && c.Value == adminToken {
			hasSessionCookie = true
		}
	}
	if !hasSessionCookie {
		t.Fatalf("expected Set-Cookie dikaricloud_session matching token to be preserved")
	}

	// 2. Bearer auth on protected routes
	unauthMe, _ := doJSON(t, noCookieClient, http.MethodGet, ts.URL+"/api/v1/auth/me", nil, nil)
	if unauthMe.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without auth, got %d", unauthMe.StatusCode)
	}
	badBearerMe, _ := doJSON(t, noCookieClient, http.MethodGet, ts.URL+"/api/v1/auth/me", nil, map[string]string{
		"Authorization": "Bearer bad-token-12345",
	})
	if badBearerMe.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 with invalid Bearer token, got %d", badBearerMe.StatusCode)
	}
	okBearerMe, meBody := doJSON(t, noCookieClient, http.MethodGet, ts.URL+"/api/v1/auth/me", nil, map[string]string{
		"Authorization": "Bearer " + adminToken,
	})
	if okBearerMe.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /auth/me with Bearer token, got %d %v", okBearerMe.StatusCode, meBody)
	}

	// Regression: explicit Authorization header must fail closed without falling back to valid session cookie
	cookieOnlyMe, _ := doJSON(t, noCookieClient, http.MethodGet, ts.URL+"/api/v1/auth/me", nil, map[string]string{
		"Cookie": "dikaricloud_session=" + adminToken,
	})
	if cookieOnlyMe.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /auth/me with cookie alone, got %d", cookieOnlyMe.StatusCode)
	}
	authHeaderCases := []struct {
		name       string
		authHeader string
		wantStatus int
	}{
		{name: "empty bearer with trailing space", authHeader: "Bearer ", wantStatus: http.StatusUnauthorized},
		{name: "empty bearer without trailing space", authHeader: "Bearer", wantStatus: http.StatusUnauthorized},
		{name: "non-bearer basic scheme", authHeader: "Basic dXNlcjpwYXNz", wantStatus: http.StatusUnauthorized},
		{name: "invalid bearer token", authHeader: "Bearer invalidtoken", wantStatus: http.StatusUnauthorized},
		{name: "case-insensitive bearer with valid token", authHeader: "bearer " + adminToken, wantStatus: http.StatusOK},
	}
	for _, tc := range authHeaderCases {
		resp, _ := doJSON(t, noCookieClient, http.MethodGet, ts.URL+"/api/v1/auth/me", nil, map[string]string{
			"Cookie":        "dikaricloud_session=" + adminToken,
			"Authorization": tc.authHeader,
		})
		if resp.StatusCode != tc.wantStatus {
			t.Fatalf("case %q (Authorization=%q + valid cookie): expected %d, got %d", tc.name, tc.authHeader, tc.wantStatus, resp.StatusCode)
		}
	}

	adminBearerHeaders := map[string]string{
		"Authorization":    "Bearer " + adminToken,
		"X-Requested-With": "DikaricloudMobile",
	}
	fldResp, fldBody := doJSON(t, noCookieClient, http.MethodPost, ts.URL+"/api/v1/nodes/folders", map[string]any{
		"name": "MobileFolder",
	}, adminBearerHeaders)
	if fldResp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 creating folder via Bearer, got %d %v", fldResp.StatusCode, fldBody)
	}

	// 3. Register-invite returns JSON "token" AND works via Bearer
	invResp, invBody := doJSON(t, noCookieClient, http.MethodPost, ts.URL+"/api/v1/admin/invites", map[string]any{
		"quotaBytes":    0,
		"maxUses":       1,
		"expiresInDays": 7,
		"note":          "Mobile Invite",
	}, adminBearerHeaders)
	if invResp.StatusCode != http.StatusCreated {
		t.Fatalf("create invite failed: %d %v", invResp.StatusCode, invBody)
	}
	inviteCode := invBody["data"].(map[string]any)["code"].(string)

	regResp, regBody := doJSON(t, noCookieClient, http.MethodPost, ts.URL+"/api/v1/auth/register-invite", map[string]string{
		"inviteCode":  inviteCode,
		"username":    "mobileuser",
		"email":       "mobile@family.local",
		"displayName": "Mobile User",
		"password":    "MobilePass123!",
	}, map[string]string{
		"X-Dikaricloud-Client": "sync-desktop",
		"X-Forwarded-For":      "10.50.0.1",
	})
	if regResp.StatusCode != http.StatusCreated {
		t.Fatalf("register-invite failed: %d %v", regResp.StatusCode, regBody)
	}
	regData := regBody["data"].(map[string]any)
	regToken, _ := regData["token"].(string)
	if regToken == "" {
		t.Fatalf("expected non-empty token in register-invite JSON data")
	}
	hasRegCookie := false
	for _, c := range regResp.Cookies() {
		if c.Name == "dikaricloud_session" && c.HttpOnly && c.Value == regToken {
			hasRegCookie = true
		}
	}
	if !hasRegCookie {
		t.Fatalf("expected Set-Cookie preserved on register-invite")
	}

	regMeResp, _ := doJSON(t, noCookieClient, http.MethodGet, ts.URL+"/api/v1/auth/me", nil, map[string]string{
		"Authorization": "Bearer " + regToken,
	})
	if regMeResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /auth/me with register-invite Bearer token, got %d", regMeResp.StatusCode)
	}

	// 4. Multi-session isCurrent, revokeOtherSessions, and logout via Bearer
	loginWithUser := func(ip string) string {
		r, b := doJSON(t, noCookieClient, http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]string{
			"identifier": "mobileuser",
			"password":   "MobilePass123!",
		}, map[string]string{
			"X-Dikaricloud-Client": "sync-desktop",
			"X-Forwarded-For":      ip,
		})
		if r.StatusCode != http.StatusOK {
			t.Fatalf("mobileuser login failed: %d %v", r.StatusCode, b)
		}
		return b["data"].(map[string]any)["token"].(string)
	}

	tok1 := regToken
	tok2 := loginWithUser("10.50.0.2")
	tok3 := loginWithUser("10.50.0.3")

	sessResp, sessBody := doJSON(t, noCookieClient, http.MethodGet, ts.URL+"/api/v1/auth/sessions", nil, map[string]string{
		"Authorization": "Bearer " + tok2,
	})
	if sessResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /auth/sessions failed: %d %v", sessResp.StatusCode, sessBody)
	}
	sessions := sessBody["data"].([]any)
	if len(sessions) != 3 {
		t.Fatalf("expected 3 sessions, got %d", len(sessions))
	}
	currentCount := 0
	for _, raw := range sessions {
		s := raw.(map[string]any)
		if s["isCurrent"] == true {
			currentCount++
		}
	}
	if currentCount != 1 {
		t.Fatalf("expected exactly 1 session with isCurrent=true, got %d", currentCount)
	}

	// Change password with revokeOtherSessions=true using tok2
	pwResp, pwBody := doJSON(t, noCookieClient, http.MethodPatch, ts.URL+"/api/v1/auth/password", map[string]any{
		"currentPassword":     "MobilePass123!",
		"newPassword":         "MobilePassUpdated456!",
		"revokeOtherSessions": true,
	}, map[string]string{
		"Authorization":    "Bearer " + tok2,
		"X-Requested-With": "DikaricloudMobile",
	})
	if pwResp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH /auth/password failed: %d %v", pwResp.StatusCode, pwBody)
	}

	for _, revokedTok := range []string{tok1, tok3} {
		r, _ := doJSON(t, noCookieClient, http.MethodGet, ts.URL+"/api/v1/auth/me", nil, map[string]string{
			"Authorization": "Bearer " + revokedTok,
		})
		if r.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 for revoked sibling session, got %d", r.StatusCode)
		}
	}
	stillAlive, _ := doJSON(t, noCookieClient, http.MethodGet, ts.URL+"/api/v1/auth/me", nil, map[string]string{
		"Authorization": "Bearer " + tok2,
	})
	if stillAlive.StatusCode != http.StatusOK {
		t.Fatalf("expected current session tok2 to remain valid (200), got %d", stillAlive.StatusCode)
	}

	// Logout tok2 -> revoked
	logoutResp, _ := doJSON(t, noCookieClient, http.MethodPost, ts.URL+"/api/v1/auth/logout", nil, map[string]string{
		"Authorization":    "Bearer " + tok2,
		"X-Requested-With": "DikaricloudMobile",
	})
	if logoutResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /auth/logout failed: %d", logoutResp.StatusCode)
	}
	afterLogout, _ := doJSON(t, noCookieClient, http.MethodGet, ts.URL+"/api/v1/auth/me", nil, map[string]string{
		"Authorization": "Bearer " + tok2,
	})
	if afterLogout.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 after logout, got %d", afterLogout.StatusCode)
	}

	// 5. Public share unlock delivers an HttpOnly cookie; existing grant headers remain accepted.
	folderID := fldBody["data"].(map[string]any)["id"].(string)
	fileResp, fileBody := doJSON(t, noCookieClient, http.MethodPost, ts.URL+"/api/v1/nodes/files", map[string]any{
		"parentId": folderID,
		"name":     "mobile-share.txt",
		"content":  "Halo dari mobile share grant test!",
	}, adminBearerHeaders)
	if fileResp.StatusCode != http.StatusCreated {
		t.Fatalf("create file failed: %d %v", fileResp.StatusCode, fileBody)
	}
	fileID := fileBody["data"].(map[string]any)["id"].(string)

	// Upload a small PNG into MobileFolder using Bearer token so /stream returns 200/206
	var pngBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.Set(x, y, color.RGBA{R: 10, G: 150, B: 200, A: 255})
		}
	}
	_ = png.Encode(&pngBuf, img)
	pngBytes := pngBuf.Bytes()
	upInitResp, upInitBody := doJSON(t, noCookieClient, http.MethodPost, ts.URL+"/api/v1/uploads/init", map[string]any{
		"parentId":  folderID,
		"fileName":  "mobile-photo.png",
		"totalSize": len(pngBytes),
		"mimeType":  "image/png",
	}, adminBearerHeaders)
	if upInitResp.StatusCode != http.StatusCreated {
		t.Fatalf("upload init via Bearer failed: %d %v", upInitResp.StatusCode, upInitBody)
	}
	upID := upInitBody["data"].(map[string]any)["uploadId"].(string)
	chunkReq, _ := http.NewRequest(http.MethodPut, fmt.Sprintf("%s/api/v1/uploads/%s/chunks/0", ts.URL, upID), bytes.NewReader(pngBytes))
	chunkReq.Header.Set("Content-Type", "application/octet-stream")
	chunkReq.Header.Set("Authorization", "Bearer "+adminToken)
	chunkReq.Header.Set("X-Requested-With", "DikaricloudMobile")
	chunkResp, chunkErr := noCookieClient.Do(chunkReq)
	if chunkErr != nil || chunkResp.StatusCode != http.StatusOK {
		t.Fatalf("upload chunk via Bearer failed: err=%v resp=%v", chunkErr, chunkResp)
	}
	_ = chunkResp.Body.Close()
	upCompResp, upCompBody := doJSON(t, noCookieClient, http.MethodPost, fmt.Sprintf("%s/api/v1/uploads/%s/complete", ts.URL, upID), map[string]string{}, adminBearerHeaders)
	if upCompResp.StatusCode != http.StatusCreated {
		t.Fatalf("upload complete via Bearer failed: %d %v", upCompResp.StatusCode, upCompBody)
	}
	pngID := upCompBody["data"].(map[string]any)["id"].(string)

	shareResp, shareBody := doJSON(t, noCookieClient, http.MethodPost, ts.URL+"/api/v1/shares", map[string]any{
		"nodeId":     folderID,
		"password":   "SharePass999!",
		"permission": "ALLOW_DOWNLOAD",
	}, adminBearerHeaders)
	if shareResp.StatusCode != http.StatusCreated {
		t.Fatalf("create share failed: %d %v", shareResp.StatusCode, shareBody)
	}
	shareToken := shareBody["data"].(map[string]any)["token"].(string)

	lockedGet, lockedBody := doJSON(t, noCookieClient, http.MethodGet, ts.URL+"/api/v1/public/shares/"+shareToken, nil, nil)
	if lockedGet.StatusCode != http.StatusOK || lockedBody["data"].(map[string]any)["requiresPassword"] != true {
		t.Fatalf("expected requiresPassword=true, got %d %v", lockedGet.StatusCode, lockedBody)
	}
	lockedShare := lockedBody["data"].(map[string]any)["share"].(map[string]any)
	for _, key := range []string{"name", "expiresAt", "maxDownloads", "downloadCount"} {
		if _, exists := lockedShare[key]; exists {
			t.Fatalf("locked share exposes %s", key)
		}
	}
	noGrantPreview, _ := doJSON(t, noCookieClient, http.MethodGet, ts.URL+"/api/v1/public/shares/"+shareToken+"/preview-text?nodeId="+fileID, nil, nil)
	if noGrantPreview.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 SHARE_PASSWORD_REQUIRED without grant, got %d", noGrantPreview.StatusCode)
	}

	unlockResp, unlockBody := doJSON(t, noCookieClient, http.MethodPost, ts.URL+"/api/v1/public/shares/"+shareToken+"/unlock", map[string]string{
		"password": "SharePass999!",
	}, map[string]string{
		"X-Requested-With": "DikaricloudMobile",
		"X-Forwarded-For":  "10.50.0.99",
	})
	if unlockResp.StatusCode != http.StatusOK {
		t.Fatalf("unlock share failed: %d %v", unlockResp.StatusCode, unlockBody)
	}
	unlockData := unlockBody["data"].(map[string]any)
	if unlockData["unlocked"] != true {
		t.Fatalf("expected unlocked=true, got %v", unlockData)
	}
	if _, exposed := unlockData["grant"]; exposed {
		t.Fatal("unlock exposed the share grant in JSON")
	}
	var grant string
	for _, c := range unlockResp.Cookies() {
		if strings.HasPrefix(c.Name, "dikaricloud_sh_") && c.HttpOnly {
			grant = c.Value
		}
	}
	if grant == "" {
		t.Fatal("expected an HttpOnly share cookie")
	}

	grantHeaders := map[string]string{
		"X-Share-Grant": grant,
	}
	unlockedGet, unlockedBody := doJSON(t, noCookieClient, http.MethodGet, ts.URL+"/api/v1/public/shares/"+shareToken, nil, grantHeaders)
	if unlockedGet.StatusCode != http.StatusOK || unlockedBody["data"].(map[string]any)["requiresPassword"] != false {
		t.Fatalf("expected unlocked public share get with X-Share-Grant, got %d %v", unlockedGet.StatusCode, unlockedBody)
	}

	for _, ep := range []string{
		"/preview-text?nodeId=" + fileID,
		"/stream?nodeId=" + pngID,
		"/download?nodeId=" + fileID,
	} {
		req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/public/shares/"+shareToken+ep, nil)
		req.Header.Set("X-Share-Grant", grant)
		r, err := noCookieClient.Do(req)
		if err != nil {
			t.Fatalf("GET %s with X-Share-Grant failed: %v", ep, err)
		}
		_ = r.Body.Close()
		if r.StatusCode != http.StatusOK && r.StatusCode != http.StatusPartialContent {
			t.Fatalf("expected 200/206 on %s with X-Share-Grant, got %d", ep, r.StatusCode)
		}
	}

	// Tampered grant must be rejected (403)
	tamperedResp, _ := doJSON(t, noCookieClient, http.MethodGet, ts.URL+"/api/v1/public/shares/"+shareToken+"/preview-text?nodeId="+fileID, nil, map[string]string{
		"X-Share-Grant": "tampered.grant.value",
	})
	if tamperedResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for tampered X-Share-Grant, got %d", tamperedResp.StatusCode)
	}

	// 6. CORS Preflight includes Authorization and X-Share-Grant
	corsTmp := t.TempDir()
	corsApp, err := server.NewApp(&config.Config{
		AppEnv:               "test",
		Host:                 "127.0.0.1",
		Port:                 0,
		ConfigDir:            filepath.Join(corsTmp, "config"),
		DataDir:              filepath.Join(corsTmp, "data"),
		FrontendDistDir:      filepath.Join(corsTmp, "dist"),
		AppSecret:            "super-secret-test-hmac-key-at-least-32-bytes-long",
		CookieName:           "dikaricloud_session",
		CORSAllowedOrigins:   []string{"http://localhost:8081"},
		SessionTTL:           time.Hour,
		ChunkSizeBytes:       256 * 1024,
		MaxChunkSizeBytes:    1024 * 1024,
		UploadSessionTTL:     time.Hour,
		ThumbnailWorkers:     1,
		InitialAdminUser:     "admin",
		InitialAdminEmail:    "admin@dikaricloud.local",
		InitialAdminPassword: "AdminStrongPass123!",
	})
	if err != nil {
		t.Fatalf("NewApp for CORS test failed: %v", err)
	}
	corsTS := httptest.NewServer(corsApp.Router())
	defer func() {
		corsTS.Close()
		_ = corsApp.Close()
	}()

	optReq, _ := http.NewRequest(http.MethodOptions, corsTS.URL+"/api/v1/auth/me", nil)
	optReq.Header.Set("Origin", "http://localhost:8081")
	optResp, err := noCookieClient.Do(optReq)
	if err != nil {
		t.Fatalf("OPTIONS request failed: %v", err)
	}
	_ = optResp.Body.Close()
	if optResp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 on CORS preflight, got %d", optResp.StatusCode)
	}
	allowHeaders := optResp.Header.Get("Access-Control-Allow-Headers")
	if !strings.Contains(allowHeaders, "Authorization") || !strings.Contains(allowHeaders, "X-Share-Grant") {
		t.Fatalf("expected Access-Control-Allow-Headers to include Authorization and X-Share-Grant, got %q", allowHeaders)
	}
}

func TestCreateTextFileSizeValidation(t *testing.T) {
	app, _ := setupTestApp(t)
	ts := httptest.NewServer(app.Router())
	defer ts.Close()

	client := &http.Client{}
	loginResp, loginBody := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]any{
		"identifier": "admin",
		"password":   "AdminStrongPass123!",
	}, map[string]string{
		"X-Dikaricloud-Client": "sync-desktop",
		"X-Forwarded-For":      "10.60.0.10",
	})
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("admin login failed: %d %v", loginResp.StatusCode, loginBody)
	}
	token, _ := loginBody["data"].(map[string]any)["token"].(string)
	if token == "" {
		t.Fatalf("expected bearer token in login response, got %v", loginBody)
	}
	headers := map[string]string{
		"Authorization":    "Bearer " + token,
		"X-Requested-With": "DikaricloudMobile",
	}

	// 1. Over 5 MiB text content must return 422 VALIDATION_ERROR (T2-A3-03)
	over5M := strings.Repeat("A", 5*1024*1024+1)
	resp422, body422 := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/nodes/files", map[string]any{
		"parentId": nil,
		"name":     "too-big.txt",
		"content":  over5M,
	}, headers)
	if resp422.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for >5 MiB text content, got %d %v", resp422.StatusCode, body422)
	}
	errObj422, _ := body422["error"].(map[string]any)
	if errObj422["code"] != "VALIDATION_ERROR" {
		t.Fatalf("expected error code VALIDATION_ERROR, got %v", body422)
	}

	// 2. Over 6 MiB JSON body must return 400 INVALID_JSON
	over6M := strings.Repeat("B", 6*1024*1024+64)
	resp400, body400 := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/nodes/files", map[string]any{
		"parentId": nil,
		"name":     "way-too-big.txt",
		"content":  over6M,
	}, headers)
	if resp400.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for >6 MiB JSON body, got %d %v", resp400.StatusCode, body400)
	}
	errObj400, _ := body400["error"].(map[string]any)
	if errObj400["code"] != "INVALID_JSON" {
		t.Fatalf("expected error code INVALID_JSON, got %v", body400)
	}
}

func TestTrashPurgeParentPreservesIndependentlyTrashedChildAndQuota(t *testing.T) {
	app, _ := setupTestApp(t)
	ts := httptest.NewServer(app.Router())
	defer ts.Close()

	client := &http.Client{}
	loginResp, loginBody := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]any{
		"identifier": "admin",
		"password":   "AdminStrongPass123!",
	}, map[string]string{
		"X-Dikaricloud-Client": "sync-desktop",
		"X-Forwarded-For":      "10.60.0.11",
	})
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("admin login failed: %d %v", loginResp.StatusCode, loginBody)
	}
	token, _ := loginBody["data"].(map[string]any)["token"].(string)
	headers := map[string]string{
		"Authorization":    "Bearer " + token,
		"X-Requested-With": "DikaricloudMobile",
	}

	// 1. Create FolderA, FolderA/orphan.txt (10B), FolderA/direct.txt (7B), and FolderA/SubB/deep.txt (13B)
	_, folderABody := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/nodes/folders", map[string]any{
		"parentId": nil,
		"name":     "FolderA",
	}, headers)
	folderAID := folderABody["data"].(map[string]any)["id"].(string)

	_, orphanBody := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/nodes/files", map[string]any{
		"parentId": folderAID,
		"name":     "orphan.txt",
		"content":  "0123456789", // 10 bytes
	}, headers)
	orphanID := orphanBody["data"].(map[string]any)["id"].(string)

	_, directBody := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/nodes/files", map[string]any{
		"parentId": folderAID,
		"name":     "direct.txt",
		"content":  "1234567", // 7 bytes
	}, headers)
	_ = directBody

	_, subBBody := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/nodes/folders", map[string]any{
		"parentId": folderAID,
		"name":     "SubB",
	}, headers)
	subBID := subBBody["data"].(map[string]any)["id"].(string)

	_, deepBody := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/nodes/files", map[string]any{
		"parentId": subBID,
		"name":     "deep.txt",
		"content":  "0123456789abc", // 13 bytes
	}, headers)
	_ = deepBody

	// 2. Independently trash orphan.txt and SubB BEFORE trashing FolderA
	for _, id := range []string{orphanID, subBID} {
		trResp, trBody := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/nodes/trash", map[string]any{
			"nodeIds": []string{id},
		}, headers)
		if trResp.StatusCode != http.StatusOK {
			t.Fatalf("trash %s failed: %d %v", id, trResp.StatusCode, trBody)
		}
	}
	trFolderResp, trFolderBody := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/nodes/trash", map[string]any{
		"nodeIds": []string{folderAID},
	}, headers)
	if trFolderResp.StatusCode != http.StatusOK {
		t.Fatalf("trash FolderA failed: %d %v", trFolderResp.StatusCode, trFolderBody)
	}

	// 3. List trash: FolderA must only count direct.txt (7B), not orphan.txt (10B) or SubB/deep.txt (13B)
	listResp, listBody := doJSON(t, client, http.MethodGet, ts.URL+"/api/v1/trash", nil, headers)
	if listResp.StatusCode != http.StatusOK {
		t.Fatalf("list trash failed: %d %v", listResp.StatusCode, listBody)
	}
	trashSizes := map[string]int64{}
	for _, raw := range listBody["data"].([]any) {
		it := raw.(map[string]any)
		trashSizes[it["id"].(string)] = int64(it["sizeBytes"].(float64))
	}
	if trashSizes[folderAID] != 7 || trashSizes[orphanID] != 10 || trashSizes[subBID] != 13 {
		t.Fatalf("unexpected trash sizes: got %v, want FolderA=7, orphan=10, SubB=13", trashSizes)
	}

	// 4. Permanently delete FolderA -> freedBytes must be 7, orphan & SubB stay in Trash, usedBytes must be 23
	delResp, delBody := doJSON(t, client, http.MethodDelete, ts.URL+"/api/v1/trash?ids="+folderAID, nil, headers)
	if delResp.StatusCode != http.StatusOK {
		t.Fatalf("delete FolderA failed: %d %v", delResp.StatusCode, delBody)
	}
	delData := delBody["data"].(map[string]any)
	if int64(delData["freedBytes"].(float64)) != 7 {
		t.Fatalf("expected freedBytes=7, got %v", delData)
	}

	_, meBody1 := doJSON(t, client, http.MethodGet, ts.URL+"/api/v1/auth/me", nil, headers)
	usedBytes1 := int64(meBody1["data"].(map[string]any)["user"].(map[string]any)["usedBytes"].(float64))
	if usedBytes1 != 23 {
		t.Fatalf("expected usedBytes=23 after purging FolderA, got %d", usedBytes1)
	}

	// 5. Restore orphan.txt -> falls back to root, remains in Drive, usedBytes still 23
	restResp1, restBody1 := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/trash/restore", map[string]any{
		"nodeIds": []string{orphanID},
	}, headers)
	if restResp1.StatusCode != http.StatusOK {
		t.Fatalf("restore orphan.txt failed: %d %v", restResp1.StatusCode, restBody1)
	}
	restOrphan := restBody1["data"].([]any)[0].(map[string]any)
	if restOrphan["parentId"] != nil || restOrphan["relPath"] != "orphan.txt" {
		t.Fatalf("expected orphan.txt restored to root, got %v", restOrphan)
	}

	// 6. Restore SubB -> falls back to root with deep.txt intact, usedBytes still 23, trash empty
	restResp2, restBody2 := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/trash/restore", map[string]any{
		"nodeIds": []string{subBID},
	}, headers)
	if restResp2.StatusCode != http.StatusOK {
		t.Fatalf("restore SubB failed: %d %v", restResp2.StatusCode, restBody2)
	}
	_, subListBody := doJSON(t, client, http.MethodGet, ts.URL+"/api/v1/nodes?parentId="+subBID, nil, headers)
	subItems := subListBody["data"].(map[string]any)["items"].([]any)
	if len(subItems) != 1 || subItems[0].(map[string]any)["name"] != "deep.txt" {
		t.Fatalf("expected deep.txt restored inside SubB, got %v", subItems)
	}

	_, meBody2 := doJSON(t, client, http.MethodGet, ts.URL+"/api/v1/auth/me", nil, headers)
	usedBytes2 := int64(meBody2["data"].(map[string]any)["user"].(map[string]any)["usedBytes"].(float64))
	if usedBytes2 != 23 {
		t.Fatalf("expected usedBytes=23 after restoring orphan.txt and SubB, got %d", usedBytes2)
	}
}

func TestTrashRestoreParentPreservesIndependentlyTrashedChildren(t *testing.T) {
	app, _ := setupTestApp(t)
	ts := httptest.NewServer(app.Router())
	defer ts.Close()

	client := &http.Client{}
	loginResp, loginBody := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]any{
		"identifier": "admin",
		"password":   "AdminStrongPass123!",
	}, map[string]string{
		"X-Dikaricloud-Client": "sync-desktop",
		"X-Forwarded-For":      "10.60.0.12",
	})
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("admin login failed: %d %v", loginResp.StatusCode, loginBody)
	}
	token, _ := loginBody["data"].(map[string]any)["token"].(string)
	headers := map[string]string{
		"Authorization":    "Bearer " + token,
		"X-Requested-With": "DikaricloudMobile",
	}

	_, folderResp := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/nodes/folders", map[string]any{
		"parentId": nil,
		"name":     "ParentDir",
	}, headers)
	parentID := folderResp["data"].(map[string]any)["id"].(string)

	_, keepFile := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/nodes/files", map[string]any{
		"parentId": parentID,
		"name":     "stay-in-parent.txt",
		"content":  "hello",
	}, headers)
	_ = keepFile

	_, orphanFile := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/nodes/files", map[string]any{
		"parentId": parentID,
		"name":     "trashed-earlier.txt",
		"content":  "world!",
	}, headers)
	orphanID := orphanFile["data"].(map[string]any)["id"].(string)

	// Trash child first, then parent
	_, _ = doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/nodes/trash", map[string]any{
		"nodeIds": []string{orphanID},
	}, headers)
	_, _ = doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/nodes/trash", map[string]any{
		"nodeIds": []string{parentID},
	}, headers)

	// Restore ParentDir -> stay-in-parent.txt restores inside ParentDir, trashed-earlier.txt remains in Trash
	restResp, restBody := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/trash/restore", map[string]any{
		"nodeIds": []string{parentID},
	}, headers)
	if restResp.StatusCode != http.StatusOK {
		t.Fatalf("restore ParentDir failed: %d %v", restResp.StatusCode, restBody)
	}

	_, activeList := doJSON(t, client, http.MethodGet, ts.URL+"/api/v1/nodes?parentId="+parentID, nil, headers)
	items := activeList["data"].(map[string]any)["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["name"] != "stay-in-parent.txt" {
		t.Fatalf("expected only stay-in-parent.txt restored in ParentDir, got %v", items)
	}

	_, trashList := doJSON(t, client, http.MethodGet, ts.URL+"/api/v1/trash", nil, headers)
	trashItems := trashList["data"].([]any)
	if len(trashItems) != 1 || trashItems[0].(map[string]any)["id"] != orphanID {
		t.Fatalf("expected trashed-earlier.txt to remain in Trash, got %v", trashItems)
	}
}

func TestPublicShareFolderIDNotAFolderReturns422(t *testing.T) {
	app, _ := setupTestApp(t)
	ts := httptest.NewServer(app.Router())
	defer ts.Close()

	client := &http.Client{}
	loginResp, loginBody := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]any{
		"identifier": "admin",
		"password":   "AdminStrongPass123!",
	}, map[string]string{
		"X-Dikaricloud-Client": "sync-desktop",
		"X-Forwarded-For":      "10.60.0.13",
	})
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("admin login failed: %d %v", loginResp.StatusCode, loginBody)
	}
	token, _ := loginBody["data"].(map[string]any)["token"].(string)
	headers := map[string]string{
		"Authorization":    "Bearer " + token,
		"X-Requested-With": "DikaricloudMobile",
	}

	_, folderResp := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/nodes/folders", map[string]any{
		"parentId": nil,
		"name":     "SharedRoot",
	}, headers)
	folderID := folderResp["data"].(map[string]any)["id"].(string)

	_, fileResp := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/nodes/files", map[string]any{
		"parentId": folderID,
		"name":     "inside.txt",
		"content":  "hello",
	}, headers)
	fileID := fileResp["data"].(map[string]any)["id"].(string)

	shareResp, shareBody := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/shares", map[string]any{
		"nodeId":     folderID,
		"permission": "ALLOW_DOWNLOAD",
	}, headers)
	if shareResp.StatusCode != http.StatusCreated {
		t.Fatalf("create share failed: %d %v", shareResp.StatusCode, shareBody)
	}
	shareToken := shareBody["data"].(map[string]any)["token"].(string)

	guestClient := &http.Client{}
	resp, body := doJSON(t, guestClient, http.MethodGet, ts.URL+"/api/v1/public/shares/"+shareToken+"?folderId="+fileID, nil, nil)
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 VALIDATION_ERROR for file folderId, got %d %v", resp.StatusCode, body)
	}
	errMap, _ := body["error"].(map[string]any)
	if errMap["code"] != "VALIDATION_ERROR" {
		t.Fatalf("expected error.code=VALIDATION_ERROR, got %v", body)
	}
}
