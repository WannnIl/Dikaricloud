package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"unsafe"

	"dikaricloud/backend/internal/pkg/syncmutation"
	"golang.org/x/sys/windows"
)

type cfMutationProcessInfo struct{ Size, PID uint32 }

type streamDeletion struct {
	Path   string
	Record record
}

var deleteWatchers sync.Map // connection token -> *streamCatalog

func watchStreamDeletes(token uintptr, s *streamCatalog) func() {
	deleteWatchers.Store(token, s)
	return func() { deleteWatchers.Delete(token) }
}

func cloudDeletedCallback(i *cfCallbackInfo, _ *cfFetchParams) uintptr {
	if i != nil {
		captureStreamDelete(i, i.Path)
	}
	return 0
}

type renameCompletion struct {
	Size, Padding, Flags, Padding2 uint32
	Source                         *uint16
}

func cloudRenamedCallback(i *cfCallbackInfo, p *renameCompletion) uintptr {
	if i == nil || p == nil || p.Size < uint32(unsafe.Sizeof(*p)) || i.Path == nil {
		return 0
	}
	dest := windows.UTF16PtrToString(i.Path)
	if strings.HasPrefix(strings.ToLower(dest), `\$recycle.bin\`) {
		captureStreamDelete(i, p.Source)
	}
	return 0
}

func captureStreamDelete(i *cfCallbackInfo, source *uint16) {
	if i.Process == nil || i.Process.Size < 8 || i.Process.PID == 0 || i.Process.PID == uint32(os.Getpid()) {
		return
	}
	if source == nil || i.VolumeDOS == nil || i.Identity == nil || i.IdentityLength == 0 || i.IdentityLength > 4096 {
		return
	}
	value, ok := deleteWatchers.Load(i.Context)
	if !ok {
		return
	}
	s := value.(*streamCatalog)
	var entry streamDeletion
	if json.Unmarshal(unsafe.Slice(i.Identity, i.IdentityLength), &entry.Record) != nil || entry.Record.ID == "" {
		return
	}
	name := windows.UTF16PtrToString(source)
	if !strings.HasPrefix(name, `\`) || strings.HasPrefix(name, `\\`) {
		return
	}
	rel, err := filepath.Rel(s.root, windows.UTF16PtrToString(i.VolumeDOS)+name)
	if err != nil {
		return
	}
	entry.Path = filepath.ToSlash(rel)
	if !safePath(entry.Path) {
		return
	}
	// No network or projection work in a platform callback. A lost/unwritable
	// receipt falls back to re-projecting the item on the next scan.
	_ = s.persistDeletion(entry)
}

func (s *streamCatalog) persistDeletion(entry streamDeletion) error {
	b, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	tmp := randomName("pending-")
	f, err := s.disk.r.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer s.disk.r.Remove(tmp)
	_, err = f.Write(b)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return s.disk.r.Rename(tmp, fmt.Sprintf("%s/deleted-%x.json", privateDir, sha256.Sum256(b)))
}

type deletionReceipt struct {
	streamDeletion
	name string
}

func (s *streamCatalog) deleteReceipts() ([]deletionReceipt, error) {
	files, err := fs.ReadDir(s.disk.r.FS(), privateDir)
	if err != nil {
		return nil, err
	}
	var out []deletionReceipt
	for _, ent := range files {
		name := ent.Name()
		if !strings.HasPrefix(name, "deleted-") || !strings.HasSuffix(name, ".json") {
			continue
		}
		file := privateDir + "/" + name
		f, err := s.disk.openRegular(file)
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(io.LimitReader(f, (64<<10)+1))
		err = errors.Join(err, f.Close())
		if err != nil {
			return nil, err
		}
		var event streamDeletion
		if len(b) > 64<<10 || fmt.Sprintf("deleted-%x.json", sha256.Sum256(b)) != name || json.Unmarshal(b, &event) != nil || event.Record.ID == "" || !safePath(event.Path) {
			return nil, errors.New("catatan penghapusan Stream rusak")
		}
		out = append(out, deletionReceipt{event, file})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

func streamUnder(p, root string) bool { return p == root || strings.HasPrefix(p, root+"/") }

func streamMutationVersion(files map[string]record, root string) string {
	var entries []syncmutation.Entry
	add := func(p string, r record) {
		kind := "FILE"
		if r.Folder {
			kind = "FOLDER"
		}
		entries = append(entries, syncmutation.Entry{Path: strings.TrimPrefix(strings.TrimPrefix(p, root), "/"), ID: r.ID, Kind: kind, SHA256: r.Hash, Size: r.Size})
	}
	if r, ok := files[root]; ok {
		add(root, r)
		if r.Folder {
			for p, item := range files {
				if strings.HasPrefix(p, root+"/") {
					add(p, item)
				}
			}
		}
	}
	return syncmutation.Version(entries)
}

func transferStreamPaths[T any](files map[string]T, src, dst string, update func(string, T) T) {
	moved := map[string]T{}
	for p, v := range files {
		if !streamUnder(p, src) {
			continue
		}
		delete(files, p)
		if dst != "" {
			next := dst + strings.TrimPrefix(p, src)
			if update != nil {
				v = update(next, v)
			}
			moved[next] = v
		}
	}
	for p, v := range moved {
		files[p] = v
	}
}

// The walk must have finished without errors. Local absence alone never creates
// a Trash request. A moved placeholder remains identified even when offline.
func (s *streamCatalog) applyStreamMutations(ctx context.Context, base string, remote map[string]node, local map[string]fs.FileInfo, identities map[string]record, blocked, guarded map[string]bool) error {
	var first error
	var changed bool
	block := func(err error, roots ...string) {
		if first == nil {
			first = err
		}
		for _, root := range roots {
			blocked[root] = true
			for p := range remote {
				if streamUnder(p, root) {
					blocked[p] = true
				}
			}
			for p := range local {
				if streamUnder(p, root) {
					blocked[p] = true
				}
			}
			for p := range s.state.Files {
				if streamUnder(p, root) {
					blocked[p] = true
				}
			}
		}
	}
	tracked := map[string]string{}
	for p, r := range s.state.Files {
		if _, ok := tracked[r.ID]; ok {
			tracked[r.ID] = ""
		} else {
			tracked[r.ID] = p
		}
	}
	seen := map[string]int{}
	var moved []string
	for dest, r := range identities {
		seen[r.ID]++
		if src := tracked[r.ID]; src != "" && src != dest {
			moved = append(moved, dest)
		}
	}
	sort.Strings(moved)
	for _, dest := range moved {
		r := identities[dest]
		src := tracked[r.ID]
		if s.state.Files[dest].ID == r.ID {
			continue
		}
		if blocked[dest] || blocked[src] || guarded[dest] || guarded[src] {
			block(errConflict, src, dest)
			continue
		}
		if seen[r.ID] != 1 || local[src] != nil || s.state.Files[src] != r {
			block(errConflict, src, dest)
			continue
		}
		if remote[dest].ID == r.ID && remote[src].ID == "" {
			// A prior request committed but its response or state checkpoint was lost.
			transferStreamPaths(s.state.Files, src, dest, nil)
			changed = true
			continue
		}
		if remote[dest].ID != "" || remote[src].ID != r.ID {
			block(errConflict, src, dest)
			continue
		}
		parent := s.state.Remote
		if dir := path.Dir(dest); dir != "." {
			parent = remote[dir].ID
			if parent == "" {
				block(fmt.Errorf("menunggu folder tujuan %q", dir), src, dest)
				continue
			}
		}
		err := s.sendStreamMove(ctx, base, src, dest, parent, r)
		if err != nil {
			block(fmt.Errorf("pindah %q ke %q: %w", src, dest, err), src, dest)
			continue
		}
		transferStreamPaths(s.state.Files, src, dest, nil)
		transferStreamPaths(remote, src, dest, func(p string, n node) node { n.RelPath = path.Join(base, p); return n })
		changed = true
	}

	receipts, err := s.deleteReceipts()
	if err != nil {
		if first == nil {
			first = err
		}
		// Protect every missing path until the journal becomes readable.
		for p := range s.state.Files {
			if local[p] == nil {
				blocked[p] = true
			}
		}
	}
	for _, e := range receipts {
		p := e.Path
		if blocked[p] || guarded[p] {
			continue
		}
		old, ok := s.state.Files[p]
		// Provider-initiated removals after a remote move/Trash have no
		// matching live source at the original path.
		if !ok || old != e.Record || remote[p].ID != old.ID || seen[old.ID] > 0 {
			if err := s.disk.r.Remove(e.name); err != nil && first == nil {
				first = err
			}
			continue
		}
		if parent := path.Dir(p); parent != "." && local[parent] == nil {
			// A subtree removal must be decided at its tracked root. Do not
			// trash children separately while waiting for the parent receipt.
			continue
		}
		release, err := lockStreamParents(s.root, p)
		if err == nil {
			_, err = s.disk.r.Lstat(p)
			switch {
			case err == nil:
				err = s.disk.r.Remove(e.name)
				release()
				if err != nil && first == nil {
					first = err
				}
				continue
			case errors.Is(err, fs.ErrNotExist):
				req := syncmutation.Request{Action: "trash", ID: old.ID, Path: path.Join(base, p), Version: streamMutationVersion(s.state.Files, p)}
				err = s.client.json(ctx, "POST", "/nodes/sync-mutation", req, nil)
			}
			release()
		}
		if err != nil {
			block(fmt.Errorf("Tong Sampah %q: %w", p, err), p)
			continue
		}
		transferStreamPaths(s.state.Files, p, "", nil)
		transferStreamPaths(remote, p, "", nil)
		changed = true
		if err := s.disk.r.Remove(e.name); err != nil && first == nil {
			first = err
		}
	}
	if changed {
		if err := s.disk.save(s.state); err != nil {
			return err
		}
	}
	return first
}

func (s *streamCatalog) sendStreamMove(ctx context.Context, base, src, dest, parent string, r record) error {
	if err := s.validateStreamMove(src, dest, r); err != nil {
		return err
	}
	req := syncmutation.Request{Action: "move", ID: r.ID, Path: path.Join(base, src), Version: streamMutationVersion(s.state.Files, src), ParentID: parent, Destination: path.Join(base, dest)}
	return s.client.json(ctx, "POST", "/nodes/sync-mutation", req, nil)
}

// Validate one local snapshot. A second user move while the conditional HTTP
// request is in flight is reconciled by stable ID on the next scan.
func (s *streamCatalog) validateStreamMove(src, dest string, r record) error {
	release, err := lockStreamParents(s.root, dest)
	if err != nil {
		return err
	}
	defer release()
	abs := filepath.Join(s.root, filepath.FromSlash(dest))
	p, err := windows.UTF16PtrFromString(abs)
	if err != nil {
		return err
	}
	// Hold the destination against replacement while checking its cloud identity.
	h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	current, err := inspectCloudFile(abs)
	if err != nil {
		return err
	}
	if !current.Placeholder || string(current.Identity) != string(streamID(r)) {
		return errConflict
	}
	if !strings.EqualFold(src, dest) {
		if _, err := s.disk.r.Lstat(src); !errors.Is(err, fs.ErrNotExist) {
			return errConflict
		}
	}
	return nil
}
