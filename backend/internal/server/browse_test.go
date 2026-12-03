package server_test

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"dikaricloud/backend/internal/storage"
)

func TestDriveAndFolderPickerPagination(t *testing.T) {
	app, ts := setupTestApp(t)
	client := newClient(t)
	_, login := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/auth/login",
		map[string]string{"identifier": "admin", "password": "AdminStrongPass123!"}, nil)
	ownerID := login["data"].(map[string]any)["user"].(map[string]any)["id"]
	// Use matching sort keys on every folder, as happens with size sorting.
	_, err := app.DB.Exec(`
		WITH RECURSIVE nums(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM nums WHERE i < 305)
		INSERT INTO nodes(id, user_id, parent_id, name, type, rel_path, created_at, updated_at)
		SELECT printf('f%03d',i), ?, NULL, printf('Folder %03d',i), 'FOLDER', printf('Folder %03d',i), '', '' FROM nums`, ownerID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = app.DB.Exec(`INSERT INTO nodes(id, user_id, parent_id, name, type, rel_path, created_at, updated_at)
		VALUES ('nested', ?, 'f001', 'Inner', 'FOLDER', 'Folder 001/Inner', '', '')`, ownerID)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, page := range []string{"1", "2", "3", "4"} {
		resp, body := doJSON(t, client, http.MethodGet, ts.URL+"/api/v1/nodes?type=folder&scope=children&sortBy=size&pageSize=100&page="+page, nil, nil)
		if resp.StatusCode != http.StatusOK || body["meta"].(map[string]any)["totalItems"] != float64(305) {
			t.Fatalf("wrong root folder list on page %s", page)
		}
		for _, item := range body["data"].(map[string]any)["items"].([]any) {
			id := item.(map[string]any)["id"].(string)
			if id == "nested" || seen[id] {
				t.Fatalf("unexpected folder %s on page %s", id, page)
			}
			seen[id] = true
		}
	}
	if len(seen) != 305 {
		t.Fatalf("only %d direct children returned", len(seen))
	}
}

func TestFolderCoverSelection(t *testing.T) {
	app, ts := setupTestApp(t)
	client := newClient(t)
	_, login := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/auth/login",
		map[string]string{"identifier": "admin", "password": "AdminStrongPass123!"}, nil)
	ownerID := login["data"].(map[string]any)["user"].(map[string]any)["id"]

	seed := `
		INSERT INTO nodes(id, user_id, parent_id, name, type, rel_path, mime_type, extension, thumb_status, created_at, updated_at) VALUES
		('f-empty', ?, NULL, '01 Empty', 'FOLDER', '01 Empty', '', '', 'NONE', '', ''),
		('f-video', ?, NULL, '02 Video', 'FOLDER', '02 Video', '', '', 'NONE', '', ''),
		('v-txt',   ?, 'f-video', 'a.txt', 'FILE', '02 Video/a.txt', 'text/plain', '.txt', 'NONE', '', ''),
		('v-mp4',   ?, 'f-video', 'clip.mp4', 'FILE', '02 Video/clip.mp4', 'video/mp4', '.mp4', 'NONE', '', ''),
		('f-svg',   ?, NULL, '03 SvgVideo', 'FOLDER', '03 SvgVideo', '', '', 'NONE', '', ''),
		('s-svg',   ?, 'f-svg', 'a.svg', 'FILE', '03 SvgVideo/a.svg', 'image/svg+xml', '.svg', 'NONE', '', ''),
		('s-mp4',   ?, 'f-svg', 'b.mp4', 'FILE', '03 SvgVideo/b.mp4', 'video/mp4', '.mp4', 'NONE', '', ''),
		('f-nest',  ?, NULL, '04 Nested', 'FOLDER', '04 Nested', '', '', 'NONE', '', ''),
		('n-sub',   ?, 'f-nest', 'Sub', 'FOLDER', '04 Nested/Sub', '', '', 'NONE', '', ''),
		('n-jpg',   ?, 'n-sub', 'photo.jpg', 'FILE', '04 Nested/Sub/photo.jpg', 'image/jpeg', '.jpg', 'NONE', '', ''),
		('f-doc',   ?, NULL, '05 Docs', 'FOLDER', '05 Docs', '', '', 'NONE', '', ''),
		('d-txt',   ?, 'f-doc', 'notes.txt', 'FILE', '05 Docs/notes.txt', 'text/plain', '.txt', 'NONE', '', '')`
	if _, err := app.DB.Exec(seed, ownerID, ownerID, ownerID, ownerID, ownerID, ownerID, ownerID, ownerID, ownerID, ownerID, ownerID, ownerID); err != nil {
		t.Fatal(err)
	}

	resp, body := doJSON(t, client, http.MethodGet, ts.URL+"/api/v1/nodes?scope=children&sortBy=name&sortOrder=asc", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status %d", resp.StatusCode)
	}
	byID := map[string]map[string]any{}
	for _, raw := range body["data"].(map[string]any)["items"].([]any) {
		it := raw.(map[string]any)
		byID[it["id"].(string)] = it
	}

	if _, has := byID["f-empty"]["folderCover"]; has {
		t.Fatalf("expected empty folder to omit folderCover, got %v", byID["f-empty"]["folderCover"])
	}

	checkCover := func(folderID, wantID, wantMime string, wantStream, wantReady bool) {
		t.Helper()
		raw, ok := byID[folderID]["folderCover"]
		if !ok || raw == nil {
			t.Fatalf("%s: missing folderCover", folderID)
		}
		c := raw.(map[string]any)
		if c["id"] != wantID || c["mimeType"] != wantMime || c["isSafeStream"] == true != wantStream || c["ready"] == true != wantReady {
			t.Fatalf("%s: got %#v, want id=%s mime=%s stream=%v ready=%v", folderID, c, wantID, wantMime, wantStream, wantReady)
		}
	}

	checkCover("f-video", "v-mp4", "video/mp4", true, false)
	checkCover("f-svg", "s-mp4", "video/mp4", true, false)
	checkCover("f-nest", "n-jpg", "image/jpeg", true, false)
	checkCover("f-doc", "d-txt", "text/plain", false, false)
}

