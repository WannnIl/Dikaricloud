package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unicode/utf8"
)

var (
	ErrInvalidName   = errors.New("nama file atau folder tidak valid")
	ErrPathTraversal = errors.New("akses di luar direktori pengguna ditolak (path traversal)")
)

func EnsureUserDirs(dataDir, userID string) error {
	if strings.TrimSpace(userID) == "" || strings.ContainsAny(userID, `/\..`) {
		return ErrPathTraversal
	}
	filesDir := filepath.Join(dataDir, "users", userID, "files")
	trashDir := filepath.Join(dataDir, "users", userID, "trash")
	if err := os.MkdirAll(filesDir, 0o750); err != nil {
		return fmt.Errorf("create user files dir: %w", err)
	}
	if err := os.MkdirAll(trashDir, 0o750); err != nil {
		return fmt.Errorf("create user trash dir: %w", err)
	}
	return nil
}

// ValidateName strictly validates a single file or folder segment name.
func ValidateName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || name == "." || name == ".." {
		return "", ErrInvalidName
	}
	if !utf8.ValidString(name) || len(name) > 255 {
		return "", ErrInvalidName
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' {
			return "", ErrInvalidName
		}
		if strings.ContainsRune(`<>:"|?*`, r) {
			return "", ErrInvalidName
		}
	}
	// Trailing dots on Windows get silently stripped by Win32 APIs and cause mismatches
	if strings.HasSuffix(name, ".") {
		return "", ErrInvalidName
	}
	if runtime.GOOS == "windows" {
		base := strings.ToUpper(strings.TrimSuffix(name, filepath.Ext(name)))
		switch base {
		case "CON", "PRN", "AUX", "NUL",
			"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
			"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
			return "", ErrInvalidName
		}
	}
	return name, nil
}

// SanitizeUploadSegment normalizes characters like ':' from macOS screenshots before ValidateName.
func SanitizeUploadSegment(raw string) (string, error) {
	replacer := strings.NewReplacer(
		":", "-",
		"<", "_",
		">", "_",
		"\"", "'",
		"|", "-",
		"?", "_",
		"*", "_",
	)
	cleaned := strings.TrimRight(strings.TrimSpace(replacer.Replace(raw)), ".")
	return ValidateName(cleaned)
}

// SplitCleanRelPath splits a browser folder-upload relativePath (e.g. "Photos/2026/img.jpg")
// and validates every segment against traversal.
func SplitCleanRelPath(relPath string) ([]string, error) {
	trimmed := strings.TrimSpace(strings.ReplaceAll(relPath, "\\", "/"))
	trimmed = strings.TrimPrefix(trimmed, "/")
	trimmed = strings.TrimSuffix(trimmed, "/")
	if trimmed == "" {
		return nil, nil
	}
	parts := strings.Split(trimmed, "/")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "." || p == ".." || strings.TrimSpace(p) == "" {
			return nil, ErrPathTraversal
		}
		seg, err := SanitizeUploadSegment(p)
		if err != nil {
			return nil, err
		}
		out = append(out, seg)
	}
	return out, nil
}

