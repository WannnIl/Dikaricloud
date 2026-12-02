package main

import (
	"context"
	"encoding/binary"
	"errors"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	setupUser32     = windows.NewLazySystemDLL("user32.dll")
	setupShell32    = windows.NewLazySystemDLL("shell32.dll")
	setupDialogBox  = setupUser32.NewProc("DialogBoxIndirectParamW")
	setupEndDialog  = setupUser32.NewProc("EndDialog")
	setupGetItem    = setupUser32.NewProc("GetDlgItem")
	setupSetText    = setupUser32.NewProc("SetDlgItemTextW")
	setupGetText    = setupUser32.NewProc("GetDlgItemTextW")
	setupLength     = setupUser32.NewProc("GetWindowTextLengthW")
	setupSend       = setupUser32.NewProc("SendDlgItemMessageW")
	setupEnable     = setupUser32.NewProc("EnableWindow")
	setupPost       = setupUser32.NewProc("PostMessageW")
	setupBrowse     = setupShell32.NewProc("SHBrowseForFolderW")
	setupBrowsePath = setupShell32.NewProc("SHGetPathFromIDListEx")
	setupFree       = windows.NewLazySystemDLL("ole32.dll").NewProc("CoTaskMemFree")
)

const (
	setupSubmit = 1 // IDOK
	setupCancel = 2 // IDCANCEL
	setupServer = 100 + iota
	setupUser
	setupPassword
	setupTOTP
	setupDir
	setupBrowseID
	setupDrive
	setupMode
	setupCache
	setupFeedback
	setupStart
	setupStop
	setupStatus
	setupRemove

	setupComplete = 0x8001 // WM_APP + 1
)

type setupControl struct {
	class, id, x, y, w, h uint16
	style                 uint32
	text                  string
}

