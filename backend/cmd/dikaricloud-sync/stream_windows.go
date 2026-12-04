package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"dikaricloud/backend/internal/pkg/streamblock"
	"golang.org/x/sys/windows"
)

type streamCatalog struct {
	client   *client
	disk     *disk
	state    *state
	root     string
	cache    int64
	mu       sync.RWMutex
	allowed  map[string]record
	slots    chan struct{}
	prepared map[record]string
}

func streamID(r record) []byte {
	r.Modified = 0
	b, _ := json.Marshal(r)
	return b
}
func streamRecord(n node) record {
	return record{ID: n.ID, Hash: n.SHA256, Size: n.SizeBytes, Folder: n.Type == "FOLDER"}
}
func (s *streamCatalog) fetch(ctx context.Context, id []byte, off, length int64, emit func(int64, []byte) error) error {
	var r record
	if err := json.Unmarshal(id, &r); err != nil {
		return err
	}
	s.mu.RLock()
	want, ok := s.allowed[r.ID]
	prepared := s.prepared[r]
	var file *os.File
	var openErr error
	if prepared != "" && ok && r == want {
		// Take an independent handle before the owner can remove its staging file.
		file, openErr = s.disk.r.Open(prepared)
	}
	s.mu.RUnlock()
	if openErr != nil {
		return openErr
	}
	if file != nil {
		defer file.Close()
	}
	if !ok || r != want || r.Folder || !validHash(r.Hash) || off < 0 || length <= 0 || length > r.Size-off {
		return errors.New("identitas atau revisi placeholder tidak berlaku")
	}
	if file != nil {
		return emitStreamRange(ctx, file, off, off, length, emit)
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if r.Size >= streamblock.Threshold {
		if supported, err := s.readBlocks(ctx, r, off, length, 10*time.Minute, emit); supported || err != nil {
			return err
		}
	}
	f, name, e := s.verifiedRange(ctx, r, off, length)
	if e != nil {
		return e
	}
	defer s.disk.r.Remove(name)
	defer f.Close()
	return emitStreamRange(ctx, f, 0, off, length, emit)
}

// Verify the complete revision before handing any bytes to the filesystem.
// Only the requested range needs staging space.
func (s *streamCatalog) verifiedRange(ctx context.Context, r record, off, length int64) (*os.File, string, error) {
	// A prefetch on the reconciliation worker has no Explorer callback or timer.
	if ctx.Value(cloudProgressKey{}) == nil {
		var stop func()
		ctx, stop = withDownloadIdleTimeout(ctx, 2*time.Minute)
		defer stop()
	}
	cloudProgress(ctx, 0, r.Size)
	res, e := s.client.request(ctx, "GET", "/nodes/"+url.PathEscape(r.ID)+"/download", nil, "", 0)
	if e != nil {
		return nil, "", e
	}
	defer res.Body.Close()
	name := randomName("fetch-")
	f, e := s.disk.r.OpenFile(name, os.O_EXCL|os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, "", e
	}
	success := false
	defer func() {
		if !success {
			f.Close()
			s.disk.r.Remove(name)
		}
	}()
	h := sha256.New()
	rd := io.TeeReader(&streamProgressReader{ctx: ctx, reader: res.Body, total: r.Size}, h)
	if _, e = io.CopyN(io.Discard, rd, off); e != nil {
		return nil, "", e
	}
	if _, e = io.CopyN(f, rd, length); e != nil {
		return nil, "", e
	}
	if _, e = io.CopyN(io.Discard, rd, r.Size-length-off); e != nil {
		return nil, "", e
	}
	var extra [1]byte
	if n, err := res.Body.Read(extra[:]); n != 0 || err != io.EOF || fmt.Sprintf("%x", h.Sum(nil)) != r.Hash {
		return nil, "", errors.New("verifikasi SHA-256 gagal")
	}
	success = true
	return f, name, nil
}

func withDownloadIdleTimeout(ctx context.Context, timeout time.Duration) (context.Context, func()) {
	work, cancel := context.WithCancel(ctx)
	idle := time.AfterFunc(timeout, cancel)
	progress := func(_, _ int64) { idle.Reset(timeout) }
	return context.WithValue(work, cloudProgressKey{}, progress), func() {
		idle.Stop()
		cancel()
	}
}

type streamProgressReader struct {
	ctx         context.Context
	reader      io.Reader
	done, total int64
}

func (p *streamProgressReader) Read(buf []byte) (int, error) {
	n, err := p.reader.Read(buf)
	p.done += int64(n)
	if n > 0 {
		cloudProgress(p.ctx, p.done, p.total)
	}
	return n, err
}

func emitStreamRange(ctx context.Context, f *os.File, position, off, length int64, emit func(int64, []byte) error) error {
	reader := io.NewSectionReader(f, position, length)
	var e error
	b := make([]byte, 256<<10)
	for at := int64(0); at < length; {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := min(int64(len(b)), length-at)
		if _, e = io.ReadFull(reader, b[:n]); e != nil {
			return e
		}
		if e = emit(off+at, b[:n]); e != nil {
			return e
		}
		at += n
	}
	return nil
}

// Recover space after an interrupted download. Only random scratch files created
// under the private folder are eligible, and the root lock excludes live workers.
func cleanupStreamStaging(d *disk) error {
	entries, err := fs.ReadDir(d.r.FS(), privateDir)
	if err != nil {
		return err
	}
	for _, ent := range entries {
		suffix, ok := strings.CutPrefix(ent.Name(), "fetch-")
		if !ok || len(suffix) != 32 || !ent.Type().IsRegular() {
			continue
		}
		if _, err := hex.DecodeString(suffix); err != nil {
			continue
		}
		if err := d.r.Remove(privateDir + "/" + ent.Name()); err != nil {
			return err
		}
	}
	return nil
}

func runStream(ctx context.Context, c *client, dir, uid, remote, drive string, interval time.Duration, cacheBytes int64) error {
	d, e := openModeDisk(dir, "stream")
	if e != nil {
		return e
	}
	defer d.close()
	state, e := d.load(c.base, uid, remote)
	if e != nil {
		return e
	}
	if e = cleanupStreamStaging(d); e != nil {
		return e
	}
	root := d.r.Name()
	svc := streamCatalog{client: c, disk: d, state: state, root: root, cache: cacheBytes, allowed: map[string]record{}, prepared: map[record]string{}, slots: make(chan struct{}, 2)}
	for _, r := range state.Files {
		r.Modified = 0
		svc.allowed[r.ID] = r
	}
	if e = ensureExplorerStreamRoot(root); e != nil {
		return e
	}
	conn, e := startCloud(ctx, root, svc.fetch)
	if e != nil {
		return e
	}
	defer watchStreamDeletes(conn.token, &svc)()
	defer conn.close()
	letter, e := driveChoice(drive)
	if e != nil {
		return e
	}
	location := root
	if letter != "off" {
		m, e := mountDrive(root, letter)
		if e != nil {
			if letter != "" {
				return e
			}
			log.Printf("Drive otomatis belum tersedia: %v. Buka folder %s.", e, root)
		}
		if m != nil {
			defer m.close()
			location = m.letter
		}
	}
	installedReady(ctx, location)
	delay := interval
	for ctx.Err() == nil {
		err := svc.pass(ctx)
		if ctx.Err() != nil {
			return nil
		}
		var api *apiError
		var manifest *streamManifestError
		if errors.As(err, &api) && (api.status == 401 || (errors.As(err, &manifest) && (api.status == 403 || api.status == 404))) {
			return err
		}
		installedSyncResult(ctx, location, err)
		if err != nil {
			log.Printf("Pemindaian streaming belum selesai: %v", err)
		}
		var networkErr net.Error
		transient := errors.As(err, &networkErr) || (api != nil && (api.status == 429 || api.status >= 500))
		if !transient {
			delay = interval
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
			if transient && delay < 15*time.Minute {
				delay = min(2*delay, 15*time.Minute)
			}
		}
	}
	return nil
}

// A pinned file must survive an unreachable server or an incomplete download.
func (s *streamCatalog) updateRevision(ctx context.Context, abs string, r record, current cloudFileState) (err error) {
	if !current.Pinned {
		return updateCloudPlaceholder(abs, r.Size, streamID(r), true)
	}
	if !current.Partial {
		staged, tmp, err := s.verifiedRange(ctx, r, 0, r.Size)
		if err != nil {
			return err
		}
		s.mu.Lock()
		s.prepared[r] = tmp
		s.mu.Unlock()
		defer func() {
			s.mu.Lock()
			delete(s.prepared, r)
			s.mu.Unlock()
			staged.Close()
			s.disk.r.Remove(tmp)
		}()
	}
	if err := setCloudPin(abs, false); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, setCloudPin(abs, true)) }()
	if err := updateCloudPlaceholder(abs, r.Size, streamID(r), true); err != nil {
		return err
	}
	return hydrateCloudFile(abs)
}

