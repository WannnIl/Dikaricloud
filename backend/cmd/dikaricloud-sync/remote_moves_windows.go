package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Move the original NTFS entry when the server moves a node. Its pin, cached
// bytes, and the pin preferences of its children then follow the stable node ID.
func (s *streamCatalog) applyRemoteMoves(remote map[string]node, local map[string]fs.FileInfo, ids map[string]record, blocked, guarded map[string]bool) (bool, error) {
	byID := make(map[string]string, len(remote))
	for p, n := range remote {
		byID[n.ID] = p
	}
	var sources []string
	currentPath := make(map[string]string)
	movedID := make(map[string]string)
	for p, old := range s.state.Files {
		if dest, ok := byID[old.ID]; ok && dest != p && local[p] != nil {
			sources = append(sources, p)
			movedID[p] = old.ID
			currentPath[old.ID] = p
		}
	}
	sort.Strings(sources) // Move parent folders before their children.
	changed := false
	var firstErr error
	for _, original := range sources {
		src := currentPath[movedID[original]]
		old, ok := s.state.Files[src]
		if !ok {
			continue
		}
		dest := byID[old.ID]
		if dest == "" || dest == src {
			continue
		}
		var err error
		if guarded[src] || guarded[dest] || blocked[src] || blocked[dest] {
			err = errConflict
		} else if local[dest] != nil || s.state.Files[dest].ID != "" {
			err = fmt.Errorf("lokasi tujuan sudah terisi: %w", errConflict)
		} else if ids[src] != old {
			err = fmt.Errorf("identitas lokal berubah: %w", errConflict)
		} else {
			err = s.moveStreamEntry(src, dest, old, streamRecord(remote[dest]))
		}
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("pindah lokal %q ke %q: %w", src, dest, err)
			}
			// Keep both sides of the move while the destination is in use, the
			// source is dirty, or a new destination parent awaits projection.
			for p := range local {
				if streamUnder(p, src) || streamUnder(p, dest) {
					blocked[p] = true
				}
			}
			for p := range remote {
				if streamUnder(p, src) || streamUnder(p, dest) {
					blocked[p] = true
				}
			}
			continue
		}
		transferStreamPaths(s.state.Files, src, dest, func(p string, r record) record {
			currentPath[r.ID] = p
			return r
		})
		transferStreamPaths(local, src, dest, nil)
		transferStreamPaths(ids, src, dest, nil)
		changed = true
	}
	return changed, firstErr
}

func (s *streamCatalog) moveStreamEntry(src, dest string, expected, remoteRevision record) error {
	from, err := lockStreamParents(s.root, src)
	if err != nil {
		return err
	}
	defer from()
	to, err := lockStreamParents(s.root, dest)
	if err != nil {
		return err
	}
	defer to()
	old, err := windows.UTF16PtrFromString(filepath.Join(s.root, filepath.FromSlash(src)))
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(old, windows.DELETE|windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	cs, err := inspectCloudHandle(h)
	if err != nil {
		return err
	}
	if !cs.Placeholder || string(cs.Identity) != string(streamID(expected)) {
		return fmt.Errorf("identitas placeholder berubah: %w", errConflict)
	}
	// Creating or restoring a child makes a directory out of sync. Moving the
	// same directory entry preserves all of its children, including local edits.
	// A rename of the same server revision can carry local changes to the new
	// path. Reconciliation there still uploads with the original revision guard.
	if !expected.Folder && !cs.InSync && remoteRevision != expected {
		return fmt.Errorf("perubahan lokal menunggu sinkronisasi: %w", errConflict)
	}
	name, err := windows.UTF16FromString(filepath.Join(s.root, filepath.FromSlash(dest)))
	if err != nil {
		return err
	}
	name = name[:len(name)-1]
	// FILE_RENAME_INFO: ReplaceIfExists=false, RootDirectory=NULL, then the
	// byte length and inline UTF-16 path. The provider supports 64-bit Windows.
	if unsafe.Sizeof(uintptr(0)) != 8 {
		return errors.New("Stream Files memerlukan Windows 64-bit")
	}
	info := make([]byte, 20+len(name)*2)
	binary.LittleEndian.PutUint32(info[16:20], uint32(len(name)*2))
	for i, c := range name {
		binary.LittleEndian.PutUint16(info[20+2*i:], c)
	}
	return windows.SetFileInformationByHandle(h, windows.FileRenameInfo, &info[0], uint32(len(info)))
}