// DialogBox supplies native font scaling, keyboard navigation, and access keys.
// DLGTEMPLATE control headers start on DWORD boundaries and use UTF-16 strings.
func setupTemplate(installed bool) []byte {
	const (
		button    = 0x80
		edit      = 0x81
		label     = 0x82
		combo     = 0x85
		tab       = 0x10000
		plainEdit = tab | 0x800000 | 0x80 // border, single-line auto-scroll
	)
	controls := []setupControl{
		{label, 0xffff, 12, 10, 286, 25, 0, "Stream Files mengunduh file saat dibuka. Mirror menyimpan salinan lengkap. Pilih folder kosong untuk mulai streaming."},
		{label, 0xffff, 12, 41, 286, 10, 0, "&Alamat server (HTTPS)"},
		{edit, setupServer, 12, 53, 286, 15, plainEdit, ""},
		{label, 0xffff, 12, 75, 286, 10, 0, "&Username atau email"},
		{edit, setupUser, 12, 87, 286, 15, plainEdit, ""},
		{label, 0xffff, 12, 109, 163, 10, 0, "&Kata sandi"},
		{edit, setupPassword, 12, 121, 163, 15, plainEdit | 0x20, ""}, // ES_PASSWORD
		{label, 0xffff, 183, 109, 115, 10, 0, "Kode &2FA (jika aktif)"},
		{edit, setupTOTP, 183, 121, 115, 15, plainEdit | 0x20, ""},
		{label, 0xffff, 12, 143, 286, 10, 0, "&Folder lokal khusus"},
		{edit, setupDir, 12, 155, 234, 15, plainEdit, ""},
		{button, setupBrowseID, 250, 154, 48, 17, tab, "&Pilih…"},
		{label, 0xffff, 12, 177, 286, 10, 0, "&Drive di This PC"},
		{combo, setupDrive, 12, 189, 286, 90, tab | 0x200000 | 3, ""}, // CBS_DROPDOWNLIST
	}
	controls = append(controls,
		setupControl{label, 0xffff, 12, 211, 175, 10, 0, "&Mode penyimpanan"},
		setupControl{combo, setupMode, 12, 223, 175, 46, tab | 0x200000 | 3, ""},
		setupControl{label, 0xffff, 194, 211, 104, 10, 0, "Cache Stream (MiB)"},
		setupControl{edit, setupCache, 194, 223, 104, 15, plainEdit | 0x2000, ""})
	y := uint16(247)
	if installed {
		controls = append(controls,
			setupControl{button, setupStatus, 12, y, 63, 17, tab, "&Status"},
			setupControl{button, setupStart, 81, y, 68, 17, tab, "&Jalankan"},
			setupControl{button, setupStop, 155, y, 68, 17, tab, "&Hentikan"},
			setupControl{button, setupRemove, 229, y, 69, 17, tab, "&Copot…"},
		)
		y += 27
	}
	submit := "Pasang dan hubungkan"
	if installed {
		submit = "Simpan dan hubungkan"
	}
	controls = append(controls,
		setupControl{label, setupFeedback, 12, y, 286, 12, 0, ""},
		setupControl{button, setupSubmit, 109, y + 17, 121, 19, tab | 1, submit}, // BS_DEFPUSHBUTTON
		setupControl{button, setupCancel, 236, y + 17, 62, 19, tab, "Tutup"},
	)
	b := make([]byte, 0, 2048)
	word := func(x uint16) { b = binary.LittleEndian.AppendUint16(b, x) }
	dword := func(x uint32) { b = binary.LittleEndian.AppendUint32(b, x) }
	wide := func(s string) {
		for _, v := range utf16.Encode([]rune(s)) {
			word(v)
		}
		word(0)
	}
	dword(0x80c808c0) // popup, caption, system menu, DS_CENTER, DS_MODALFRAME, DS_SETFONT
	dword(0)
	for _, v := range []uint16{uint16(len(controls)), 0, 0, 310, y + 46, 0, 0} {
		word(v)
	}
	wide("Dikaricloud · Sinkronisasi PC")
	word(9)
	wide("Segoe UI")
	for _, c := range controls {
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
		dword(c.style | 0x50000000) // WS_CHILD | WS_VISIBLE
		dword(0)
		for _, v := range []uint16{c.x, c.y, c.w, c.h, c.id, 0xffff, c.class} {
			word(v)
		}
		wide(c.text)
		word(0)
	}
	return b
}

func setupWide(s string) *uint16 {
	p, _ := windows.UTF16PtrFromString(strings.ReplaceAll(s, "\x00", ""))
	return p
}

func setupWrite(hwnd, id uintptr, value string) {
	setupSetText.Call(hwnd, id, uintptr(unsafe.Pointer(setupWide(value))))
}

