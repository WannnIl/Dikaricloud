// Package syncmutation defines the shared compare-and-set contract for PC moves and Trash.
package syncmutation

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
)

type Request struct {
	Action      string `json:"action"`
	ID          string `json:"id"`
	Path        string `json:"expectedPath"`
	Version     string `json:"expectedVersion"`
	Destination string `json:"destination,omitempty"`
	ParentID    string `json:"parentId,omitempty"`
}

// Entry.Path is relative to the mutation root. The root itself has an empty path.
type Entry struct {
	Path, ID, Kind, SHA256 string
	Size                   int64
}

// Version covers all active descendants, including renames and empty folders.
func Version(entries []Entry) string {
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	h := sha256.New()
	enc := json.NewEncoder(h)
	for _, e := range entries {
		_ = enc.Encode(e)
	}
	return hex.EncodeToString(h.Sum(nil))
}
