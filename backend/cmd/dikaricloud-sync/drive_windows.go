package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const driveMarker = "mounted-drive"

type driveMapping struct {
	letter string
	target string
	meta   *os.Root
}

func driveChoice(input string) (string, error) {
	s := strings.ToUpper(strings.TrimSpace(input))
	switch s {
	case "", "AUTO":
		return "", nil
	case "OFF":
		return "off", nil
	}
	s = strings.TrimSuffix(s, ":")
	if len(s) != 1 || s[0] < 'D' || s[0] > 'Z' {
		return "", errors.New("gunakan -drive dengan huruf D: sampai Z:, auto, atau off")
	}
	return s + ":", nil
}

// The folder lock serializes clients for one sync root. This mutex also
// serializes drive-letter selection by clients syncing different folders.
func lockDriveLetters() (func(), error) {
	name, _ := windows.UTF16PtrFromString("Local\\Dikaricloud.Sync.DriveLetters")
	h, err := windows.CreateMutex(nil, false, name)
	if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return nil, err
	}
	runtime.LockOSThread()
	status, err := windows.WaitForSingleObject(h, 10000)
	if err != nil || (status != windows.WAIT_OBJECT_0 && status != windows.WAIT_ABANDONED) {
		runtime.UnlockOSThread()
		windows.CloseHandle(h)
		if err != nil {
			return nil, err
		}
		return nil, errors.New("pemilihan huruf drive Windows sedang sibuk")
	}
	return func() {
		windows.ReleaseMutex(h)
		runtime.UnlockOSThread()
		windows.CloseHandle(h)
	}, nil
}

func currentTarget(letter string) (string, error) {
	name, _ := windows.UTF16PtrFromString(letter)
	buf := make([]uint16, 32768)
	n, err := windows.QueryDosDevice(name, &buf[0], uint32(len(buf)))
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return windows.UTF16ToString(buf[:n]), nil
}

// A disconnected persistent network drive can still own a letter even when
// it is absent from the active DOS device namespace.
func rememberedNetworkDrive(letter string) (bool, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, "Network\\"+letter[:1], registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, key.Close()
}

var shellChange = windows.NewLazySystemDLL("shell32.dll").NewProc("SHChangeNotify")

func (m *driveMapping) define(remove bool) error {
	letter, _ := windows.UTF16PtrFromString(m.letter)
	target, err := windows.UTF16PtrFromString(m.target)
	if err != nil {
		return err
	}
	flags := uint32(windows.DDD_RAW_TARGET_PATH)
	event := uintptr(0x100) // SHCNE_DRIVEADD
	if remove {
		flags |= windows.DDD_REMOVE_DEFINITION | windows.DDD_EXACT_MATCH_ON_REMOVE
		event = 0x80 // SHCNE_DRIVEREMOVED
	}
	if err := windows.DefineDosDevice(flags, letter, target); err != nil {
		return err
	}
	path, _ := windows.UTF16PtrFromString(m.letter + "\\")
	shellChange.Call(event, 0x5, uintptr(unsafe.Pointer(path)), 0) // SHCNF_PATHW
	return nil
}

func logonID() (string, error) {
	groups, err := windows.GetCurrentProcessToken().GetTokenGroups()
	if err != nil {
		return "", err
	}
	for _, group := range groups.AllGroups() {
		if group.Attributes&windows.SE_GROUP_LOGON_ID == windows.SE_GROUP_LOGON_ID {
			return group.Sid.String(), nil
		}
	}
	return "", errors.New("drive memerlukan sesi pengguna Windows")
}

func savedDrive(meta *os.Root) (string, error) {
	f, err := meta.Open(driveMarker)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 256))
	if err != nil {
		return "", err
	}
	s, owner, ok := strings.Cut(string(b), "\n")
	if !ok {
		return "", errors.New("catatan drive Windows tidak lengkap")
	}
	id, err := logonID()
	if err != nil || id != owner {
		// Windows drive mappings belong to a logon session. The same letter
		// and folder in another session can be a user's own unrelated mount.
		return "", err
	}
	if parsed, err := driveChoice(s); err != nil || len(s) != 2 || s != parsed {
		return "", errors.New("catatan huruf drive lokal tidak valid")
	}
	return s, nil
}

