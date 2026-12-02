package server_test

import (
	"io"
	"net/http"
	"os"
	"testing"
)

func TestPCClientDownload(t *testing.T) {
	t.Chdir(t.TempDir())
	_, ts := setupTestApp(t)
	client := newClient(t)
	url := ts.URL + "/api/v1/devices/windows-amd64/download"
	request := func(method string, status int) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		if resp.StatusCode != status {
			t.Fatalf("%s returned %d, want %d", method, resp.StatusCode, status)
		}
		return resp
	}
	request(http.MethodGet, http.StatusUnauthorized)
	doJSON(t, client, http.MethodPost, ts.URL+"/api/v1/auth/login", map[string]string{"identifier": "admin", "password": "AdminStrongPass123!"}, nil)
	request(http.MethodHead, http.StatusNotFound)
	if err := os.Mkdir("clients", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("clients/dikaricloud-sync.exe", []byte("package"), 0600); err != nil {
		t.Fatal(err)
	}
	head := request(http.MethodHead, http.StatusOK)
	if head.Header.Get("Content-Type") != "application/octet-stream" || head.ContentLength != 7 {
		t.Fatal(head.Header)
	}
	got, err := io.ReadAll(request(http.MethodGet, http.StatusOK).Body)
	if err != nil || string(got) != "package" {
		t.Fatalf("download %q: %v", got, err)
	}
}
