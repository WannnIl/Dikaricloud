package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"
)

const privateDir = ".dikaricloud-sync"

// Device names stay reserved with an extension, including on Windows systems
// where legacy DOS name normalization differs.
var deviceName = regexp.MustCompile(`(?i)^(con|prn|aux|nul|conin\$|conout\$|com[1-9¹²³]|lpt[1-9¹²³])$`)

var shortAlias = regexp.MustCompile("(?i)~[0-9]+(\\.|$)")

func safePath(rel string) bool {
	if !fs.ValidPath(rel) || rel == "." || !utf8.ValidString(rel) {
		return false
	}
	for _, s := range strings.Split(rel, "/") {
		base, _, _ := strings.Cut(s, ".")
		if deviceName.MatchString(strings.TrimRight(base, " ")) {
			return false
		}
		if strings.EqualFold(s, privateDir) || strings.EqualFold(s, "desktop.ini") || strings.EqualFold(s, "thumbs.db") || !filepath.IsLocal(s) || strings.TrimSpace(s) != s || strings.HasSuffix(s, ".") || strings.ContainsAny(s, "<>:\"|?*\\") || shortAlias.MatchString(s) || len(s) > 255 {
			return false
		}
		for _, c := range s {
			if c < 32 || c == 127 {
				return false
			}
		}
	}
	return true
}
func reparse(i os.FileInfo) bool {
	s, ok := i.Sys().(*syscall.Win32FileAttributeData)
	return i.Mode()&os.ModeSymlink != 0 || (ok && s.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0)
}
func randomName(prefix string) string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return privateDir + "/" + prefix + hex.EncodeToString(b[:])
}

type record struct {
	ID, Hash       string
	Size, Modified int64
	Folder         bool
	LocalVersion   localFileVersion `json:",omitzero"`
}

type localFileVersion struct {
	Volume uint64
	ID     [16]byte
	Change int64
}

func fileVersion(f *os.File) localFileVersion {
	var id struct {
		Volume uint64
		ID     [16]byte
	}
	var basic struct {
		Creation, Access, Write, Change int64
		Attributes                      uint32
		_                               uint32
	}
	h := windows.Handle(f.Fd())
	if windows.GetFileInformationByHandleEx(h, windows.FileIdInfo, (*byte)(unsafe.Pointer(&id)), uint32(unsafe.Sizeof(id))) != nil ||
		windows.GetFileInformationByHandleEx(h, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&basic)), uint32(unsafe.Sizeof(basic))) != nil ||
		basic.Change <= 0 || id.ID == [16]byte{} {
		return localFileVersion{}
	}
	return localFileVersion{Volume: id.Volume, ID: id.ID, Change: basic.Change}
}

type state struct {
	Version              int
	Server, User, Remote string
	Files                map[string]record
}
type disk struct {
	r    *os.Root
	lock *os.File
}

