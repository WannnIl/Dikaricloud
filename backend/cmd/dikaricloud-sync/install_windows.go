package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

type setupInput struct {
	Server, User, Dir, Drive, Mode string
	CacheBytes                     int64
	Password, TOTP                 string
}

// Encrypt server identity, sync root and token together. A changed plaintext
// server URL must never redirect a saved bearer token to a different host.
type installedConfig struct {
	Server, User, Dir, Drive, Mode string
	CacheBytes                     int64
	UserID, Token                  string
}

const (
	clientExe    = "dikaricloud-sync.exe"
	sessionFile  = "session.dat"
	statusFile   = "status.txt"
	runKey       = "Software\\Microsoft\\Windows\\CurrentVersion\\Run"
	runName      = "Dikaricloud Sync"
	uninstallKey = "Software\\Microsoft\\Windows\\CurrentVersion\\Uninstall\\DikaricloudSync"
)

type installation struct {
	dir, eventBase string
}

func userInstallation() (installation, error) {
	folder, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		return installation{}, err
	}
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return installation{}, err
	}
	return installation{filepath.Join(folder, "Dikaricloud", "Sync"), "Local\\Dikaricloud.Sync." + u.User.Sid.String()}, nil
}

func (i installation) exe() string { return filepath.Join(i.dir, clientExe) }
func (i installation) objectName(suffix string) *uint16 {
	p, _ := windows.UTF16PtrFromString(i.eventBase + "." + suffix)
	return p
}

func protectPayload(data []byte, encrypt bool) ([]byte, error) {
	if len(data) == 0 || len(data) > 1<<20 {
		return nil, errors.New("data sesi Windows tidak valid")
	}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob
	var err error
	if encrypt {
		err = windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	blob := unsafe.Slice(out.Data, out.Size)
	defer clear(blob)
	return bytes.Clone(blob), nil
}

func (i installation) load() (installedConfig, error) {
	var cfg installedConfig
	f, err := os.Open(filepath.Join(i.dir, sessionFile))
	if err != nil {
		return cfg, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err != nil {
		return cfg, err
	}
	b, err = protectPayload(b, false)
	if err != nil {
		return cfg, fmt.Errorf("sesi tersimpan tidak dapat dibuka. Jalankan pengaturan untuk masuk kembali: %w", err)
	}
	defer clear(b)
	err = json.Unmarshal(b, &cfg)
	if err == nil && (cfg.UserID == "" || cfg.Token == "") {
		err = errors.New("sesi tersimpan belum lengkap")
	}
	return cfg, err
}

func (i installation) save(cfg installedConfig) error {
	b, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	defer clear(b)
	encrypted, err := protectPayload(b, true)
	if err != nil {
		return err
	}
	return replaceFile(filepath.Join(i.dir, sessionFile), bytes.NewReader(encrypted))
}

func replaceFile(path string, reader io.Reader) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".sync-tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = io.Copy(f, reader)
	err = errors.Join(err, f.Sync(), f.Close())
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func readSetupDefaults() setupInput {
	i, err := userInstallation()
	if err == nil {
		if c, err := i.load(); err == nil {
			return setupInput{Server: c.Server, User: c.User, Dir: c.Dir, Drive: c.Drive, Mode: c.Mode, CacheBytes: c.CacheBytes}
		}
	}
	home, _ := os.UserHomeDir()
	return setupInput{Dir: filepath.Join(home, "Dikaricloud Stream"), Drive: "auto", Mode: "stream", CacheBytes: defaultStreamCache}
}

// Serialize control actions; the background process has its own singleton
// event and must be able to shut down while a control action holds this mutex.
func (i installation) control(action func() error) error {
	h, err := windows.CreateMutex(nil, false, i.objectName("configure"))
	if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return err
	}
	defer windows.CloseHandle(h)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	result, err := windows.WaitForSingleObject(h, 15000)
	if err != nil {
		return err
	}
	if result != windows.WAIT_OBJECT_0 && result != windows.WAIT_ABANDONED {
		return errors.New("pengaturan lain sedang berjalan")
	}
	defer windows.ReleaseMutex(h)
	return action()
}

func installConfigured(ctx context.Context, s setupInput) error {
	i, err := userInstallation()
	if err != nil {
		return err
	}
	if windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("buka pengaturan dari sesi Windows biasa agar drive tampil di File Explorer")
	}
	s.User = strings.TrimSpace(s.User)
	if s.User == "" || s.Password == "" {
		return errors.New("isi nama pengguna dan kata sandi")
	}
	if !filepath.IsAbs(s.Dir) || len(filepath.VolumeName(s.Dir)) != 2 {
		return errors.New("pilih folder khusus di disk lokal, misalnya C:\\Users\\Anda\\Dikaricloud")
	}
	dir := filepath.Clean(s.Dir)
	if insideDir(i.dir, dir) || insideDir(dir, i.dir) {
		return errors.New("pisahkan folder sinkronisasi dari folder instalasi aplikasi")
	}
	drive, err := driveChoice(s.Drive)
	if err != nil {
		return err
	}
	if err := checkSyncOptions(s.Mode, s.CacheBytes); err != nil {
		return err
	}
	c, err := newClient(strings.TrimSpace(s.Server))
	if err != nil {
		return err
	}
	uid, err := c.login(ctx, s.User, s.Password, func() (string, error) {
		if strings.TrimSpace(s.TOTP) == "" {
			return "", errors.New("masukkan kode autentikasi dua faktor, lalu hubungkan kembali")
		}
		return strings.TrimSpace(s.TOTP), nil
	})
	if err != nil {
		return err
	}
	defer c.http.CloseIdleConnections()
	cfg := installedConfig{Server: c.base, User: s.User, UserID: uid, Token: c.token, Dir: dir, Drive: drive, Mode: s.Mode, CacheBytes: s.CacheBytes}
	err = i.control(func() error { return i.configure(cfg) })
	if err != nil {
		logoutSaved(cfg)
	}
	return err
}

