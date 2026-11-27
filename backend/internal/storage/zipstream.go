package storage

import (
	"archive/zip"
	"context"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

type ZipEntry struct {
	DiskPath    string
	ArchiveName string
	IsDir       bool
}

// StreamZip writes multiple files and directories recursively to w without buffering archives in RAM.
func StreamZip(ctx context.Context, w io.Writer, entries []ZipEntry) error {
	zw := zip.NewWriter(w)
	defer zw.Close()

	usedRootNames := make(map[string]int, len(entries))
	buf := make([]byte, 128*1024)

	for _, e := range entries {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		rootName := deduplicateZipName(e.ArchiveName, usedRootNames)
		if e.IsDir {
			if err := addDirToZip(ctx, zw, e.DiskPath, rootName, buf); err != nil {
				return err
			}
		} else {
			if err := addFileToZip(ctx, zw, e.DiskPath, rootName, buf); err != nil {
				return err
			}
		}
	}
	return zw.Close()
}

func deduplicateZipName(name string, seen map[string]int) string {
	key := strings.ToLower(name)
	count := seen[key]
	seen[key] = count + 1
	if count == 0 {
		return name
	}
	ext := path.Ext(name)
	base := strings.TrimSuffix(name, ext)
	return base + " (" + itoa(count) + ")" + ext
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func addDirToZip(ctx context.Context, zw *zip.Writer, diskDir, archivePrefix string, buf []byte) error {
	dirEntries, err := os.ReadDir(diskDir)
	if err != nil {
		return err
	}
	if len(dirEntries) == 0 {
		hdr := &zip.FileHeader{
			Name:     strings.TrimSuffix(archivePrefix, "/") + "/",
			Method:   zip.Store,
			Modified: time.Now().UTC(),
		}
		_, err := zw.CreateHeader(hdr)
		return err
	}
	for _, de := range dirEntries {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		fullPath := filepath.Join(diskDir, de.Name())
		fi, err := os.Lstat(fullPath)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 {
			continue
		}
		nextArchive := archivePrefix + "/" + de.Name()
		if fi.IsDir() {
			if err := addDirToZip(ctx, zw, fullPath, nextArchive, buf); err != nil {
				return err
			}
		} else {
			if err := addFileToZip(ctx, zw, fullPath, nextArchive, buf); err != nil {
				return err
			}
		}
	}
	return nil
}

func addFileToZip(ctx context.Context, zw *zip.Writer, diskFile, archivePath string, buf []byte) error {
	fi, err := os.Lstat(diskFile)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	hdr, err := zip.FileInfoHeader(fi)
	if err != nil {
		return err
	}
	hdr.Name = strings.ReplaceAll(archivePath, "\\", "/")
	if isAlreadyCompressedExt(filepath.Ext(diskFile)) {
		hdr.Method = zip.Store
	} else {
		hdr.Method = zip.Deflate
	}

	writer, err := zw.CreateHeader(hdr)
	if err != nil {
		return err
	}
	f, err := os.Open(diskFile)
	if err != nil {
		return err
	}
	defer f.Close()

	return copyWithContext(ctx, writer, f, buf)
}

func copyWithContext(ctx context.Context, dst io.Writer, src io.Reader, buf []byte) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		nr, rerr := src.Read(buf)
		if nr > 0 {
			nw, werr := dst.Write(buf[:nr])
			if werr != nil {
				return werr
			}
			if nw != nr {
				return io.ErrShortWrite
			}
		}
		if rerr != nil {
			if rerr == io.EOF {
				return nil
			}
			return rerr
		}
	}
}

func isAlreadyCompressedExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".mp4", ".mkv", ".webm", ".mov", ".avi", ".m4v",
		".mp3", ".flac", ".aac", ".ogg", ".m4a", ".opus",
		".jpg", ".jpeg", ".png", ".webp", ".gif", ".avif", ".heic",
		".zip", ".rar", ".7z", ".gz", ".tgz", ".bz2", ".xz", ".zst",
		".pdf", ".docx", ".xlsx", ".pptx", ".apk":
		return true
	default:
		return false
	}
}
