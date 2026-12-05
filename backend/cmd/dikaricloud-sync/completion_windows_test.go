package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

func TestDesktopUploadContinuesFinalizationAfterLostResponse(t *testing.T) {
	var initialized, written, completed, canceled atomic.Int32
	const content = "saved on both sides"
	want := node{ID: "report", RelPath: "report.txt", Type: "FILE", SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(content))), SizeBytes: int64(len(content))}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "POST" && r.URL.Path == "/api/v1/uploads/init":
			initialized.Add(1)
			json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"uploadId": "test-upload", "chunkSize": 4194304, "totalChunks": 1}})
		case r.Method == "PUT" && r.URL.Path == "/api/v1/uploads/test-upload/chunks/0":
			written.Add(1)
			if r.URL.Query().Get("ack") != "compact" {
				t.Error("client did not request a compact acknowledgement")
			}
			bytes, err := io.ReadAll(r.Body)
			if err != nil || string(bytes) != content {
				t.Errorf("unexpected chunk %q: %v", bytes, err)
			}
			w.WriteHeader(http.StatusNoContent)
		case r.Method == "POST" && r.URL.Path == "/api/v1/uploads/test-upload/sync-complete":
			if completed.Add(1) == 1 {
				http.Error(w, "upstream timed out", http.StatusGatewayTimeout)
				return
			}
			time.Sleep(150 * time.Millisecond)
			json.NewEncoder(w).Encode(map[string]any{"data": want})
		case r.Method == "DELETE":
			canceled.Add(1)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	c, err := newClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	c.http.Transport.(*http.Transport).ResponseHeaderTimeout = 100 * time.Millisecond
	f, err := os.CreateTemp(t.TempDir(), "source")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(content); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	if _, err := c.upload(ctx, f, want.SizeBytes, want.SHA256, want.RelPath, "", node{}); err == nil {
		t.Fatal("expected transient finalization failure")
	}
	got, err := c.upload(ctx, f, want.SizeBytes, want.SHA256, want.RelPath, "", node{})
	if err != nil || got != want {
		t.Fatalf("failed to resume finalization: %#v, %v", got, err)
	}
	if initialized.Load() != 1 || written.Load() != 1 || completed.Load() != 2 || canceled.Load() != 0 {
		t.Fatalf("init=%d, chunks=%d, complete=%d, cancel=%d", initialized.Load(), written.Load(), completed.Load(), canceled.Load())
	}
}

func TestDesktopUploadReleasesAbandonedReservation(t *testing.T) {
	var released atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "DELETE" && r.URL.Path == "/api/v1/uploads/previous":
			released.Store(true)
			w.WriteHeader(http.StatusNoContent)
		case r.Method == "POST" && r.URL.Path == "/api/v1/uploads/init":
			if !released.Load() {
				t.Error("replacement upload opened before releasing the previous reservation")
			}
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	c, err := newClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	const name = "report.txt"
	c.pendingUploads[name] = pendingUpload{id: "previous", condition: uploadCondition{ExpectedPath: name, SHA256: "prior"}}
	if _, err := c.upload(t.Context(), nil, 10, "updated", name, "", node{}); err == nil || !released.Load() {
		t.Fatalf("abandoned reservation was not canceled: %v", err)
	}
}