func insideDir(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

func logoutSaved(cfg installedConfig) {
	c, err := newClient(cfg.Server)
	if err != nil || cfg.Token == "" {
		return
	}
	defer c.http.CloseIdleConnections()
	c.token = cfg.Token
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	_ = c.json(ctx, "POST", "/auth/logout", nil, nil)
}

func (i installation) configure(cfg installedConfig) (result error) {
	old, err := i.load()
	hadOld := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		// A broken/foreign DPAPI blob is recoverable with a fresh login.
		old = installedConfig{}
	}
	wasRunning, err := i.running()
	if err != nil {
		return err
	}
	if err = i.stopAndRelease(); err != nil {
		return err
	}
	stored, registered, newExe := false, false, false
	defer func() {
		if result == nil {
			return
		}
		// If startup timed out, wait for cleanup before restoring the prior config.
		if e := i.stop(); e != nil {
			result = errors.Join(result, e)
			return
		}
		if stored && cfg.Mode == "stream" && (!hadOld || !strings.EqualFold(old.Dir, cfg.Dir)) {
			result = errors.Join(result, detachInstalledStream(cfg.Dir))
		}
		if stored {
			if hadOld {
				result = errors.Join(result, i.save(old))
			} else {
				result = errors.Join(result, removeIfPresent(filepath.Join(i.dir, sessionFile)))
			}
		}
		if !hadOld && registered {
			result = errors.Join(result, i.registration(false))
		}
		if newExe && !hadOld {
			result = errors.Join(result, removeIfPresent(i.exe()))
		}
		if wasRunning && hadOld {
			result = errors.Join(result, i.start())
		}
	}()
	d, err := openModeDisk(cfg.Dir, cfg.Mode)
	if err != nil {
		return err
	}
	var fsName [32]uint16
	err = windows.GetVolumeInformationByHandle(windows.Handle(d.lock.Fd()), nil, 0, nil, nil, nil, &fsName[0], uint32(len(fsName)))
	if err == nil && !strings.EqualFold(windows.UTF16ToString(fsName[:]), "NTFS") {
		err = errors.New("pilih folder sinkronisasi pada disk NTFS")
	}
	if err == nil {
		_, err = d.load(cfg.Server, cfg.UserID, "")
	}
	d.close()
	if err != nil {
		return err
	}
	if err = os.MkdirAll(i.dir, 0700); err != nil {
		return err
	}
	current, err := os.Executable()
	if err != nil {
		return err
	}
	if !strings.EqualFold(filepath.Clean(current), i.exe()) {
		f, err := os.Open(current)
		if err != nil {
			return err
		}
		_, statErr := os.Stat(i.exe())
		err = replaceFile(i.exe(), f)
		f.Close()
		if err != nil {
			return fmt.Errorf("gagal memperbarui aplikasi. Tutup jendela pengaturan lain lalu coba lagi: %w", err)
		}
		newExe = errors.Is(statErr, os.ErrNotExist)
	}
	if err = i.save(cfg); err != nil {
		return err
	}
	stored = true
	registered = true
	if err = i.registration(true); err != nil {
		return err
	}
	if err = i.start(); err != nil {
		return err
	}
	if hadOld && old.Mode == "stream" && !strings.EqualFold(old.Dir, cfg.Dir) {
		if err := detachInstalledStream(old.Dir); err != nil {
			return err
		}
	}
	if hadOld && old.Token != cfg.Token {
		logoutSaved(old)
	}
	return nil
}

