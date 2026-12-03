package storage

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var (
	ErrArchiveBusy = errors.New("server sedang sibuk memproses unduhan arsip lain, silakan coba beberapa saat lagi")
	zipStreamSlots = make(chan struct{}, 3)
)

const zipChunkWriteTimeout = 60 * time.Second

// AcquireZipSlot bounds concurrent on-the-fly ZIP compression to protect CPU and disk I/O.
func AcquireZipSlot(ctx context.Context) (func(), error) {
	timer := time.NewTimer(250 * time.Millisecond)
	defer timer.Stop()
	select {
	case zipStreamSlots <- struct{}{}:
		var once sync.Once
		return func() {
			once.Do(func() { <-zipStreamSlots })
		}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, ErrArchiveBusy
	}
}

type ZipEntry struct {
	Open        func() (*os.File, error)
	ArchiveName string
	IsDir       bool
}

// StreamZip writes exactly the catalog entries authorized by the caller.
func StreamZip(ctx context.Context, w io.Writer, entries []ZipEntry) error {
	var rc *http.ResponseController
	if rw, ok := w.(http.ResponseWriter); ok {
		rc = http.NewResponseController(rw)
		defer func() { _ = rc.SetWriteDeadline(time.Time{}) }()
	}

	zw := zip.NewWriter(w)

	buf := make([]byte, 128*1024)

	for _, e := range entries {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		if e.IsDir {
			if rc != nil {
				_ = rc.SetWriteDeadline(time.Now().Add(zipChunkWriteTimeout))
			}
			hdr := &zip.FileHeader{Name: strings.TrimSuffix(e.ArchiveName, "/") + "/", Method: zip.Store}
			if _, err := zw.CreateHeader(hdr); err != nil {
				return err
			}
		} else if err := addFileToZip(ctx, zw, rc, e, buf); err != nil {
			return err
		}
	}
	if rc != nil {
		_ = rc.SetWriteDeadline(time.Now().Add(zipChunkWriteTimeout))
	}
	return zw.Close()
}

func addFileToZip(ctx context.Context, zw *zip.Writer, rc *http.ResponseController, e ZipEntry, buf []byte) error {
	f, err := e.Open()
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return errors.New("entri arsip bukan file biasa")
	}
	hdr, err := zip.FileInfoHeader(fi)
	if err != nil {
		return err
	}
	hdr.Name = e.ArchiveName
	if isAlreadyCompressedExt(filepath.Ext(e.ArchiveName)) {
		hdr.Method = zip.Store
	} else {
		hdr.Method = zip.Deflate
	}

	if rc != nil {
		_ = rc.SetWriteDeadline(time.Now().Add(zipChunkWriteTimeout))
	}
	writer, err := zw.CreateHeader(hdr)
	if err != nil {
		return err
	}

	return copyWithContext(ctx, writer, f, rc, buf)
}

func copyWithContext(ctx context.Context, dst io.Writer, src io.Reader, rc *http.ResponseController, buf []byte) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		nr, rerr := src.Read(buf)
		if nr > 0 {
			if rc != nil {
				_ = rc.SetWriteDeadline(time.Now().Add(zipChunkWriteTimeout))
			}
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
