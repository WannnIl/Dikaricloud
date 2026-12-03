package media

import (
	"crypto/sha256"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"dikaricloud/backend/internal/config"
	"dikaricloud/backend/internal/database"
	"dikaricloud/backend/internal/storage"
)

func TestThumbnailFollowsIndexedRevisionAfterRename(t *testing.T) {
	cfg := &config.Config{ConfigDir: t.TempDir(), DataDir: t.TempDir()}
	if err := config.EnsureDirectories(cfg); err != nil {
		t.Fatal(err)
	}
	if err := storage.EnsureUserDirs(cfg.DataDir, "owner"); err != nil {
		t.Fatal(err)
	}
	db, err := database.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO users (id,username,email,display_name,password_hash,created_at,updated_at)
		VALUES ('owner','owner','owner@example.test','Owner','unused','','')`); err != nil {
		t.Fatal(err)
	}
	files := filepath.Join(cfg.UsersDir(), "owner", "files")
	write := func(name string, pixel color.RGBA) string {
		t.Helper()
		p := filepath.Join(files, name)
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		img := image.NewRGBA(image.Rect(0, 0, 2, 2))
		img.Set(0, 0, pixel)
		encodeErr := png.Encode(f, img)
		if err := f.Close(); encodeErr != nil || err != nil {
			t.Fatalf("fixture image: %v, %v", encodeErr, err)
		}
		buf, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("%x", sha256.Sum256(buf))
	}
	original := write("album.png", color.RGBA{R: 255, A: 255})
	if _, err := db.Exec(`INSERT INTO nodes (id,user_id,name,type,rel_path,mime_type,extension,sha256,created_at,updated_at,thumb_status)
		VALUES ('photo','owner','album.png','FILE','album.png','image/png','.png',?,'','','PENDING')`, original); err != nil {
		t.Fatal(err)
	}
	service := &ThumbnailService{db: db, cfg: cfg}
	job := Job{NodeID: "photo", UserID: "owner", Revision: original, MimeType: "image/png", Ext: ".png"}
	if err := os.Rename(filepath.Join(files, "album.png"), filepath.Join(files, "moved.png")); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE nodes SET name='moved.png',rel_path='moved.png' WHERE id='photo'"); err != nil {
		t.Fatal(err)
	}
	write("album.png", color.RGBA{B: 255, A: 255})
	service.process(job)
	f, err := os.Open(service.ThumbPath("photo", original))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := jpeg.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	r, _, b, _ := img.At(0, 0).RGBA()
	if r <= b {
		t.Fatalf("thumbnail should retain the original red pixel, got r=%d b=%d", r, b)
	}
}
