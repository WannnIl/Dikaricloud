package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"path"
	"sort"
	"strings"
	"time"
)

func (c *client) download(ctx context.Context, d *disk, rel string, n node, expected string) error {
	return c.downloadWithIdleTimeout(ctx, d, rel, n, expected, 2*time.Minute)
}

func (c *client) downloadWithIdleTimeout(ctx context.Context, d *disk, rel string, n node, expected string, timeout time.Duration) error {
	ctx, stop := withDownloadIdleTimeout(ctx, timeout)
	defer stop()
	temp := randomName("download-")
	f, err := d.r.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer d.r.Remove(temp)
	defer f.Close()
	res, err := c.request(ctx, "GET", "/nodes/"+url.PathEscape(n.ID)+"/download", nil, "", -1)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	h := sha256.New()
	written, err := io.CopyN(io.MultiWriter(f, h), &streamProgressReader{ctx: ctx, reader: res.Body, total: n.SizeBytes}, n.SizeBytes)
	if err != nil {
		return err
	}
	var probe [1]byte
	if _, err = res.Body.Read(probe[:]); err != io.EOF || written != n.SizeBytes || hex.EncodeToString(h.Sum(nil)) != n.SHA256 {
		return errors.New("unduhan berubah; coba lagi setelah pemindaian berikutnya")
	}
	if err = errors.Join(f.Sync(), f.Close()); err != nil {
		return err
	}
	return d.install(temp, rel, expected)
}

var errConflict = errors.New("konflik: ganti nama salah satu salinan atau samakan isi kedua file")
var errMirrorInventory = errors.New("gagal memuat manifest Drive")

func mirrorSyncTerminal(err error) bool {
	var problem *apiError
	return errors.As(err, &problem) && (problem.status == 401 ||
		errors.Is(err, errMirrorInventory) && (problem.status == 403 || problem.status == 404))
}