func recordDrive(meta *os.Root, letter string) error {
	id, err := logonID()
	if err != nil {
		return err
	}
	tmp := filepath.Base(randomName("drive-"))
	f, err := meta.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer meta.Remove(tmp)
	_, writeErr := f.WriteString(letter + "\n" + id)
	if err = errors.Join(writeErr, f.Sync(), f.Close()); err != nil {
		return err
	}
	return meta.Rename(tmp, driveMarker)
}

// Caller holds the sync folder lock and has validated its server/account.
func mountDrive(dir, preferred string) (*driveMapping, error) {
	letter, err := driveChoice(preferred)
	if err != nil || letter == "off" {
		return nil, errors.New("pilih huruf drive yang valid untuk memasang drive")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if len(filepath.VolumeName(abs)) != 2 || filepath.Dir(abs) == abs {
		return nil, errors.New("drive memerlukan subfolder di disk lokal Windows")
	}
	meta, err := os.OpenRoot(filepath.Join(abs, privateDir))
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			meta.Close()
		}
	}()
	unlock, err := lockDriveLetters()
	if err != nil {
		return nil, err
	}
	defer unlock()
	m := &driveMapping{target: "\\??\\" + abs, meta: meta}
	previous, err := savedDrive(meta)
	if err != nil {
		return nil, err
	}
	if previous != "" {
		m.letter = previous
		active, err := currentTarget(previous)
		if err != nil {
			return nil, err
		}
		if strings.EqualFold(active, m.target) && (letter == "" || previous == letter) {
			ok = true
			return m, nil
		}
		// A previous client may have been killed before it released its drive.
		if err := m.detach(); err != nil {
			return nil, err
		}
	}

	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil, err
	}
	for c := byte('Z'); c >= 'D'; c-- {
		name := string(c) + ":"
		if (letter != "" && name != letter) || mask&(1<<(c-'A')) != 0 {
			continue
		}
		active, err := currentTarget(name)
		if err != nil {
			return nil, err
		}
		if active != "" {
			continue
		}
		remembered, err := rememberedNetworkDrive(name)
		if err != nil {
			return nil, err
		}
		if remembered {
			continue
		}
		m.letter = name
		// Record ownership before mounting, so a killed process can recover
		// its own letter without adopting an unrelated SUBST to the same path.
		if err := recordDrive(meta, name); err != nil {
			return nil, err
		}
		if err = m.define(false); err != nil {
			meta.Remove(driveMarker)
			return nil, err
		}
		ok = true
		return m, nil
	}
	if letter != "" {
		return nil, fmt.Errorf("huruf %s sudah dipakai Windows. Pilih huruf lain atau hapus opsi -drive", letter)
	}
	return nil, errors.New("semua huruf drive D: sampai Z: sudah terpakai")
}

func (m *driveMapping) detach() error {
	active, err := currentTarget(m.letter)
	if err != nil {
		return err
	}
	if strings.EqualFold(active, m.target) {
		if err := m.define(true); err != nil {
			return err
		}
	}
	err = m.meta.Remove(driveMarker)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (m *driveMapping) close() error {
	if m.meta == nil {
		return nil
	}
	defer func() { m.meta.Close(); m.meta = nil }()
	unlock, err := lockDriveLetters()
	if err != nil {
		return err
	}
	defer unlock()
	recorded, err := savedDrive(m.meta)
	if err != nil || recorded != m.letter {
		return err
	}
	return m.detach()
}

// Call with the sync folder locked. Only a previous interrupted process can
// have left an active mount recorded for this session.
func releaseRecordedDrive(dir string) error {
	meta, err := os.OpenRoot(filepath.Join(dir, privateDir))
	if err != nil {
		return err
	}
	defer meta.Close()
	unlock, err := lockDriveLetters()
	if err != nil {
		return err
	}
	defer unlock()
	letter, err := savedDrive(meta)
	if err != nil || letter == "" {
		return err
	}
	m := driveMapping{letter: letter, target: "\\??\\" + dir, meta: meta}
	return m.detach()
}