type cachedStreamItem struct {
	rel     string
	used    int64
	lastUse time.Time
}

// A missing item during reconciliation can be a concurrent rename. Only an
// authorization or scope failure from the inventory invalidates the whole root.
type streamManifestError struct{ error }

func (e *streamManifestError) Unwrap() error { return e.error }

func (s *streamCatalog) pass(ctx context.Context) error {
	remote, base, e := s.client.inventory(ctx, s.state.Remote)
	if e != nil {
		return &streamManifestError{e}
	}
	names := map[string]bool{}
	auth := map[string]record{}
	for p, n := range remote {
		if !validHash(n.SHA256) && n.Type == "FILE" {
			return fmt.Errorf("checksum tidak valid: %q", p)
		}
		if parent := path.Dir(p); parent != "." && remote[parent].Type != "FOLDER" {
			return errors.New("folder induk tidak ada di manifest")
		}
		names[p] = true
		auth[n.ID] = streamRecord(n)
	}
	local := map[string]fs.FileInfo{}
	identities := map[string]record{}
	unsafeLocal := map[string]bool{}
	gaps := scanGaps{paths: unsafeLocal}
	settled := map[string]bool{}
	cache := []cachedStreamItem{}
	var allocated int64
	err := filepath.WalkDir(s.root, func(abs string, ent fs.DirEntry, err error) error {
		rel, e := filepath.Rel(s.root, abs)
		if e != nil {
			return e
		}
		p := filepath.ToSlash(rel)
		if err != nil {
			return gaps.skip(p, ent, err)
		}
		if abs == s.root {
			return nil
		}
		if !safePath(p) {
			if !strings.EqualFold(ent.Name(), privateDir) && !strings.EqualFold(ent.Name(), "desktop.ini") && !strings.EqualFold(ent.Name(), "thumbs.db") {
				unsafeLocal[p] = true
			}
			if ent.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		i, e := ent.Info()
		if e != nil {
			return gaps.skip(p, ent, e)
		}
		if reparse(i) {
			cs, e := inspectCloudFile(abs)
			if e != nil {
				return gaps.skip(p, ent, e)
			}
			if !cs.Placeholder {
				unsafeLocal[p] = true
				if ent.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			var identity record
			if json.Unmarshal(cs.Identity, &identity) == nil && identity.ID != "" {
				identities[p] = identity
				n := remote[p]
				if cs.InSync && s.state.Files[p] == identity && streamRecord(n) == identity && !(cs.Pinned && cs.Partial && !i.IsDir()) {
					// Already up to date. Read-only scans must not lock parents
					// against an Explorer rename or open the same file twice.
					settled[p] = true
					if !i.IsDir() && !cs.Pinned && cs.OnDisk > 0 {
						last := i.ModTime()
						if info, ok := i.Sys().(*syscall.Win32FileAttributeData); ok {
							last = time.Unix(0, max(last.UnixNano(), info.LastAccessTime.Nanoseconds()))
						}
						cache = append(cache, cachedStreamItem{p, cs.OnDisk, last})
						allocated += cs.OnDisk
					}
				}
			}
		}
		local[p] = i
		names[p] = true
		return nil
	})
	if err != nil {
		return err
	}
	blocked, guarded, nameErr := streamNameConflicts(remote, local, s.state.Files, identities, unsafeLocal)
	for p := range blocked {
		delete(auth, remote[p].ID)
	}
	s.mu.Lock()
	s.allowed = auth
	s.mu.Unlock()
	firstErr := s.applyStreamMutations(ctx, base, remote, local, identities, blocked, guarded)
	changed, moveErr := s.applyRemoteMoves(remote, local, identities, blocked, guarded)
	if firstErr == nil {
		firstErr = moveErr
	}
	sorted := make([]string, 0, len(names))
	for p := range names {
		sorted = append(sorted, p)
	}
	sort.Strings(sorted)
	for _, p := range sorted {
		if blocked[p] || settled[p] || (local[p] == nil && remote[p].ID == "") {
			continue
		}
		if e := ctx.Err(); e != nil {
			return e
		}
		n := remote[p]
		i := local[p]
		old := s.state.Files[p]
		abs := filepath.Join(s.root, filepath.FromSlash(p))
		reconcile := func() (record, error) {
			release, err := lockStreamParents(s.root, p)
			if err != nil {
				return old, err
			}
			defer release()
			if n.ID != "" && i == nil {
				r := streamRecord(n)
				return r, createCloudPlaceholder(abs, r.Folder, r.Size, streamID(r))
			}
			if i == nil {
				return old, nil
			}
			cs, e := inspectCloudFile(abs)
			if e != nil {
				return old, e
			}
			if n.ID == "" && old.ID != "" {
				return old, nil // Handle retired placeholders after their children.
			}
			parent := s.state.Remote
			if d := path.Dir(p); d != "." {
				parent = remote[d].ID
				if parent == "" {
					return old, errConflict
				}
			}
			if i.IsDir() {
				if n.ID != "" && n.Type != "FOLDER" {
					return old, errConflict
				}
				if n.ID == "" {
					if e := s.client.json(ctx, "POST", "/nodes/folders", map[string]string{"name": path.Base(p), "parentId": parent}, &n); e != nil {
						return old, e
					}
					remote[p] = n
				}
				r := streamRecord(n)
				if !cs.Placeholder {
					e = convertCloudFile(abs, streamID(r))
				} else if string(cs.Identity) != string(streamID(r)) {
					prior := identities[p]
					if guarded[p] || !prior.Folder || prior.ID == "" || auth[prior.ID].ID != "" {
						return old, errConflict
					}
					// A folder deleted and recreated at the same server path has a new ID.
					// Keep its children and pin state, and verify the identity on the locked handle.
					e = withCloud(abs, 3, func(h uintptr) error {
						current, err := checkedStreamItem(h, abs)
						if err != nil {
							return err
						}
						if !current.Placeholder || string(current.Identity) != string(cs.Identity) {
							return errConflict
						}
						id := streamID(r)
						return cloudCall(cfUpdate, h, 0, uintptr(unsafe.Pointer(unsafe.SliceData(id))), uintptr(len(id)), 0, 0, 0, 0, 0)
					})
				}
				return r, e
			}
			if n.Type == "FOLDER" {
				return old, errConflict
			}
			r := streamRecord(n)
			if cs.Placeholder && cs.InSync && n.ID != "" {
				if string(cs.Identity) != string(streamID(r)) {
					e = s.updateRevision(ctx, abs, r, cs)
				} else if cs.Pinned && cs.Partial {
					e = hydrateCloudFile(abs)
				}
				return r, e
			}

			// Writes to a partially cached file must include its untouched remote ranges.
			if cs.Placeholder && cs.Partial {
				if n.ID != old.ID || n.SHA256 != old.Hash {
					return old, errConflict
				}
				if err := hydrateCloudFile(abs); err != nil {
					return old, err
				}
			}
			// Lock bytes against concurrent writers throughout conditional upload.
			wide, e := windows.UTF16PtrFromString(abs)
			if e != nil {
				return old, e
			}
			handle, e := windows.CreateFile(wide, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
			if e != nil {
				return old, e
			}
			f := os.NewFile(uintptr(handle), abs)
			defer f.Close()
			var by windows.ByHandleFileInformation
			if e = windows.GetFileInformationByHandle(handle, &by); e != nil {
				return old, e
			}
			if by.NumberOfLinks != 1 || by.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
				return old, errConflict
			}
			var attributes [2]uint32
			if e = windows.GetFileInformationByHandleEx(handle, windows.FileAttributeTagInfo, (*byte)(unsafe.Pointer(&attributes)), 8); e != nil {
				return old, e
			}
			if attributes[0]&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 && attributes[1]&^0x0000f000 != 0x9000001a {
				return old, errConflict
			}
			actual, e := f.Stat()
			if e != nil {
				return old, e
			}
			sum, e := digest(f)
			if e != nil {
				return old, e
			}
			// A previous pass may have committed this upload before saving its index.
			if n.ID == "" || n.SizeBytes != actual.Size() || n.SHA256 != sum {
				if n.ID != "" && (n.ID != old.ID || n.SHA256 != old.Hash) {
					return old, errConflict
				}
				n, e = s.client.upload(ctx, f, actual.Size(), sum, path.Join(base, p), parent, n)
				if e != nil {
					return old, e
				}
				remote[p] = n
			}
			r = streamRecord(n)
			e = acknowledgeStreamUpload(handle, streamID(r), cs.Placeholder)
			return r, e
		}
		next, e := reconcile()
		if e != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("sinkronisasi %q: %w", p, e)
			}
			continue
		}
		if next.ID != "" && next != old {
			s.state.Files[p] = next
			changed = true
			s.mu.Lock()
			s.allowed[next.ID] = next
			s.mu.Unlock()
		}
	}

	// Reconcile remote removals and renames bottom-up after projecting new paths.
	retired := make([]string, 0)
	for rel := range s.state.Files {
		if _, ok := remote[rel]; !ok {
			retired = append(retired, rel)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(retired)))
	for _, rel := range retired {
		if blocked[rel] || guarded[rel] {
			continue
		}
		if local[rel] != nil {
			release, err := lockStreamParents(s.root, rel)
			if err == nil {
				err = removeRetiredPlaceholder(filepath.Join(s.root, filepath.FromSlash(rel)), s.state.Files[rel])
				release()
			}
			if err != nil {
				if firstErr == nil {
					firstErr = fmt.Errorf("item lokal dipertahankan %q: %w", rel, err)
				}
				continue
			}
		}
		delete(s.state.Files, rel)
		changed = true
	}
	sort.Slice(cache, func(i, j int) bool { return cache[i].lastUse.Before(cache[j].lastUse) })
	for _, v := range cache {
		if blocked[v.rel] {
			continue
		}
		if allocated <= s.cache {
			break
		}
		release, err := lockStreamParents(s.root, v.rel)
		if err != nil {
			continue
		}
		abs := filepath.Join(s.root, filepath.FromSlash(v.rel))
		cs, err := inspectCloudFile(abs)
		if err == nil && cs.Placeholder && cs.InSync && !cs.Pinned && string(cs.Identity) == string(streamID(s.state.Files[v.rel])) {
			if err = dehydrateCloudFile(abs); err == nil {
				allocated -= v.used
			}
		}
		release()
	}
	if changed {
		if e := s.disk.save(s.state); e != nil {
			return e
		}
	}
	if firstErr != nil {
		return firstErr
	}
	if gaps.first != nil {
		return gaps.first
	}
	return nameErr
}

