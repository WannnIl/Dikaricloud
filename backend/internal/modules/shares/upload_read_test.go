package shares

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSharedUploadRefreshesReadDeadline(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := sharedUploadBody{ReadCloser: r.Body, response: http.NewResponseController(w)}
		close(started)
		data, err := io.ReadAll(body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusRequestTimeout)
			return
		}
		_, _ = w.Write(data)
	}))
	const requestTimeout = 300 * time.Millisecond
	server.Config.ReadTimeout = requestTimeout
	server.Start()
	defer server.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	reader, writer := io.Pipe()
	defer reader.Close()
	go func() {
		defer writer.Close()
		select {
		case <-ctx.Done():
			return
		case <-started:
		}
		timer := time.NewTimer(2 * requestTimeout)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			_, _ = io.WriteString(writer, "slow upload")
		}
	}()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL, reader)
	if err != nil {
		t.Fatal(err)
	}
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	got, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != http.StatusOK || string(got) != "slow upload" {
		t.Fatalf("response %d = %q, %v", response.StatusCode, got, err)
	}
}