func openBaseDisk(dir string, stream bool) (*disk, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if filepath.Dir(abs) == abs {
		return nil, errors.New("pilih subfolder khusus untuk sinkronisasi")
	}
	for p := abs; ; p = filepath.Dir(p) {
		i, err := os.Lstat(p)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if err == nil && (!i.IsDir() || (reparse(i) && !(stream && p == abs && managedCloudRoot(abs)))) {
			return nil, fmt.Errorf("folder biasa diperlukan: %q", p)
		}
		if p == filepath.Dir(p) {
			break
		}
	}
	if err = os.MkdirAll(abs, 0700); err != nil {
		return nil, err
	}
	r, err := os.OpenRoot(abs)
	if err != nil {
		return nil, err
	}
	success := false
	defer func() {
		if !success {
			r.Close()
		}
	}()
	err = r.Mkdir(privateDir, 0700)
	if err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	st, err := r.Lstat(privateDir)
	if err != nil || !st.IsDir() || reparse(st) {
		return nil, errors.New("folder metadata lokal tidak valid")
	}
	lock, err := r.OpenFile(privateDir+"/lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = windows.LockFileEx(windows.Handle(lock.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{}); err != nil {
		lock.Close()
		return nil, fmt.Errorf("folder sedang dipakai klien lain: %w", err)
	}
	success = true
	return &disk{r, lock}, nil
}
func (d *disk) close() { d.lock.Close(); d.r.Close() }
func (d *disk) load(server, user, remote string) (*state, error) {
	s := &state{Version: 1, Server: server, User: user, Remote: remote, Files: map[string]record{}}
	f, err := d.r.Open(privateDir + "/state.json")
	if errors.Is(err, os.ErrNotExist) {
		return s, d.save(s)
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	s = &state{}
	if err = json.NewDecoder(f).Decode(s); err != nil {
		return nil, err
	}
	if s.Server != server || s.User != user || s.Remote != remote || s.Version != 1 || s.Files == nil {
		return nil, errors.New("folder lokal telah terhubung ke akun, server, atau folder Drive lain")
	}
	return s, nil
}
func (d *disk) save(s *state) error {
	tmp := randomName("index-")
	f, err := d.r.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer d.r.Remove(tmp)
	if err = errors.Join(json.NewEncoder(f).Encode(s), f.Sync(), f.Close()); err != nil {
		return err
	}
	return d.r.Rename(tmp, privateDir+"/state.json")
}

// An unreadable subtree is unknown, so its absence must never drive reconciliation.
type scanGaps struct {
	paths map[string]bool
	first error
}

func (g *scanGaps) skip(rel string, entry fs.DirEntry, err error) error {
	if rel == "." {
		return err
	}
	g.paths[rel] = true
	if g.first == nil {
		g.first = fmt.Errorf("gagal memindai %q: %w", rel, err)
	}
	if entry != nil && entry.IsDir() {
		return fs.SkipDir
	}
	return nil
}

func scanMirrorFiles(root fs.FS, gaps *scanGaps) (map[string]os.FileInfo, error) {
	local := map[string]os.FileInfo{}
	err := fs.WalkDir(root, ".", func(rel string, e fs.DirEntry, err error) error {
		if err != nil {
			return gaps.skip(rel, e, err)
		}
		if rel == "." {
			return nil
		}
		if strings.EqualFold(e.Name(), privateDir) || strings.EqualFold(e.Name(), "desktop.ini") || strings.EqualFold(e.Name(), "thumbs.db") {
			if e.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		i, err := e.Info()
		if err != nil {
			return gaps.skip(rel, e, err)
		}
		local[rel] = i
		if (!safePath(rel) || reparse(i)) && e.IsDir() {
			return fs.SkipDir
		}
		return nil
	})
	return local, err
}
func (d *disk) openRegular(rel string) (*os.File, error) {
	i, err := d.r.Lstat(rel)
	if err != nil {
		return nil, err
	}
	if reparse(i) || !i.Mode().IsRegular() {
		return nil, fmt.Errorf("bukan file biasa: %q", rel)
	}
	f, err := d.r.Open(rel)
	if err != nil {
		return nil, err
	}
	var meta windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &meta); err != nil || meta.NumberOfLinks != 1 {
		f.Close()
		return nil, fmt.Errorf("file tertaut atau tidak dapat diperiksa: %q", rel)
	}
	return f, nil
}
func digest(f *os.File) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func (d *disk) hash(rel string) (string, error) {
	f, err := d.openRegular(rel)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return digest(f)
}

// Publish without replacing an unexpected local file. Move an old version aside so
// the exact bytes displaced can be checked, even if a writer changed it mid-download.
func (d *disk) install(tmp, rel, expected string) error {
	backup := ""
	if expected != "" {
		backup = privateDir + "/recovery/" + rel
		if err := d.r.MkdirAll(filepath.Dir(backup), 0700); err != nil {
			return err
		}
		if _, err := d.r.Lstat(backup); !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("periksa salinan pemulihan di %q sebelum melanjutkan", backup)
		}
		if err := d.r.Rename(rel, backup); err != nil {
			return err
		}
		actual, err := d.hash(backup)
		if err != nil || actual != expected {
			if err = d.r.Link(backup, rel); err != nil {
				return fmt.Errorf("salinan lokal disimpan di %q: %w", backup, err)
			}
			if err = d.r.Remove(backup); err != nil {
				return err
			}
			return fmt.Errorf("isi lokal berubah selama pengunduhan: %q", rel)
		}
	}
	if err := d.r.Link(tmp, rel); err != nil {
		if backup != "" {
			if restoreErr := d.r.Link(backup, rel); restoreErr != nil {
				return fmt.Errorf("salinan lokal disimpan di %q: %w", backup, err)
			}
			if restoreErr := d.r.Remove(backup); restoreErr != nil {
				return restoreErr
			}
		}
		return err
	}
	if backup != "" {
		return d.r.Remove(backup)
	}
	return nil
}