func (i installation) registration(install bool) error {
	err := i.registerAt(install, registry.CURRENT_USER, runKey, uninstallKey)
	if !install {
		err = errors.Join(err, i.playbackMenu(registry.CURRENT_USER, playbackKey, "", ""))
	}
	return err
}

func (i installation) registerAt(install bool, parent registry.Key, runPath, uninstallPath string) error {
	if !install {
		k, err := registry.OpenKey(parent, runPath, registry.QUERY_VALUE|registry.SET_VALUE)
		if err == nil {
			v, _, e := k.GetStringValue(runName)
			if e == nil && v == windows.ComposeCommandLine([]string{i.exe(), "agent"}) {
				err = k.DeleteValue(runName)
			} else if e != nil && !errors.Is(e, registry.ErrNotExist) {
				err = e
			}
			k.Close()
		}
		if errors.Is(err, registry.ErrNotExist) {
			err = nil
		}
		e := registry.DeleteKey(parent, uninstallPath)
		if errors.Is(e, registry.ErrNotExist) {
			e = nil
		}
		return errors.Join(err, e)
	}
	k, _, err := registry.CreateKey(parent, runPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	err = k.SetStringValue(runName, windows.ComposeCommandLine([]string{i.exe(), "agent"}))
	k.Close()
	if err != nil {
		return err
	}
	k, _, err = registry.CreateKey(parent, uninstallPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return errors.Join(
		k.SetStringValue("DisplayName", "Dikaricloud Sync"),
		k.SetStringValue("DisplayIcon", i.exe()),
		k.SetStringValue("Publisher", "Dikaricloud"),
		k.SetStringValue("InstallLocation", i.dir),
		k.SetStringValue("ModifyPath", windows.ComposeCommandLine([]string{i.exe(), "setup"})),
		k.SetStringValue("UninstallString", windows.ComposeCommandLine([]string{i.exe(), "uninstall"})),
	)
}

func (i installation) running() (bool, error) {
	h, err := windows.OpenEvent(windows.SYNCHRONIZE, false, i.objectName("stop"))
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, windows.CloseHandle(h)
}

func (i installation) stop() error {
	h, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, i.objectName("stop"))
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return nil
	}
	if err != nil {
		return err
	}
	err = windows.SetEvent(h)
	windows.CloseHandle(h)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		active, err := i.running()
		if err != nil || !active {
			return err
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("proses sinkronisasi belum selesai berhenti. Coba lagi sebentar")
}

func (i installation) start() error {
	if _, err := os.Stat(filepath.Join(i.dir, sessionFile)); errors.Is(err, os.ErrNotExist) {
		return errors.New("buka pengaturan untuk memasang dan menghubungkan akun terlebih dahulu")
	} else if err != nil {
		return err
	}
	active, err := i.running()
	if err != nil || active {
		return err
	}
	proc := exec.Command(i.exe(), "agent")
	proc.Dir = i.dir
	proc.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW, HideWindow: true}
	if err = proc.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- proc.Wait() }()
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	tick := time.NewTicker(75 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-done:
			return fmt.Errorf("gagal memulai sinkronisasi. %s", i.statusText())
		case <-timer.C:
			return errors.New("klien belum melaporkan siap. Periksa status sinkronisasi")
		case <-tick.C:
			h, e := windows.OpenEvent(windows.SYNCHRONIZE, false, i.objectName("ready"))
			if errors.Is(e, windows.ERROR_FILE_NOT_FOUND) {
				continue
			}
			if e != nil {
				return e
			}
			status, e := windows.WaitForSingleObject(h, 0)
			windows.CloseHandle(h)
			if e != nil {
				return e
			}
			if status == windows.WAIT_OBJECT_0 {
				return nil
			}
		}
	}
}