// ResolveUserFile resolves a user's relative file path inside /data/users/{userID}/files
// and guarantees the resolved path cannot escape the user's isolated root via .. or symlinks.
func ResolveUserFile(dataDir, userID, relPath string) (string, error) {
	if strings.TrimSpace(userID) == "" || strings.ContainsAny(userID, `/\`) || strings.Contains(userID, "..") {
		return "", ErrPathTraversal
	}
	root := filepath.Join(dataDir, "users", userID, "files")
	return resolveInsideJail(root, relPath)
}

// ResolveUserTrash resolves a trashed item path inside /data/users/{userID}/trash.
func ResolveUserTrash(dataDir, userID, trashKey string) (string, error) {
	if strings.TrimSpace(userID) == "" || strings.ContainsAny(userID, `/\`) || strings.Contains(userID, "..") {
		return "", ErrPathTraversal
	}
	if strings.TrimSpace(trashKey) == "" || strings.ContainsAny(trashKey, `/\`) || trashKey == "." || trashKey == ".." {
		return "", ErrPathTraversal
	}
	root := filepath.Join(dataDir, "users", userID, "trash")
	return resolveInsideJail(root, trashKey)
}

func resolveInsideJail(jailRoot, relPath string) (string, error) {
	absRoot, err := filepath.Abs(jailRoot)
	if err != nil {
		return "", fmt.Errorf("abs root: %w", err)
	}
	if err := os.MkdirAll(absRoot, 0o750); err != nil {
		return "", fmt.Errorf("mkdir jail root: %w", err)
	}
	realRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return "", fmt.Errorf("eval symlinks root: %w", err)
	}

	normRel := strings.ReplaceAll(strings.TrimSpace(relPath), "\\", "/")
	if normRel == "" || normRel == "." || normRel == "/" {
		return realRoot, nil
	}
	for _, seg := range strings.Split(strings.TrimPrefix(normRel, "/"), "/") {
		if seg == "" || seg == "." || seg == ".." || strings.ContainsRune(seg, 0) {
			return "", ErrPathTraversal
		}
	}

	joined := filepath.Clean(filepath.Join(realRoot, filepath.FromSlash(normRel)))
	if !isSubPath(realRoot, joined) {
		return "", ErrPathTraversal
	}

	// Verify existing path ancestors do not contain symlinks escaping realRoot
	if err := verifyNoSymlinkEscape(realRoot, joined); err != nil {
		return "", err
	}

	return joined, nil
}

func isSubPath(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

func verifyNoSymlinkEscape(realRoot, target string) error {
	// Walk from realRoot down to target checking Lstat & EvalSymlinks on every existing segment
	rel, err := filepath.Rel(realRoot, target)
	if err != nil || rel == "." {
		return err
	}
	parts := strings.Split(rel, string(os.PathSeparator))
	curr := realRoot
	for _, p := range parts {
		curr = filepath.Join(curr, p)
		fi, err := os.Lstat(curr)
		if err != nil {
			if os.IsNotExist(err) {
				// Non-existent tail is safe once all existing parents are verified
				return nil
			}
			return err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return ErrPathTraversal
		}
		resolved, err := filepath.EvalSymlinks(curr)
		if err != nil {
			return ErrPathTraversal
		}
		if !isSubPath(realRoot, resolved) {
			return ErrPathTraversal
		}
	}
	return nil
}

// AtomicMove performs an O(1) os.Rename within the same mount point, falling back
// to copy+sync+remove only if src and dst live on different filesystems (EXDEV).
func AtomicMove(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return fmt.Errorf("mkdir parent dst: %w", err)
	}
	err := os.Rename(src, dst)
	if err == nil {
		return nil
	}
	var linkErr *os.LinkError
	if errors.As(err, &linkErr) && errors.Is(linkErr.Err, syscall.EXDEV) {
		if copyErr := CopyPath(src, dst); copyErr != nil {
			_ = os.RemoveAll(dst)
			return copyErr
		}
		return os.RemoveAll(src)
	}
	return err
}

// CopyPath copies a file or directory recursively while refusing symlinks.
func CopyPath(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return ErrPathTraversal
	}
	if info.IsDir() {
		if err := os.MkdirAll(dst, 0o750); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := CopyPath(filepath.Join(src, entry.Name()), filepath.Join(dst, entry.Name())); err != nil {
				return err
			}
		}
		return nil
	}
	return copySingleFile(src, dst)
}

func copySingleFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return err
	}
	buf := make([]byte, 256*1024)
	if _, err := io.CopyBuffer(out, in, buf); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// ComputeFileSHA256 computes a streaming SHA-256 hex digest using a bounded 128 KiB buffer.
func ComputeFileSHA256(diskPath string) (string, error) {
	f, err := os.Open(diskPath)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	buf := make([]byte, 128*1024)
	if _, err := io.CopyBuffer(h, f, buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
