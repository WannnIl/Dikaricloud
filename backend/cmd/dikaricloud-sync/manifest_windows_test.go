package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func inventoryTestClient(t *testing.T, handler func(http.ResponseWriter, *http.Request)) *client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(handler))
	t.Cleanup(server.Close)
	c, err := newClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.http.CloseIdleConnections)
	return c
}

func writeInventoryPage(w http.ResponseWriter, revision, rootPath, next string, unchanged bool, items ...node) {
	if items == nil {
		items = []node{}
	}
	page := map[string]any{"rootPath": rootPath, "items": items, "nextCursor": next}
	if revision != "" {
		page["revision"] = revision
	}
	if unchanged {
		page["unchanged"] = true
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": page})
}

func TestInventoryReusesCompleteScopedSnapshot(t *testing.T) {
	var requests atomic.Int32
	c := inventoryTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		switch requests.Add(1) {
		case 1:
			if query.Get("knownRevision") != "" || query.Get("after") != "" {
				t.Errorf("first request unexpectedly conditional: %s", r.URL.RawQuery)
			}
			writeInventoryPage(w, "rev-1", "", "01", false, node{ID: "01", Type: "FOLDER", RelPath: "Photos"})
		case 2:
			if query.Get("after") != "01" || query.Get("knownRevision") != "" {
				t.Errorf("continuation unexpectedly conditional: %s", r.URL.RawQuery)
			}
			writeInventoryPage(w, "rev-1", "", "", false, node{ID: "02", Type: "FILE", RelPath: "Photos/test.jpg"})
		case 3, 4:
			if query.Get("knownRevision") != "rev-1" || query.Get("after") != "" || query.Get("folderId") != "" {
				t.Errorf("unchanged poll did not use the complete root revision: %s", r.URL.RawQuery)
			}
			writeInventoryPage(w, "rev-1", "", "", true)
		case 5:
			if query.Get("knownRevision") != "" || query.Get("folderId") != "01" || r.Header.Get("Authorization") != "Bearer account-one" {
				t.Errorf("current account/folder unexpectedly reused another poll: %s", r.URL.RawQuery)
			}
			writeInventoryPage(w, "folder-rev", "Photos", "", false)
		case 6:
			if query.Get("knownRevision") != "" || query.Get("folderId") != "01" || r.Header.Get("Authorization") != "Bearer account-two" {
				t.Errorf("new account unexpectedly reused the previous poll: %s", r.URL.RawQuery)
			}
			writeInventoryPage(w, "other-account", "Photos", "", false)
		default:
			t.Errorf("unexpected inventory request: %s", r.URL.RawQuery)
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	c.token = "account-one"
	for i, wantRequests := range []int32{2, 3, 4} {
		files, root, err := c.inventory(t.Context(), "")
		if err != nil || root != "" || len(files) != 2 || files["Photos/test.jpg"].ID != "02" {
			t.Fatalf("poll %d returned inventory=%v root=%q error=%v", i+1, files, root, err)
		}
		if requests.Load() != wantRequests {
			t.Fatalf("poll %d sent %d total requests, want %d", i+1, requests.Load(), wantRequests)
		}
		// Reconciliation can mutate its working copy even on an unchanged poll.
		delete(files, "Photos/test.jpg")
		files["new-local"] = node{ID: "new"}
	}
	for _, token := range []string{"account-one", "account-two"} {
		c.token = token
		files, root, err := c.inventory(t.Context(), "01")
		if err != nil || files == nil || len(files) != 0 || root != "Photos" {
			t.Fatalf("folder inventory=%v root=%q error=%v", files, root, err)
		}
	}
}

func TestInventoryContinuesFullPagingOnLegacyServer(t *testing.T) {
	var requests atomic.Int32
	c := inventoryTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		attempt := requests.Add(1)
		if attempt == 1 {
			writeInventoryPage(w, "before-downgrade", "", "", false)
			return
		}
		if attempt == 2 && query.Get("knownRevision") != "before-downgrade" {
			t.Errorf("expected latest complete revision before downgrade: %s", r.URL.RawQuery)
		}
		if attempt > 2 && query.Get("knownRevision") != "" {
			t.Errorf("client retained a revision on the legacy server: %s", r.URL.RawQuery)
		}
		if query.Get("after") == "" {
			writeInventoryPage(w, "", "", "01", false, node{ID: "01", Type: "FOLDER", RelPath: "Docs"})
			return
		}
		writeInventoryPage(w, "", "", "", false, node{ID: "02", Type: "FILE", RelPath: "Docs/test.txt"})
	})
	if _, _, err := c.inventory(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	for _, wantRequests := range []int32{3, 5} {
		files, _, err := c.inventory(t.Context(), "")
		if err != nil || len(files) != 2 || requests.Load() != wantRequests {
			t.Fatalf("legacy inventory=%v requests=%d error=%v", files, requests.Load(), err)
		}
	}
}

func TestInventoryRejectsIncompleteOrInconsistentRevisions(t *testing.T) {
	scenarios := []struct {
		name        string
		lastVersion string
		unchanged   bool
	}{
		{name: "different revision", lastVersion: "rev-3"},
		{name: "missing revision"},
		{name: "continuation unchanged", lastVersion: "rev-2", unchanged: true},
	}
	for _, scenario := range scenarios {
		t.Run(scenario.name, func(t *testing.T) {
			var requests atomic.Int32
			c := inventoryTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				switch requests.Add(1) {
				case 1:
					writeInventoryPage(w, "rev-1", "", "", false, node{ID: "old", Type: "FOLDER", RelPath: "Original"})
				case 2:
					writeInventoryPage(w, "rev-2", "", "01", false, node{ID: "01", Type: "FOLDER", RelPath: "Draft"})
				case 3:
					writeInventoryPage(w, scenario.lastVersion, "", "", scenario.unchanged)
				case 4:
					if r.URL.Query().Get("knownRevision") != "rev-1" {
						t.Errorf("inconsistent poll replaced the complete revision: %s", r.URL.RawQuery)
					}
					writeInventoryPage(w, "rev-1", "", "", true)
				default:
					t.Errorf("unexpected inventory request: %s", r.URL.RawQuery)
					w.WriteHeader(http.StatusBadRequest)
				}
			})
			if _, _, err := c.inventory(t.Context(), ""); err != nil {
				t.Fatal(err)
			}
			if files, _, err := c.inventory(t.Context(), ""); err == nil || files != nil {
				t.Fatalf("inconsistent pages gave inventory=%v error=%v", files, err)
			}
			files, _, err := c.inventory(t.Context(), "")
			if err != nil || len(files) != 1 || files["Original"].ID != "old" {
				t.Fatalf("previous inventory lost: items=%v error=%v", files, err)
			}
		})
	}
}