// Prevent ancestor replacement while operating on paths passed to Win32. Cloud
// directory placeholders are not name-surrogates and do not redirect traversal.
func lockStreamParents(root, rel string) (func(), error) {
	if !safePath(rel) {
		return nil, errors.New("jalur streaming tidak valid")
	}
	handles := []windows.Handle{}
	release := func() {
		for i := len(handles) - 1; i >= 0; i-- {
			windows.CloseHandle(handles[i])
		}
	}
	parent := root
	parts := strings.Split(rel, "/")
	for i := 0; i < len(parts); i++ {
		p, err := windows.UTF16PtrFromString(parent)
		if err != nil {
			release()
			return nil, err
		}
		h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
		if err != nil {
			release()
			return nil, err
		}
		handles = append(handles, h)
		var tag [2]uint32
		err = windows.GetFileInformationByHandleEx(h, windows.FileAttributeTagInfo, (*byte)(unsafe.Pointer(&tag)), 8)
		if err != nil || tag[0]&windows.FILE_ATTRIBUTE_DIRECTORY == 0 || (tag[0]&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 && tag[1]&^0x0000f000 != 0x9000001a) {
			release()
			return nil, errors.New("jalur induk streaming berubah")
		}
		parent = filepath.Join(parent, parts[i])
	}
	return release, nil
}
