package server_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

type batchItem struct {
	ID        string `json:"id"`
	Path      string `json:"relativePath"`
	Size      int    `json:"size"`
	Directory bool   `json:"directory,omitempty"`
	data      string
}

type batchReply struct {
	ID     string `json:"id"`
	NodeID string `json:"nodeId"`
	Error  string `json:"error"`
}

func postBatch(client *http.Client, url string, parentID *string, files []batchItem) (int, []batchReply, error) {
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	manifest, err := json.Marshal(map[string]any{"parentId": parentID, "files": files})
	if err != nil {
		return 0, nil, err
	}
	if err := writer.WriteField("manifest", string(manifest)); err != nil {
		return 0, nil, err
	}
	for _, file := range files {
		part, err := writer.CreateFormFile("file", "blob")
		if err != nil {
			return 0, nil, err
		}
		if _, err := io.WriteString(part, file.data); err != nil {
			return 0, nil, err
		}
	}
	if err := writer.Close(); err != nil {
		return 0, nil, err
	}
	req, err := http.NewRequest(http.MethodPost, url+"/api/v1/uploads/batch", &buf)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	var body struct {
		Data struct {
			Results []batchReply `json:"results"`
		} `json:"data"`
	}
	err = json.NewDecoder(resp.Body).Decode(&body)
	return resp.StatusCode, body.Data.Results, err
}

func TestFolderBatchRetryBoundariesAndIsolation(t *testing.T) {
	app, ts := setupTestApp(t)
	client := newClient(t)
	doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]string{"identifier": "admin", "password": "AdminStrongPass123!"}, nil)
	var userID string
	if err := app.DB.QueryRow("SELECT id FROM users WHERE username='admin'").Scan(&userID); err != nil {
		t.Fatal(err)
	}
	if _, err := app.DB.Exec("UPDATE users SET quota_bytes=20 WHERE id=?", userID); err != nil {
		t.Fatal(err)
	}
	post := func(files []batchItem, want int) []batchReply {
		t.Helper()
		code, result, err := postBatch(client, ts.URL, nil, files)
		if err != nil || code != want {
			t.Fatalf("batch HTTP %d, want %d, error %v", code, want, err)
		}
		return result
	}
	input := []batchItem{
		{ID: "dir", Path: "project/empty/sub", Directory: true},
		{ID: "f1", Path: "project/src/a.txt", Size: 1, data: "a"},
		{ID: "f2", Path: "project/src/a.txt", Size: 1, data: "b"},
		{ID: "f3", Path: "project/zero"},
		{ID: "invalid", Path: "project/../invalid"},
		{ID: "full", Path: "project/too-big", Size: 20, data: "12345678901234567890"},
		{ID: "blocked", Path: "project/zero/file.txt", Size: 1, data: "x"},
	}
	result := post(input, http.StatusOK)
	if len(result) != len(input) {
		t.Fatalf("unexpected results %+v", result)
	}
	for i, r := range result {
		if r.ID != input[i].ID || (r.Error == "") != (i < 4) || (r.NodeID != "") != (i < 4) {
			t.Fatalf("entry %d: %+v", i, r)
		}
	}
	more := post(input, http.StatusOK)
	for i := range result {
		if more[i] != result[i] {
			t.Fatalf("unstable replay: %v / %v", more, result)
		}
	}
	mismatch := post([]batchItem{{ID: "f1", Path: "project/src/a.txt", Size: 1, data: "x"}}, http.StatusOK)
	if len(mismatch) != 1 || mismatch[0].Error == "" {
		t.Fatalf("reused token accepted: %v", mismatch)
	}

	assertState := func(wantUsed, wantFiles int) {
		t.Helper()
		var used, files int
		if err := app.DB.QueryRow("SELECT used_bytes FROM users WHERE id=?", userID).Scan(&used); err != nil {
			t.Fatal(err)
		}
		if err := app.DB.QueryRow("SELECT COUNT(*) FROM nodes WHERE user_id=? AND type='FILE'", userID).Scan(&files); err != nil {
			t.Fatal(err)
		}
		if used != wantUsed || files != wantFiles {
			t.Fatalf("used %d files %d, want used %d files %d", used, files, wantUsed, wantFiles)
		}
		staged, err := os.ReadDir(app.Cfg.UploadsDir())
		if err != nil || len(staged) != 0 {
			t.Fatalf("staging was not cleaned: %v, %v", staged, err)
		}
	}
	assertState(2, 3)
	userRoot := filepath.Join(app.Cfg.DataDir, "users", userID, "files")
	for rel, want := range map[string]string{"project/src/a.txt": "a", "project/src/a (1).txt": "b", "project/zero": ""} {
		got, err := os.ReadFile(filepath.Join(userRoot, rel))
		if string(got) != want || err != nil {
			t.Fatalf("content %s = %q, error %v", rel, got, err)
		}
	}
	if info, err := os.Stat(filepath.Join(userRoot, "project/empty/sub")); err != nil || !info.IsDir() {
		t.Fatalf("empty directory lost: %v", err)
	}
	post([]batchItem{{ID: "f4", Path: "first", Size: 1, data: "x"}, {ID: "f5", Path: "short", Size: 2, data: "x"}}, http.StatusBadRequest)
	tooMany := make([]batchItem, 65)
	for i := range tooMany {
		tooMany[i] = batchItem{ID: fmt.Sprintf("n%d", i), Path: fmt.Sprint(i)}
	}
	post(tooMany, http.StatusRequestEntityTooLarge)
	post([]batchItem{{ID: "large", Path: "large", Size: 2<<20 + 1}}, http.StatusRequestEntityTooLarge)
	for i := range tooMany[:5] {
		tooMany[i].Size = 2 << 20
	}
	post(tooMany[:5], http.StatusRequestEntityTooLarge)
	assertState(2, 3)
	r, body := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/admin/users", map[string]any{"username": "guest", "email": "guest@drive.local", "displayName": "Guest", "password": "GuestStrong12345!", "role": "USER"}, nil)
	if r.StatusCode != http.StatusCreated {
		t.Fatalf("create guest: %v", body)
	}
	guest := newClient(t)
	doJSON(t, guest, http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]string{"identifier": "guest", "password": "GuestStrong12345!"}, nil)
	code, _, err := postBatch(guest, ts.URL, &result[0].NodeID, []batchItem{{ID: "foreign", Path: "test"}})
	if err != nil || code != http.StatusNotFound {
		t.Fatalf("foreign parent: %d, %v", code, err)
	}
	assertState(2, 3)
}