func TestTrashAndShareVisualPreviews(t *testing.T) {
	app, ts := setupTestApp(t)
	admin := newClient(t)
	_, login := doJSON(t, admin, http.MethodPost, ts.URL+"/api/v1/auth/login",
		map[string]string{"identifier": "admin", "password": "AdminStrongPass123!"}, nil)
	adminID := login["data"].(map[string]any)["user"].(map[string]any)["id"].(string)

	// Create second user (bob) for access isolation checks & shared-with-me test.
	resp, _ := doJSON(t, admin, http.MethodPost, ts.URL+"/api/v1/admin/users", map[string]any{
		"username": "bob", "email": "bob@drive.local", "displayName": "Bob",
		"password": "BobStrongPass123!", "role": "USER",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create bob failed: %d", resp.StatusCode)
	}
	bob := newClient(t)
	doJSON(t, bob, http.MethodPost, ts.URL+"/api/v1/auth/login",
		map[string]string{"identifier": "bob", "password": "BobStrongPass123!"}, nil)

	// 1. Seed Trash: root text file + folder containing clip.mp4 and bad.svg.
	_, txtBody := doJSON(t, admin, http.MethodPost, ts.URL+"/api/v1/nodes/files",
		map[string]any{"parentId": nil, "name": "readme.txt", "content": "hello trash excerpt"}, nil)
	txtID := txtBody["data"].(map[string]any)["id"].(string)

	_, tfBody := doJSON(t, admin, http.MethodPost, ts.URL+"/api/v1/nodes/folders",
		map[string]any{"parentId": nil, "name": "TrashMedia"}, nil)
	tfID := tfBody["data"].(map[string]any)["id"].(string)

	_, svgBody := doJSON(t, admin, http.MethodPost, ts.URL+"/api/v1/nodes/files",
		map[string]any{"parentId": tfID, "name": "bad.svg", "content": "<svg></svg>"}, nil)
	svgID := svgBody["data"].(map[string]any)["id"].(string)

	mp4Path, err := storage.ResolveUserFile(app.Cfg.DataDir, adminID, "TrashMedia/clip.mp4")
	if err != nil {
		t.Fatal(err)
	}
	mp4Bytes := []byte("\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isomiso2mp41")
	if err := os.WriteFile(mp4Path, mp4Bytes, 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := app.DB.Exec(`
		INSERT INTO nodes(id, user_id, parent_id, name, type, rel_path, size_bytes, mime_type, extension, thumb_status, created_at, updated_at)
		VALUES ('trash-mp4', ?, ?, 'clip.mp4', 'FILE', 'TrashMedia/clip.mp4', ?, 'video/mp4', '.mp4', 'NONE', '', '')`,
		adminID, tfID, len(mp4Bytes)); err != nil {
		t.Fatal(err)
	}

	resp, _ = doJSON(t, admin, http.MethodPost, ts.URL+"/api/v1/nodes/trash",
		map[string]any{"nodeIds": []string{txtID, tfID}}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("trash move failed: %d", resp.StatusCode)
	}

	resp, trashBody := doJSON(t, admin, http.MethodGet, ts.URL+"/api/v1/trash", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("trash list failed: %d", resp.StatusCode)
	}
	trashByID := map[string]map[string]any{}
	for _, raw := range trashBody["data"].([]any) {
		it := raw.(map[string]any)
		trashByID[it["id"].(string)] = it
	}
	if trashByID[txtID]["isTextPreviewable"] != true {
		t.Fatalf("expected readme.txt isTextPreviewable=true, got %#v", trashByID[txtID])
	}
	tCover, ok := trashByID[tfID]["folderCover"].(map[string]any)
	if !ok || tCover["id"] != "trash-mp4" || tCover["isSafeStream"] != true {
		t.Fatalf("expected TrashMedia folderCover to pick trash-mp4, got %#v", trashByID[tfID]["folderCover"])
	}

	if r, err := admin.Get(ts.URL + "/api/v1/trash/" + txtID + "/preview-text?excerpt=1"); err != nil || r.StatusCode != http.StatusOK {
		t.Fatalf("trash excerpt failed: %v %v", r, err)
	} else {
		r.Body.Close()
	}
	if r, err := admin.Get(ts.URL + "/api/v1/trash/trash-mp4/stream"); err != nil || r.StatusCode != http.StatusOK {
		t.Fatalf("trash child stream failed: %v %v", r, err)
	} else {
		r.Body.Close()
	}
	if r, err := admin.Get(ts.URL + "/api/v1/trash/" + svgID + "/stream"); err != nil || r.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for trashed svg stream, got %v %v", r, err)
	} else {
		r.Body.Close()
	}
	if r, err := bob.Get(ts.URL + "/api/v1/trash/trash-mp4/stream"); err != nil || r.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for other user trashed stream, got %v %v", r, err)
	} else {
		r.Body.Close()
	}

	if err := os.MkdirAll(filepath.Join(app.Cfg.ThumbsDir(), "trash-mp4"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(app.Cfg.ThumbsDir(), "trash-mp4", ".jpg"), []byte("\xff\xd8\xff\xe0thumb"), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := app.DB.Exec(`UPDATE nodes SET thumb_status = 'READY' WHERE id = 'trash-mp4'`); err != nil {
		t.Fatal(err)
	}
	if r, err := admin.Get(ts.URL + "/api/v1/trash/trash-mp4/thumbnail"); err != nil || r.StatusCode != http.StatusOK || r.Header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("expected 200 image/jpeg for trashed thumbnail, got %v %v", r, err)
	} else {
		r.Body.Close()
	}

	// 2. Active folder + files for Public Shares & Shared-With-Me visual metadata.
	_, actFolder := doJSON(t, admin, http.MethodPost, ts.URL+"/api/v1/nodes/folders",
		map[string]any{"parentId": nil, "name": "Album"}, nil)
	actFolderID := actFolder["data"].(map[string]any)["id"].(string)
	_, actSub := doJSON(t, admin, http.MethodPost, ts.URL+"/api/v1/nodes/folders",
		map[string]any{"parentId": actFolderID, "name": "Nested"}, nil)
	actSubID := actSub["data"].(map[string]any)["id"].(string)

	_, actNote := doJSON(t, admin, http.MethodPost, ts.URL+"/api/v1/nodes/files",
		map[string]any{"parentId": actSubID, "name": "catatan.md", "content": "# Judul bersama"}, nil)
	actNoteID := actNote["data"].(map[string]any)["id"].(string)

	actMp4Path, err := storage.ResolveUserFile(app.Cfg.DataDir, adminID, "Album/clip2.mp4")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(actMp4Path, mp4Bytes, 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := app.DB.Exec(`
		INSERT INTO nodes(id, user_id, parent_id, name, type, rel_path, size_bytes, mime_type, extension, thumb_status, created_at, updated_at)
		VALUES ('act-mp4', ?, ?, 'clip2.mp4', 'FILE', 'Album/clip2.mp4', ?, 'video/mp4', '.mp4', 'NONE', '', '')`,
		adminID, actFolderID, len(mp4Bytes)); err != nil {
		t.Fatal(err)
	}

	doJSON(t, admin, http.MethodPost, ts.URL+"/api/v1/shares",
		map[string]any{"nodeId": actFolderID, "permission": "ALLOW_DOWNLOAD"}, nil)
	doJSON(t, admin, http.MethodPost, ts.URL+"/api/v1/shares",
		map[string]any{"nodeId": "act-mp4", "permission": "VIEW_ONLY"}, nil)

	resp, sharesBody := doJSON(t, admin, http.MethodGet, ts.URL+"/api/v1/shares", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list shares failed: %d", resp.StatusCode)
	}
	sharesByNode := map[string]map[string]any{}
	for _, raw := range sharesBody["data"].([]any) {
		it := raw.(map[string]any)
		sharesByNode[it["nodeId"].(string)] = it
	}
	if sharesByNode["act-mp4"]["mimeType"] != "video/mp4" || sharesByNode["act-mp4"]["isSafeStream"] != true {
		t.Fatalf("expected public share file metadata, got %#v", sharesByNode["act-mp4"])
	}
	if sc, ok := sharesByNode[actFolderID]["folderCover"].(map[string]any); !ok || sc["id"] != "act-mp4" || sc["isSafeStream"] != true {
		t.Fatalf("expected public share folderCover, got %#v", sharesByNode[actFolderID]["folderCover"])
	}

	// Internal Share to bob + browse + excerpt.
	_, intShare := doJSON(t, admin, http.MethodPost, ts.URL+"/api/v1/shares/internal",
		map[string]any{"nodeId": actFolderID, "recipientUsername": "bob", "isFamilyWide": false, "permission": "VIEWER"}, nil)
	shareID := intShare["data"].(map[string]any)["id"].(string)

	resp, swmBody := doJSON(t, bob, http.MethodGet, ts.URL+"/api/v1/shared-with-me", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("shared-with-me list failed: %d", resp.StatusCode)
	}
	swmList := swmBody["data"].([]any)
	swmNode := swmList[0].(map[string]any)["node"].(map[string]any)
	if sc, ok := swmNode["folderCover"].(map[string]any); !ok || sc["id"] != "act-mp4" {
		t.Fatalf("expected shared-with-me root folderCover act-mp4, got %#v", swmNode["folderCover"])
	}

	resp, brBody := doJSON(t, bob, http.MethodGet, ts.URL+"/api/v1/shared-with-me/"+shareID+"/browse", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("shared-with-me browse failed: %d", resp.StatusCode)
	}
	for _, raw := range brBody["data"].(map[string]any)["items"].([]any) {
		it := raw.(map[string]any)
		if it["id"] == actSubID {
			if c, ok := it["folderCover"].(map[string]any); !ok || c["id"] != actNoteID {
				t.Fatalf("expected nested folderCover %s, got %#v", actNoteID, it["folderCover"])
			}
		}
	}
	if r, err := bob.Get(ts.URL + "/api/v1/shared-with-me/" + shareID + "/preview-text?nodeId=" + actNoteID + "&excerpt=1"); err != nil || r.StatusCode != http.StatusOK {
		t.Fatalf("shared-with-me excerpt failed: %v %v", r, err)
	} else {
		r.Body.Close()
	}
}
