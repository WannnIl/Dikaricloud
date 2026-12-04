package uploads

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dikaricloud/backend/internal/config"
)

func TestReadChunkRequiresExactlyDeclaredBytes(t *testing.T) {
	for _, tc := range []struct {
		body string
		want bool
	}{{"123", true}, {"12", false}, {"1234", false}} {
		r := httptest.NewRequest(http.MethodPut, "/chunk", strings.NewReader(tc.body))
		r.ContentLength = -1
		b, err := readChunkBody(httptest.NewRecorder(), r, 3)
		if (err == nil) != tc.want || err == nil && string(b) != tc.body {
			t.Fatalf("body %q: got %q, %v", tc.body, b, err)
		}
	}
}

func TestChunkMemoryBudgetRejectsMoreConcurrentBytes(t *testing.T) {
	h := NewHandler(nil, &config.Config{MaxChunkSizeBytes: 50 << 20}, nil)
	if !h.chunkBudget.TryAcquire(100 << 20) {
		t.Fatal("two supported chunks should fit within the budget")
	}
	if h.chunkBudget.TryAcquire(50 << 20) {
		t.Fatal("a third large chunk should wait for memory")
	}
	h.chunkBudget.Release(50 << 20)
	if !h.chunkBudget.TryAcquire(50 << 20) {
		t.Fatal("released budget should be reusable")
	}
}