func TestConcurrentFolderBatchAndChunkRetry(t *testing.T) {
	app, ts := setupTestApp(t)
	client := newClient(t)
	doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]string{"identifier": "admin", "password": "AdminStrongPass123!"}, nil)
	if _, err := app.DB.Exec("UPDATE users SET quota_bytes=9 WHERE username='admin'"); err != nil {
		t.Fatal(err)
	}
	init, body := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/uploads/init", map[string]any{"fileName": "a.txt", "totalSize": 4}, nil)
	if init.StatusCode != http.StatusCreated {
		t.Fatalf("init: %v", body)
	}
	sess := body["data"].(map[string]any)["uploadId"].(string)
	var wg sync.WaitGroup
	type returned struct {
		code  int
		items []batchReply
		err   error
	}
	replies := make(chan returned, 3)
	for _, token := range []string{"a", "a", "b"} {
		wg.Add(1)
		go func(token string) {
			defer wg.Done()
			code, res, err := postBatch(client, ts.URL, nil, []batchItem{{ID: token, Path: "docs/file.txt", Size: 5, data: "hello"}})
			replies <- returned{code, res, err}
		}(token)
	}
	wg.Wait()
	close(replies)
	ids := map[string]bool{}
	for reply := range replies {
		if reply.err != nil || reply.code != http.StatusOK || len(reply.items) != 1 {
			t.Fatalf("concurrent batch: %+v", reply)
		}
		if id := reply.items[0].NodeID; id != "" {
			ids[id] = true
		}
	}
	if len(ids) != 1 {
		t.Fatalf("expected one file within reserved quota: %v", ids)
	}
	req, err := http.NewRequest(http.MethodPut, ts.URL+"/api/v1/uploads/"+sess+"/chunks/0", bytes.NewBufferString("test"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chunk: %d", resp.StatusCode)
	}
	var nodeID string
	for range 2 {
		r, body := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/uploads/"+sess+"/complete", nil, nil)
		if r.StatusCode != http.StatusCreated {
			t.Fatalf("complete: %d %v", r.StatusCode, body)
		}
		got := body["data"].(map[string]any)["id"].(string)
		if nodeID != "" && got != nodeID {
			t.Fatalf("unstable chunk replay %s / %s", got, nodeID)
		}
		nodeID = got
	}
	var used, count int
	if err := app.DB.QueryRow("SELECT used_bytes,(SELECT COUNT(*) FROM nodes WHERE type='FILE') FROM users WHERE username='admin'").Scan(&used, &count); err != nil {
		t.Fatal(err)
	}
	if used != 9 || count != 2 {
		t.Fatalf("used %d, files %d", used, count)
	}
}

