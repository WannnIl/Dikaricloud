package media

import (
	"context"
	"database/sql"
	"errors"
	"image"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/disintegration/imaging"
	_ "golang.org/x/image/webp"

	"dikaricloud/backend/internal/config"
	"dikaricloud/backend/internal/storage"
)

type Job struct {
	NodeID   string
	UserID   string
	RelPath  string
	MimeType string
	Ext      string
}

type ThumbnailService struct {
	db         *sql.DB
	cfg        *config.Config
	jobs       chan Job
	wg         sync.WaitGroup
	stopOnce   sync.Once
	stopCh     chan struct{}
	hasFFmpeg  bool
	ffmpegPath string
}

func NewThumbnailService(db *sql.DB, cfg *config.Config) *ThumbnailService {
	ts := &ThumbnailService{
		db:     db,
		cfg:    cfg,
		jobs:   make(chan Job, 256),
		stopCh: make(chan struct{}),
	}
	if cfg.FFmpegEnabled {
		if p, err := exec.LookPath(cfg.FFmpegBin); err == nil {
			ts.hasFFmpeg = true
			ts.ffmpegPath = p
		}
	}
	for i := 0; i < cfg.ThumbnailWorkers; i++ {
		ts.wg.Add(1)
		go ts.worker()
	}
	return ts
}

func (ts *ThumbnailService) Stop() {
	ts.stopOnce.Do(func() {
		close(ts.stopCh)
		ts.wg.Wait()
	})
}

func (ts *ThumbnailService) ThumbPath(nodeID string) string {
	return filepath.Join(ts.cfg.ThumbsDir(), nodeID+".jpg")
}

func (ts *ThumbnailService) DeleteThumb(nodeID string) {
	_ = os.Remove(ts.ThumbPath(nodeID))
}

func (ts *ThumbnailService) CopyThumb(srcNodeID, dstNodeID string) {
	src := ts.ThumbPath(srcNodeID)
	if _, err := os.Stat(src); err == nil {
		_ = storage.CopyPath(src, ts.ThumbPath(dstNodeID))
	}
}

func (ts *ThumbnailService) Enqueue(j Job) bool {
	kind := storage.IsThumbnailSupported(j.MimeType, j.Ext, ts.hasFFmpeg)
	if kind == "" {
		return false
	}
	_, _ = ts.db.Exec("UPDATE nodes SET thumb_status = 'PENDING' WHERE id = ?", j.NodeID)
	select {
	case ts.jobs <- j:
		return true
	default:
		// Queue full; mark NONE so it doesn't stay stuck in PENDING forever
		_, _ = ts.db.Exec("UPDATE nodes SET thumb_status = 'NONE' WHERE id = ?", j.NodeID)
		return false
	}
}

func (ts *ThumbnailService) worker() {
	defer ts.wg.Done()
	for {
		select {
		case <-ts.stopCh:
			return
		case job := <-ts.jobs:
			ts.process(job)
		}
	}
}

func (ts *ThumbnailService) process(job Job) {
	srcPath, err := storage.ResolveUserFile(ts.cfg.DataDir, job.UserID, job.RelPath)
	if err != nil {
		ts.setStatus(job.NodeID, "FAILED")
		return
	}
	if _, err := os.Stat(srcPath); err != nil {
		ts.setStatus(job.NodeID, "FAILED")
		return
	}

	kind := storage.IsThumbnailSupported(job.MimeType, job.Ext, ts.hasFFmpeg)
	dstPath := ts.ThumbPath(job.NodeID)

	switch kind {
	case "image":
		if err := generateImageThumb(srcPath, dstPath); err != nil {
			ts.setStatus(job.NodeID, "FAILED")
			return
		}
		ts.setStatus(job.NodeID, "READY")
	case "video":
		if !ts.hasFFmpeg {
			ts.setStatus(job.NodeID, "NONE")
			return
		}
		if err := ts.generateVideoThumb(srcPath, dstPath); err != nil {
			ts.setStatus(job.NodeID, "FAILED")
			return
		}
		ts.setStatus(job.NodeID, "READY")
	default:
		ts.setStatus(job.NodeID, "NONE")
	}
}

func (ts *ThumbnailService) setStatus(nodeID, status string) {
	_, _ = ts.db.Exec("UPDATE nodes SET thumb_status = ? WHERE id = ?", status, nodeID)
}

func generateImageThumb(srcPath, dstPath string) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()
	cfg, _, err := image.DecodeConfig(src)
	if err != nil {
		return err
	}
	// Check dimensions before the decoder allocates the full image for a preview.
	const maxPixels = 24_000_000
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxPixels/cfg.Height {
		return errors.New("resolusi gambar melebihi batas thumbnail")
	}
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return err
	}
	img, err := imaging.Decode(src, imaging.AutoOrientation(true))
	if err != nil {
		return err
	}
	thumb := imaging.Fit(img, 480, 480, imaging.Lanczos)
	return imaging.Save(thumb, dstPath, imaging.JPEGQuality(82))
}

func (ts *ThumbnailService) generateVideoThumb(srcPath, dstPath string) error {
	for _, seek := range []string{"00:00:01", "00:00:00"} {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		cmd := exec.CommandContext(
			ctx,
			ts.ffmpegPath,
			"-y",
			"-nostdin",
			"-protocol_whitelist", "file",
			"-format_whitelist", "mov,mp4,m4a,3gp,3g2,mj2,matroska,webm,avi,asf,flv,mpeg,mpegts,ogg,h264,hevc,av1,ivf",
			"-ss", seek,
			"-i", srcPath,
			"-frames:v", "1",
			"-vf", "scale='min(480,iw)':-2",
			"-q:v", "4",
			dstPath,
		)
		runErr := cmd.Run()
		cancel()
		if fi, err := os.Stat(dstPath); runErr == nil && err == nil && fi.Size() > 0 {
			return nil
		}
		_ = os.Remove(dstPath)
	}
	return os.ErrNotExist
}