func setupRead(hwnd, id uintptr) string {
	item, _, _ := setupGetItem.Call(hwnd, id)
	length, _, _ := setupLength.Call(item)
	buf := make([]uint16, length+1)
	n, _, _ := setupGetText.Call(hwnd, id, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	s := windows.UTF16ToString(buf[:n])
	clear(buf)
	return s
}

func setupAlert(hwnd uintptr, message string, flags uint32) int32 {
	result, _ := windows.MessageBox(windows.HWND(hwnd), setupWide(message), setupWide("Dikaricloud"), flags)
	return result
}

func setupSelectFolder(hwnd uintptr) {
	type browseInfo struct {
		owner, root     uintptr
		display, title  *uint16
		flags           uint32
		callback, param uintptr
		image           int32
	}
	display := make([]uint16, windows.MAX_PATH)
	info := browseInfo{owner: hwnd, display: &display[0], title: setupWide("Pilih folder lokal khusus untuk Dikaricloud"), flags: 0x51} // BIF_USENEWUI | BIF_RETURNONLYFSDIRS
	pidl, _, _ := setupBrowse.Call(uintptr(unsafe.Pointer(&info)))
	if pidl == 0 {
		return
	}
	defer setupFree.Call(pidl)
	path := make([]uint16, 32768)
	ok, _, _ := setupBrowsePath.Call(pidl, uintptr(unsafe.Pointer(&path[0])), uintptr(len(path)), 0)
	if ok != 0 {
		setupWrite(hwnd, setupDir, windows.UTF16ToString(path))
	}
	runtime.KeepAlive(info)
}

func graphicalSetup() error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err == nil || errors.Is(err, windows.Errno(1)) {
		defer windows.CoUninitialize()
	}
	defaults := readSetupDefaults()
	installed := defaults.User != ""
	template := setupTemplate(installed)
	type outcome struct {
		message string
		err     error
		finish  bool
	}
	results := make(chan outcome, 1)
	var cancel context.CancelFunc
	closing := false

	enableFields := func(hwnd, enable uintptr) {
		for _, id := range []uintptr{setupServer, setupUser, setupPassword, setupTOTP, setupDir, setupBrowseID, setupDrive, setupMode, setupCache, setupSubmit, setupStart, setupStop, setupStatus, setupRemove} {
			control, _, _ := setupGetItem.Call(hwnd, id)
			if control != 0 {
				setupEnable.Call(control, enable)
			}
		}
	}
	run := func(hwnd uintptr, feedback string, task func(context.Context) outcome) {
		ctx, stop := context.WithTimeout(context.Background(), 2*time.Minute)
		cancel = stop
		setupWrite(hwnd, setupFeedback, feedback)
		enableFields(hwnd, 0)
		go func() {
			results <- task(ctx)
			setupPost.Call(hwnd, setupComplete, 0, 0)
		}()
	}

	callback := windows.NewCallback(func(hwnd, msg, wparam, lparam uintptr) uintptr {
		switch msg {
		case 0x0110: // WM_INITDIALOG
			setupWrite(hwnd, setupServer, defaults.Server)
			setupWrite(hwnd, setupUser, defaults.User)
			setupWrite(hwnd, setupDir, defaults.Dir)
			for _, text := range []string{"Mirror (salinan penuh)", "Stream Files (sesuai kebutuhan)"} {
				setupSend.Call(hwnd, setupMode, 0x143, 0, uintptr(unsafe.Pointer(setupWide(text))))
			}
			var modeIndex uintptr
			if defaults.Mode == "stream" {
				modeIndex = 1
			}
			setupSend.Call(hwnd, setupMode, 0x14e, modeIndex, 0)
			cache := defaults.CacheBytes
			if cache <= 0 {
				cache = defaultStreamCache
			}
			setupWrite(hwnd, setupCache, strconv.FormatInt(cache>>20, 10))
			choices := []string{"Otomatis (huruf kosong)", "Hanya folder lokal"}
			for drive := 'D'; drive <= 'Z'; drive++ {
				choices = append(choices, string(drive)+":")
			}
			selection := 0
			for i, text := range choices {
				setupSend.Call(hwnd, setupDrive, 0x143, 0, uintptr(unsafe.Pointer(setupWide(text)))) // CB_ADDSTRING
				if strings.EqualFold(defaults.Drive, text) || (i == 1 && defaults.Drive == "off") {
					selection = i
				}
			}
			setupSend.Call(hwnd, setupDrive, 0x14e, uintptr(selection), 0) // CB_SETCURSEL
			return 1
		case setupComplete:
			var result outcome
			select {
			case result = <-results:
			default:
				return 0
			}
			cancel()
			cancel = nil
			if closing {
				setupEndDialog.Call(hwnd, 1)
				return 1
			}
			if result.err != nil {
				setupAlert(hwnd, result.err.Error(), windows.MB_ICONERROR)
			} else {
				setupAlert(hwnd, result.message, windows.MB_ICONINFORMATION)
				if result.finish {
					setupEndDialog.Call(hwnd, 1)
					return 1
				}
			}
			setupWrite(hwnd, setupFeedback, "")
			enableFields(hwnd, 1)
			return 1
		case 0x0010, 0x0111: // WM_CLOSE, WM_COMMAND
			id := wparam & 0xffff
			if msg == 0x0010 || id == setupCancel {
				if cancel != nil {
					closing = true
					cancel()
				} else {
					setupEndDialog.Call(hwnd, 1)
				}
				return 1
			}
			if cancel != nil || wparam>>16 != 0 {
				return 0
			}
			switch id {
			case setupBrowseID:
				setupSelectFolder(hwnd)
			case setupStatus:
				run(hwnd, "Memeriksa status…", func(context.Context) outcome {
					s, err := installedStatus()
					return outcome{s, err, false}
				})
			case setupStart:
				run(hwnd, "Memulai sinkronisasi…", func(context.Context) outcome {
					return outcome{"Sinkronisasi dimulai di latar belakang.", startInstalled(), false}
				})
			case setupStop:
				run(hwnd, "Menghentikan sinkronisasi…", func(context.Context) outcome {
					return outcome{"Sinkronisasi dihentikan. File lokal tetap tersedia.", stopInstalled(), false}
				})
			case setupRemove:
				const idYes = 6
				if setupAlert(hwnd, "Copot klien Dikaricloud dan hapus koneksi tersimpan dari PC ini? Salinan lokal yang lengkap tetap tersedia. Placeholder online dilepas dari PC. File server tetap tersimpan.", windows.MB_YESNO|windows.MB_DEFBUTTON2|windows.MB_ICONQUESTION) != idYes {
					return 1
				}
				run(hwnd, "Mencopot klien…", func(context.Context) outcome {
					return outcome{"Klien telah dicopot dari PC ini.", uninstallInstalled(), true}
				})
			case setupSubmit:
				in := setupInput{Server: strings.TrimSpace(setupRead(hwnd, setupServer)), User: strings.TrimSpace(setupRead(hwnd, setupUser)), Dir: strings.TrimSpace(setupRead(hwnd, setupDir)), Password: setupRead(hwnd, setupPassword), TOTP: strings.TrimSpace(setupRead(hwnd, setupTOTP))}
				choiceMode, _, _ := setupSend.Call(hwnd, setupMode, 0x147, 0, 0)
				in.Mode = "mirror"
				if choiceMode == 1 {
					in.Mode = "stream"
					n, e := strconv.ParseInt(strings.TrimSpace(setupRead(hwnd, setupCache)), 10, 64)
					if e != nil || n < 1 || n > 1<<30 {
						setupAlert(hwnd, "Masukkan batas cache antara 1 dan 1073741824 MiB.", windows.MB_ICONWARNING)
						return 1
					}
					in.CacheBytes = n << 20
				}
				if in.Server == "" || in.User == "" || in.Dir == "" || in.Password == "" {
					setupAlert(hwnd, "Lengkapi alamat server, username atau email, kata sandi, dan folder lokal.", windows.MB_ICONWARNING)
					return 1
				}
				choice, _, _ := setupSend.Call(hwnd, setupDrive, 0x147, 0, 0) // CB_GETCURSEL
				switch {
				case choice == 1:
					in.Drive = "off"
				case choice >= 2 && choice <= 24:
					in.Drive = string(rune('D')+rune(choice-2)) + ":"
				}
				setupWrite(hwnd, setupPassword, "")
				setupWrite(hwnd, setupTOTP, "")
				run(hwnd, "Menghubungkan akun…", func(ctx context.Context) outcome {
					if err := installConfigured(ctx, in); err != nil {
						return outcome{err: err}
					}
					message := "PC terhubung. Folder lokal: " + in.Dir
					if in.Drive != "off" {
						message += "\nBuka File Explorer → This PC untuk mengakses drive Anda."
					}
					if status, err := installedStatus(); err == nil && status != "" {
						message += "\n\n" + status
					}
					return outcome{message: message, finish: true}
				})
			default:
				return 0
			}
			return 1
		}
		return 0
	})
	result, _, err := setupDialogBox.Call(0, uintptr(unsafe.Pointer(&template[0])), 0, callback, 0)
	runtime.KeepAlive(template)
	if result == ^uintptr(0) || result == 0 {
		return err
	}
	return nil
}