func syncPass(ctx context.Context, c *client, d *disk, s *state) error {
	remote, base, err := c.inventory(ctx, s.Remote)
	if err != nil {
		return fmt.Errorf("%w: %w", errMirrorInventory, err)
	}
	gaps := scanGaps{paths: map[string]bool{}}
	local, err := scanMirrorFiles(d.r.FS(), &gaps)
	if err != nil {
		return err
	}
	names := map[string]bool{}
	for rel := range gaps.paths {
		names[rel] = true
	}
	for rel := range remote {
		names[rel] = true
	}
	for rel := range local {
		names[rel] = true
	}
	// Include remembered paths when comparing case: a case-only rename can
	// otherwise target an existing NTFS entry under its old spelling.
	for rel := range s.Files {
		names[rel] = true
	}
	folded := map[string]string{}
	invalid := map[string]bool{}
	ordered := make([]string, 0, len(names))
	for rel := range names {
		k := strings.ToUpper(rel)
		if other, ok := folded[k]; ok && other != rel {
			invalid[other] = true
			invalid[rel] = true
		}
		folded[k] = rel
		if !safePath(rel) {
			invalid[rel] = true
		}
		if n, ok := remote[rel]; ok {
			if n.Type == "FILE" && !validHash(n.SHA256) {
				invalid[rel] = true
			}
			if parent := path.Dir(rel); parent != "." && remote[parent].Type != "FOLDER" {
				invalid[rel] = true
			}
		}
		if i := local[rel]; i != nil && (reparse(i) || (!i.Mode().IsRegular() && !i.IsDir())) {
			invalid[rel] = true
		}
		ordered = append(ordered, rel)
	}
	sort.Strings(ordered)
	dirty := false
	// Process parents before children. Descendants of a missing or conflicting
	// directory remain untouched until the user resolves the directory itself.
	blocked := gaps.paths
	firstErr := gaps.first
	for _, rel := range ordered {
		if ctx.Err() != nil {
			firstErr = ctx.Err()
			break
		}
		if blocked[rel] || blocked[path.Dir(rel)] {
			blocked[rel] = true
			continue
		}
		n := remote[rel]
		i := local[rel]
		old, tracked := s.Files[rel]
		if invalid[rel] {
			issue := fmt.Errorf("item dilewati (nama, tautan, atau metadata tidak kompatibel): %q", rel)
			log.Print(issue)
			if firstErr == nil {
				firstErr = issue
			}
			blocked[rel] = true
			continue
		}
		if i == nil && n.ID == "" {
			delete(s.Files, rel)
			dirty = true
			continue
		}
		if tracked && (i == nil || n.ID == "") {
			log.Printf("Penghapusan sepihak; salinan yang tersisa dipertahankan: %q", rel)
			blocked[rel] = true
			continue
		}
		parentID := s.Remote
		if parent := path.Dir(rel); parent != "." {
			parentID = remote[parent].ID
			if parentID == "" {
				blocked[rel] = true
				continue
			}
		}
		var next record
		var opErr error
		if (i != nil && i.IsDir()) || n.Type == "FOLDER" {
			switch {
			case (i != nil && !i.IsDir()) || (n.ID != "" && n.Type != "FOLDER") || (tracked && !old.Folder):
				opErr = errConflict
			case i == nil:
				opErr = d.r.Mkdir(rel, 0700)
			case n.ID == "":
				opErr = c.json(ctx, "POST", "/nodes/folders", map[string]any{"parentId": parentID, "name": path.Base(rel)}, &n)
				if opErr == nil && (n.ID == "" || n.Type != "FOLDER" || n.RelPath != path.Join(base, rel)) {
					opErr = errors.New("lokasi folder berubah")
				}
				if opErr == nil {
					remote[rel] = n
				}
			}
			next = record{ID: n.ID, Folder: true}
		} else {
			next, opErr = syncFile(ctx, c, d, rel, path.Join(base, rel), parentID, i, n, old)
		}
		if opErr != nil {
			blocked[rel] = true
			log.Printf("%q: %v", rel, opErr)
			if firstErr == nil {
				firstErr = opErr
			}
			var httpErr *apiError
			if errors.As(opErr, &httpErr) && httpErr.status == 401 {
				firstErr = opErr
				break
			}
			continue
		}
		if !tracked || next != old {
			s.Files[rel] = next
			dirty = true
		}
	}
	if dirty {
		if err = d.save(s); err != nil {
			return err
		}
	}
	return firstErr
}
func syncFile(ctx context.Context, c *client, d *disk, rel, full, parent string, local os.FileInfo, n node, old record) (record, error) {
	if old.Folder {
		return record{}, errConflict
	}
	sum := ""
	var f *os.File
	var version localFileVersion
	if local != nil {
		var err error
		f, err = d.openRegular(rel)
		if err != nil {
			return record{}, err
		}
		defer f.Close()
		version = fileVersion(f)
		local, err = f.Stat()
		if err != nil {
			return record{}, err
		}
		if old.Hash != "" && version != (localFileVersion{}) && version == old.LocalVersion &&
			local.Size() == old.Size && local.ModTime().UnixNano() == old.Modified {
			sum = old.Hash
		} else {
			sum, err = digest(f)
			if err != nil {
				return record{}, err
			}
			if version != (localFileVersion{}) && fileVersion(f) != version {
				return record{}, errors.New("file lokal berubah saat diperiksa")
			}
		}
	}
	switch {
	case local == nil || (sum == old.Hash && n.SHA256 != sum && old.ID == n.ID):
		if err := c.download(ctx, d, rel, n, sum); err != nil {
			return record{}, err
		}
		var err error
		local, err = d.r.Lstat(rel)
		if err != nil {
			return record{}, err
		}
		sum = n.SHA256
		// The verified download replaced the file. Fingerprint the new handle on the next pass.
		version = localFileVersion{}
		log.Printf("Diunduh %q", rel)
	case n.ID == "" || (n.SHA256 == old.Hash && n.ID == old.ID && sum != n.SHA256):
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return record{}, err
		}
		var err error
		n, err = c.upload(ctx, f, local.Size(), sum, full, parent, n)
		if err != nil {
			return record{}, err
		}
		log.Printf("Diunggah %q", rel)
	case sum != n.SHA256:
		return record{}, errConflict
	}
	return record{ID: n.ID, Hash: sum, Size: local.Size(), Modified: local.ModTime().UnixNano(), LocalVersion: version}, nil
}