func (i installation) statusText() string {
	f, err := os.Open(filepath.Join(i.dir, statusFile))
	if err != nil {
		return ""
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, 4096))
	return strings.TrimSpace(string(b))
}
func (i installation) setStatus(s string) {
	_ = replaceFile(filepath.Join(i.dir, statusFile), strings.NewReader(s))
}

type readyCallback struct{}
type syncResultCallback struct{}

func installedReady(ctx context.Context, location string) {
	if fn, ok := ctx.Value(readyCallback{}).(func(string)); ok {
		fn(location)
	}
}

func installedSyncResult(ctx context.Context, location string, err error) {
	if fn, ok := ctx.Value(syncResultCallback{}).(func(string, error)); ok {
		fn(location, err)
	}
}

func scanStatus(location string, err error) string {
	var network net.Error
	var problem *apiError
	var names *streamNameConflict
	switch {
	case errors.As(err, &names):
		return names.Error() + " Item lain tetap disinkronkan."
	case err == nil:
		return "Pemindaian terakhir selesai. Lokasi: " + location
	case errors.As(err, &network):
		return "Server tidak dapat dihubungi. Klien akan mencoba lagi. Lokasi: " + location
	case errors.As(err, &problem):
		return fmt.Sprintf("Server mengembalikan HTTP %d. Klien akan mencoba lagi. Lokasi: %s", problem.status, location)
	default:
		return "Pemindaian belum selesai. Periksa folder atau konflik file; klien akan mencoba lagi. Lokasi: " + location
	}
}

func runInstalled(ctx context.Context) error {
	i, err := userInstallation()
	if err != nil {
		return err
	}
	return i.run(ctx, playbackKey)
}

func (i installation) run(parent context.Context, menuKey string) (result error) {
	stop, err := windows.CreateEvent(nil, 1, 0, i.objectName("stop"))
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		windows.CloseHandle(stop)
		return nil
	}
	if err != nil {
		return err
	}
	defer windows.CloseHandle(stop)
	ready, err := windows.CreateEvent(nil, 1, 0, i.objectName("ready"))
	if err != nil {
		if ready != 0 {
			windows.CloseHandle(ready)
		}
		return err
	}
	defer windows.CloseHandle(ready)
	defer func() {
		if result == nil {
			i.setStatus("Sinkronisasi dihentikan.")
			return
		}
		var problem *apiError
		if errors.As(result, &problem) && (problem.status == 401 || problem.status == 403) {
			i.setStatus("Akses ditolak atau sesi berakhir. Buka pengaturan Dikaricloud dan masuk kembali.")
			return
		}
		if errors.As(result, &problem) {
			i.setStatus(fmt.Sprintf("Sinkronisasi berhenti. Server mengembalikan HTTP %d.", problem.status))
			return
		}
		// Initialization errors are local (folder/account binding, drive letter,
		// or DPAPI); network response bodies are never persisted.
		i.setStatus("Sinkronisasi berhenti. " + result.Error())
	}()
	cfg, err := i.load()
	if err != nil {
		return err
	}
	c, err := newClient(cfg.Server)
	if err != nil {
		return err
	}
	defer c.http.CloseIdleConnections()
	c.token = cfg.Token
	ctx, cancel := context.WithCancel(parent)
	finished := make(chan struct{})
	go func() { windows.WaitForSingleObject(stop, windows.INFINITE); cancel(); close(finished) }()
	defer func() { windows.SetEvent(stop); <-finished; cancel() }()
	ctx = context.WithValue(ctx, readyCallback{}, func(location string) {
		root := cfg.Dir
		if cfg.Mode != "stream" {
			root = ""
		}
		if err := i.playbackMenu(registry.CURRENT_USER, menuKey, root, location); err != nil {
			log.Printf("Menu pemutaran video Explorer: %v", err)
		}
		i.setStatus("Lokasi sinkronisasi: " + location)
		_ = windows.SetEvent(ready)
	})
	var lastStatus string
	ctx = context.WithValue(ctx, syncResultCallback{}, func(location string, err error) {
		next := scanStatus(location, err)
		if next != lastStatus {
			i.setStatus(next)
			lastStatus = next
		}
	})
	if err := checkSyncOptions(cfg.Mode, cfg.CacheBytes); err != nil {
		return err
	}
	if cfg.Mode == "stream" {
		return runStream(ctx, c, cfg.Dir, cfg.UserID, "", cfg.Drive, time.Minute, cfg.CacheBytes)
	}
	return runConnected(ctx, c, cfg.Dir, cfg.UserID, "", cfg.Drive, time.Minute, false)
}

