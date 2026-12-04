package media

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
	Revision string
	MimeType string
	Ext      string
}

type ThumbnailService struct {
	db         *sql.DB
	cfg        *config.Config
	jobs       chan Job
	wake       chan struct{}
	completed  chan thumbnailRevision
	wg         sync.WaitGroup
	stopOnce   sync.Once
	stopCh     chan struct{}
	hasFFmpeg  bool
	ffmpegPath string
}

func NewThumbnailService(db *sql.DB, cfg *config.Config) *ThumbnailService {
	ts := &ThumbnailService{
		db:        db,
		cfg:       cfg,
		jobs:      make(chan Job, 64),
		wake:      make(chan struct{}, 1),
		completed: make(chan thumbnailRevision, cfg.ThumbnailWorkers),
		stopCh:    make(chan struct{}),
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
	ts.wg.Add(1)
	go ts.schedulePending()
	ts.notifyPending()
	return ts
}

func (ts *ThumbnailService) Stop() {
	ts.stopOnce.Do(func() {
		close(ts.stopCh)
		ts.wg.Wait()
	})
}

func (ts *ThumbnailService) ThumbPath(nodeID, revision string) string {
	return filepath.Join(ts.cfg.ThumbsDir(), nodeID, revision+".jpg")
}

func (ts *ThumbnailService) DeleteThumb(nodeID string) error {
	if err := os.Remove(filepath.Join(ts.cfg.ThumbsDir(), nodeID+".jpg")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.RemoveAll(filepath.Join(ts.cfg.ThumbsDir(), nodeID))
}

func (ts *ThumbnailService) Enqueue(j Job) bool {
	if storage.IsThumbnailSupported(j.MimeType, j.Ext, ts.hasFFmpeg) == "" || !ts.setStatus(j, "PENDING") {
		return false
	}
	ts.notifyPending()
	return true
}

func (ts *ThumbnailService) notifyPending() {
	select {
	case ts.wake <- struct{}{}:
	default:
	}
}

type thumbnailRevision struct{ node, sha string }

func (j Job) key() thumbnailRevision {
	return thumbnailRevision{j.NodeID, j.Revision}
}

// SQLite retains the backlog. One scheduler owns the in-flight set so queued and
// running jobs cannot be selected twice.
func (ts *ThumbnailService) schedulePending() {
	defer ts.wg.Done()
	retry := time.NewTicker(30 * time.Second)
	defer retry.Stop()
	scheduled := make(map[thumbnailRevision]bool)
	for {
		select {
		case <-ts.stopCh:
			return
		case job := <-ts.completed:
			delete(scheduled, job)
		case <-ts.wake:
		case <-retry.C:
		}
		space := cap(ts.jobs) - len(ts.jobs)
		if space < cap(ts.jobs)/2 {
			continue
		}
		jobs, err := ts.pendingPage(space + len(scheduled))
		if err != nil {
			continue
		}
		for _, j := range jobs {
			key := j.key()
			if scheduled[key] {
				continue
			}
			if space == 0 {
				break
			}
			select {
			case <-ts.stopCh:
				return
			case ts.jobs <- j:
				scheduled[key] = true
				space--
			}
		}
	}
}

func (ts *ThumbnailService) pendingPage(limit int) ([]Job, error) {
	rows, err := ts.db.Query(`SELECT id,user_id,sha256,mime_type,extension FROM nodes
		WHERE type='FILE' AND thumb_status='PENDING' ORDER BY rowid LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	jobs := make([]Job, 0, limit)
	for rows.Next() {
		var j Job
		if err := rows.Scan(&j.NodeID, &j.UserID, &j.Revision, &j.MimeType, &j.Ext); err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

func (ts *ThumbnailService) worker() {
	defer ts.wg.Done()
	for {
		select {
		case <-ts.stopCh:
			return
		default:
		}
		select {
		case <-ts.stopCh:
			return
		case job := <-ts.jobs:
			ts.process(job)
			select {
			case ts.completed <- job.key():
			case <-ts.stopCh:
				return
			}
		}
	}
}

func (ts *ThumbnailService) process(job Job) {
	kind := storage.IsThumbnailSupported(job.MimeType, job.Ext, ts.hasFFmpeg)
	if kind == "" {
		ts.setStatus(job, "NONE")
		return
	}

	// Linux passes the already-open file to FFmpeg. Other platforms use a
	// private hard link to preserve seeking without copying the media.
	var snapshot string
	if kind == "video" && runtime.GOOS != "linux" {
		work, err := os.MkdirTemp(ts.cfg.UploadsDir(), "thumb-")
		if err != nil {
			ts.setStatus(job, "FAILED")
			return
		}
		defer os.RemoveAll(work)
		snapshot = filepath.Join(work, "source")
	}
	var src *os.File
	err := storage.WithIndexedFile(context.Background(), ts.db, ts.cfg.DataDir, job.UserID, job.NodeID, job.Revision, "", true, func(p string) error {
		if snapshot != "" && os.Link(p, snapshot) == nil {
			return nil
		}
		var openErr error
		src, openErr = os.Open(p)
		return openErr
	})
	if err != nil {
		ts.setStatus(job, "FAILED")
		return
	}
	if src != nil {
		defer src.Close()
	}

	// Publish a complete JPEG only after confirming the same revision still exists.
	tmp, err := os.CreateTemp(ts.cfg.ThumbsDir(), ".thumb-*.jpg")
	if err != nil {
		ts.setStatus(job, "FAILED")
		return
	}
	out := tmp.Name()
	defer os.Remove(out)
	if err = tmp.Close(); err == nil {
		if kind == "image" {
			err = generateImageThumb(src, out)
		} else {
			var input *os.File
			if snapshot == "" {
				snapshot, input = "/proc/self/fd/3", src
			} else if src != nil {
				err = stageVideoSnapshot(snapshot, src)
			}
			if err == nil {
				err = ts.generateVideoThumb(snapshot, out, input)
			}
		}
	}
	if err == nil {
		err = ts.publish(job, out)
	}
	if err != nil {
		ts.setStatus(job, "FAILED")
	}
}

func (ts *ThumbnailService) publish(j Job, tmp string) error {
	tx, err := ts.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	r, err := tx.Exec("UPDATE nodes SET thumb_status='READY' WHERE id=? AND user_id=? AND sha256=?", j.NodeID, j.UserID, j.Revision)
	if err != nil {
		return err
	}
	if n, err := r.RowsAffected(); err != nil || n != 1 {
		return sql.ErrNoRows
	}
	dst := ts.ThumbPath(j.NodeID, j.Revision)
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		return err
	}
	// Only this node's older cached revisions can be present in this directory.
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if e.Name() != filepath.Base(dst) && !e.IsDir() {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
	_ = os.Remove(filepath.Join(ts.cfg.ThumbsDir(), j.NodeID+".jpg"))
	return tx.Commit()
}

func (ts *ThumbnailService) setStatus(j Job, status string) bool {
	r, err := ts.db.Exec(`UPDATE nodes SET thumb_status=? WHERE id=? AND user_id=? AND sha256=?
		AND (? <> 'PENDING' OR thumb_status IN ('NONE', 'FAILED'))`, status, j.NodeID, j.UserID, j.Revision, status)
	if err != nil {
		return false
	}
	n, err := r.RowsAffected()
	return err == nil && n == 1
}

func generateImageThumb(src *os.File, dstPath string) error {
	if src == nil {
		return fmt.Errorf("file sumber thumbnail tidak tersedia")
	}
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

func stageVideoSnapshot(path string, src *os.File) error {
	const maxSnapshotBytes = 128 << 20
	info, err := src.Stat()
	if err != nil {
		return err
	}
	if info.Size() > maxSnapshotBytes {
		return errors.New("ukuran video melebihi batas thumbnail pada penyimpanan tanpa hard link")
	}
	dst, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	n, err := io.Copy(dst, io.LimitReader(src, maxSnapshotBytes+1))
	if n != info.Size() {
		err = errors.Join(err, errors.New("ukuran sumber thumbnail berubah"))
	}
	return errors.Join(err, dst.Close())
}

func (ts *ThumbnailService) generateVideoThumb(srcPath, dstPath string, input *os.File) error {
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
		if input != nil {
			cmd.ExtraFiles = []*os.File{input}
		}
		runErr := cmd.Run()
		cancel()
		if fi, err := os.Stat(dstPath); runErr == nil && err == nil && fi.Size() > 0 {
			return nil
		}
		_ = os.Remove(dstPath)
	}
	return os.ErrNotExist
}
