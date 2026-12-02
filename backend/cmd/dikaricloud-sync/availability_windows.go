package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func dispatchStreamFileAction(ctx context.Context, args []string) (bool, error) {
	if len(args) == 0 {
		return false, nil
	}
	action := args[0]
	if action != "availability" && action != "free" && action != "pin" && action != "play" {
		return false, nil
	}
	if len(args) != 2 {
		return true, fmt.Errorf("%w: gunakan %s PATH", errUsage, action)
	}
	inst, err := userInstallation()
	if err != nil {
		return true, err
	}
	cfg, err := inst.load()
	if err != nil {
		return true, fmt.Errorf("buka pengaturan dan hubungkan akun terlebih dahulu: %w", err)
	}
	if cfg.Mode != "stream" {
		return true, errors.New("perintah ini memerlukan mode Stream Files")
	}
	if !managedCloudRoot(cfg.Dir) {
		return true, errors.New("folder Stream Files instalasi ini tidak tersedia")
	}
	target, err := streamItemPath(cfg.Dir, args[1])
	if err != nil {
		return true, err
	}
	if action == "availability" {
		state, err := readStreamItemMetadata(cfg.Dir, target)
		if err != nil {
			return true, err
		}
		switch {
		case state.Pinned && state.Partial:
			fmt.Println("Always Available Offline — menunggu unduhan")
		case state.Pinned:
			fmt.Println("Always Available Offline")
		case state.Partial:
			fmt.Println("Online Only")
		default:
			fmt.Println("Locally Available")
		}
		return true, nil
	}
	if action == "play" {
		address, err := streamPlaybackURL(cfg.Server, cfg.Dir, target)
		if err != nil {
			return true, err
		}
		url, err := windows.UTF16PtrFromString(address)
		if err != nil {
			return true, err
		}
		return true, windows.ShellExecute(0, nil, url, nil, nil, windows.SW_SHOWNORMAL)
	}
	return true, applyStreamItemAction(ctx, target, action)
}

// Only accept the dedicated installed root or its drive-letter alias.
func streamItemPath(root, input string) (string, error) {
	abs, err := filepath.Abs(input)
	if err != nil {
		return "", err
	}
	if vol := filepath.VolumeName(abs); len(vol) == 2 && !strings.EqualFold(vol, filepath.VolumeName(root)) {
		dos, err := currentTarget(vol)
		if err != nil {
			return "", err
		}
		if strings.EqualFold(dos, "\\??\\"+root) {
			abs = filepath.Join(root, strings.TrimLeft(abs[len(vol):], "\\/"))
		}
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil || !safePath(filepath.ToSlash(rel)) {
		return "", errors.New("pilih file atau subfolder di dalam drive streaming Dikaricloud")
	}
	p := root
	for _, part := range strings.Split(rel, string(os.PathSeparator)) {
		p = filepath.Join(p, part)
		info, err := os.Lstat(p)
		if err != nil {
			return "", err
		}
		if reparse(info) {
			state, err := inspectCloudFile(p)
			if err != nil || !state.Placeholder {
				return "", fmt.Errorf("jalur memuat tautan yang tidak dikelola Dikaricloud: %s", p)
			}
		}
	}
	return p, nil
}

// Metadata-only handles leave an online-only item dehydrated.
func readStreamItemMetadata(root, target string) (cloudFileState, error) {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return cloudFileState{}, err
	}
	release, err := lockStreamParents(root, filepath.ToSlash(rel))
	if err != nil {
		return cloudFileState{}, err
	}
	defer release()
	state, err := inspectCloudFile(target)
	if err == nil && !state.Placeholder {
		err = fmt.Errorf("item belum menjadi placeholder Dikaricloud: %s", target)
	}
	return state, err
}

func applyStreamItemAction(ctx context.Context, target, action string) error {
	// GetFinalPathNameByHandle reports the underlying NTFS volume, including
	// when the operation started from a drive letter created by DefineDosDevice.
	volume := filepath.VolumeName(target)
	if len(volume) == 2 {
		dos, err := currentTarget(volume)
		if err != nil {
			return err
		}
		if underlying, mapped := strings.CutPrefix(dos, `\??\`); mapped {
			target = filepath.Join(underlying, strings.TrimLeft(target[len(volume):], `\/`))
		}
	}
	flags := uintptr(0)
	if action == "free" {
		flags = 3 // CF_OPEN_FILE_FLAG_EXCLUSIVE | CF_OPEN_FILE_FLAG_WRITE_ACCESS
	}
	return filepath.WalkDir(target, func(p string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return withCloud(p, flags, func(h uintptr) error {
			state, err := checkedStreamItem(h, p)
			if err != nil {
				return err
			}
			if !state.Placeholder {
				return fmt.Errorf("item belum menjadi placeholder Dikaricloud: %s", p)
			}
			switch action {
			case "pin":
				if err := cloudCall(cfPin, h, 1, 0, 0); err != nil {
					return err
				}
				if !entry.IsDir() && state.Partial {
					return cloudCall(cfHydrate, h, 0, ^uintptr(0), 0, 0)
				}
			case "free":
				if !entry.IsDir() && !state.InSync {
					return fmt.Errorf("tunggu perubahan %s selesai diunggah sebelum melepaskan salinan lokal", p)
				}
				if err := cloudCall(cfPin, h, 2, 0, 0); err != nil {
					return err
				}
				if !entry.IsDir() && state.OnDisk > 0 {
					return cloudCall(cfDehydrate, h, 0, ^uintptr(0), 0, 0)
				}
			}
			return nil
		})
	})
}

var (
	referenceCloud = cloudDLL.NewProc("CfReferenceProtectedHandle")
	releaseCloud   = cloudDLL.NewProc("CfReleaseProtectedHandle")
	rawCloudHandle = cloudDLL.NewProc("CfGetWin32HandleFromProtectedHandle")
)

// Validate the actual handle used by pin, hydration and dehydration. A junction
// or symlink swapped in after enumeration must never redirect a file action.
func checkedStreamItem(protected uintptr, expected string) (cloudFileState, error) {
	var state cloudFileState
	if ok, _, _ := referenceCloud.Call(protected); ok == 0 {
		return state, errors.New("file sedang digunakan, ulangi operasi")
	}
	defer releaseCloud.Call(protected)
	raw, _, _ := rawCloudHandle.Call(protected)
	h := windows.Handle(raw)
	buf := make([]uint16, 512)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
		if err != nil {
			return state, err
		}
		if int(n) >= len(buf) {
			buf = make([]uint16, n+1)
			continue
		}
		resolved := strings.TrimPrefix(windows.UTF16ToString(buf[:n]), `\\?\`)
		if !strings.EqualFold(resolved, expected) {
			return state, fmt.Errorf("jalur %q mengarah ke %q", expected, resolved)
		}
		return inspectCloudHandle(h)
	}
}