func startInstalled() error {
	i, err := userInstallation()
	if err != nil {
		return err
	}
	return i.control(i.start)
}

func (i installation) stopAndRelease() error {
	if err := i.stop(); err != nil {
		return err
	}
	cfg, err := i.load()
	if err != nil {
		// A clean uninstall must also work if Windows cannot decrypt the config.
		return nil
	}
	_, err = os.Lstat(filepath.Join(cfg.Dir, privateDir, driveMarker))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	d, err := openModeDisk(cfg.Dir, cfg.Mode)
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		// A separate foreground sync owns this folder and its drive.
		return nil
	}
	if err != nil {
		return err
	}
	defer d.close()
	return releaseRecordedDrive(d.r.Name())
}

func stopInstalled() error {
	i, err := userInstallation()
	if err != nil {
		return err
	}
	return i.control(i.stopAndRelease)
}
func installedStatus() (string, error) {
	i, err := userInstallation()
	if err != nil {
		return "", err
	}
	if _, err = os.Stat(filepath.Join(i.dir, sessionFile)); errors.Is(err, os.ErrNotExist) {
		return "Belum terpasang.", nil
	} else if err != nil {
		return "", err
	}
	active, err := i.running()
	if err != nil {
		return "", err
	}
	if active {
		return strings.TrimSpace("Proses sinkronisasi aktif. " + i.statusText()), nil
	}
	last := i.statusText()
	if strings.HasPrefix(last, "Lokasi sinkronisasi:") {
		last = ""
	}
	return strings.TrimSpace("Proses sinkronisasi tidak berjalan. " + last), nil
}

func removeIfPresent(path string) error {
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func uninstallInstalled() error {
	i, err := userInstallation()
	if err != nil {
		return err
	}
	return i.control(func() error {
		if err := i.stopAndRelease(); err != nil {
			return err
		}
		cfg, _ := i.load()
		if cfg.Mode == "stream" {
			if err := detachInstalledStream(cfg.Dir); err != nil {
				return err
			}
		}
		if err := i.registration(false); err != nil {
			return err
		}
		if err := removeIfPresent(filepath.Join(i.dir, sessionFile)); err != nil {
			return err
		}
		if cfg.Token != "" {
			logoutSaved(cfg)
		}
		if err := removeIfPresent(filepath.Join(i.dir, statusFile)); err != nil {
			return err
		}
		err := removeIfPresent(i.exe())
		if err != nil {
			active, e := os.Executable()
			if e != nil || !strings.EqualFold(active, i.exe()) {
				return err
			}
			return i.removeAfterExit()
		}
		// A non-empty directory may contain the user's own files.
		if e := os.Remove(i.dir); e != nil && !errors.Is(e, os.ErrNotExist) && !errors.Is(e, windows.ERROR_DIR_NOT_EMPTY) {
			return e
		}
		return nil
	})
}

// Windows typically holds an executing image open. A short-lived hidden helper
// waits for this exact process and removes only the installed executable.
func (i installation) removeAfterExit() error {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	const script = "$p=Get-Process -Id ([int]$env:DIKARI_EXIT_PID) -ErrorAction SilentlyContinue; if ($p -and !$p.WaitForExit(120000)) {exit 1}; if (!(Test-Path -LiteralPath $env:DIKARI_SESSION_PATH)) {Remove-Item -LiteralPath $env:DIKARI_REMOVE_EXE -Force}"
	cmd := exec.Command(filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW, HideWindow: true}
	cmd.Dir = system
	cmd.Env = append(os.Environ(), fmt.Sprintf("DIKARI_EXIT_PID=%d", os.Getpid()), "DIKARI_REMOVE_EXE="+i.exe(), "DIKARI_SESSION_PATH="+filepath.Join(i.dir, sessionFile))
	if err = cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