func TestFolderBatchRollsBackFilesystemAndReceipts(t *testing.T) {
	app, ts := setupTestApp(t)
	client := newClient(t)
	doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]string{"identifier": "admin", "password": "AdminStrongPass123!"}, nil)
	_, err := app.DB.Exec(`CREATE TRIGGER reject_last_upload BEFORE INSERT ON upload_receipts
		WHEN NEW.request_key='batch-last' BEGIN SELECT RAISE(ABORT, 'test rollback'); END`)
	if err != nil {
		t.Fatal(err)
	}
	group := []batchItem{{ID: "first", Path: "rollback/nested/a", Size: 1, data: "a"}, {ID: "last", Path: "rollback/nested/b", Size: 1, data: "b"}}
	code, _, err := postBatch(client, ts.URL, nil, group)
	if err != nil || code != http.StatusInternalServerError {
		t.Fatalf("expected database failure, got %d, %v", code, err)
	}
	var owner string
	var used, nodes, receipts int
	if err := app.DB.QueryRow(`SELECT id,used_bytes,(SELECT COUNT(*) FROM nodes),(SELECT COUNT(*) FROM upload_receipts)
		FROM users WHERE username='admin'`).Scan(&owner, &used, &nodes, &receipts); err != nil {
		t.Fatal(err)
	}
	if used != 0 || nodes != 0 || receipts != 0 {
		t.Fatalf("rollback left charges/nodes/receipts: %d/%d/%d", used, nodes, receipts)
	}
	if _, err := os.Stat(filepath.Join(app.Cfg.DataDir, "users", owner, "files", "rollback")); !os.IsNotExist(err) {
		t.Fatalf("unexpected directory after rollback: %v", err)
	}
	if files, err := os.ReadDir(app.Cfg.UploadsDir()); err != nil || len(files) != 0 {
		t.Fatalf("unexpected staging files after rollback: %v %v", files, err)
	}
	if _, err := app.DB.Exec("DROP TRIGGER reject_last_upload"); err != nil {
		t.Fatal(err)
	}
	code, items, err := postBatch(client, ts.URL, nil, group)
	if code != http.StatusOK || err != nil || len(items) != 2 || items[0].NodeID == "" || items[1].NodeID == "" {
		t.Fatalf("retry after rollback: %d %v %v", code, items, err)
	}
}

func TestFolderBatchSharesHierarchyWithChunkedUpload(t *testing.T) {
	app, ts := setupTestApp(t)
	client := newClient(t)
	doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]string{"identifier": "admin", "password": "AdminStrongPass123!"}, nil)
	start, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		<-start
		init, body := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/uploads/init", map[string]any{"fileName": "empty.txt", "relativePath": "project/src/empty.txt", "totalSize": 0}, nil)
		if init.StatusCode != http.StatusCreated {
			t.Errorf("init: %d %v", init.StatusCode, body)
			return
		}
		sess := body["data"].(map[string]any)["uploadId"].(string)
		resp, body := doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/uploads/"+sess+"/complete", nil, nil)
		if resp.StatusCode != http.StatusCreated {
			t.Errorf("complete: %d %v", resp.StatusCode, body)
		}
	}()
	close(start)
	code, res, err := postBatch(client, ts.URL, nil, []batchItem{{ID: "nested", Path: "project/src/other.txt", Size: 2, data: "ok"}})
	<-done
	if err != nil || code != http.StatusOK || len(res) != 1 || res[0].Error != "" {
		t.Fatalf("batch: %d %v %v", code, res, err)
	}
	var folderCount, fileCount int
	if err := app.DB.QueryRow("SELECT COUNT(DISTINCT parent_id),COUNT(*) FROM nodes WHERE type='FILE'").Scan(&folderCount, &fileCount); err != nil {
		t.Fatal(err)
	}
	if folderCount != 1 || fileCount != 2 {
		t.Fatalf("expected 2 files sharing one parent, found %d parent(s), %d files", folderCount, fileCount)
	}
}
