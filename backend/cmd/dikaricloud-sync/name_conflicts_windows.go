package main

import (
	"fmt"
	"io/fs"
	"path"
	"strings"
)

type streamNameConflict struct {
	count  int
	sample string
}

func (e *streamNameConflict) Error() string {
	return fmt.Sprintf("%d jalur dilewati, termasuk %q. Periksa nama atau tautan di lokasi tersebut.", e.count, e.sample)
}

// Find conflicts before any projection, move or Trash operation sees these paths.
func streamNameConflicts(remote map[string]node, local map[string]fs.FileInfo, tracked, identities map[string]record, unsafeLocal map[string]bool) (blocked, guarded map[string]bool, issue error) {
	roots := map[string]bool{}
	remoteCase := map[string]string{}
	localCase := map[string]string{}
	key := func(p string) string { return strings.ToUpper(strings.TrimRight(p, " .")) }
	add := func(p string, spellings map[string]string) {
		k := key(p)
		if prev, ok := spellings[k]; ok && prev != p {
			roots[k] = true
		}
		spellings[k] = p
		if !safePath(p) {
			roots[k] = true
		}
	}
	for p := range remote {
		add(p, remoteCase)
	}
	for p := range local {
		add(p, localCase)
	}
	for p := range unsafeLocal {
		roots[key(p)] = true
	}
	for k, l := range localCase {
		if r, ok := remoteCase[k]; ok && l != r && identities[l].ID != remote[r].ID {
			roots[k] = true
		}
	}
	blocked, guarded = map[string]bool{}, map[string]bool{}
	if len(roots) == 0 {
		return
	}
	names := make(map[string]bool, len(remote))
	for p := range remote {
		names[p] = true
	}
	for p := range local {
		names[p] = true
	}
	for p := range unsafeLocal {
		names[p] = true
	}
	for p := range tracked {
		names[p] = true
	}
	sample := ""
	affectedIDs := map[string]bool{}
	protect := func(p string) {
		blocked[p] = true
		for a := p; a != "." && a != "/"; a = path.Dir(a) {
			guarded[a] = true
		}
	}
	for p := range names {
		for a := p; ; a = path.Dir(a) {
			if roots[key(a)] {
				protect(p)
				if sample == "" || a < sample {
					sample = a
				}
				for _, id := range []string{remote[p].ID, tracked[p].ID, identities[p].ID} {
					if id != "" {
						affectedIDs[id] = true
					}
				}
				break
			}
			if a == path.Dir(a) {
				break
			}
		}
	}
	for p := range names {
		if affectedIDs[remote[p].ID] || affectedIDs[tracked[p].ID] || affectedIDs[identities[p].ID] {
			protect(p)
		}
	}
	if len(blocked) > 0 {
		issue = &streamNameConflict{len(blocked), sample}
	}
	return
}
