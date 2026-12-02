package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"

	"dikaricloud/backend/internal/pkg/id"
)

// A large duplicate is verified before acquiring SQLite's writer lock. Serialize
// equal hash prefixes so concurrent first uploads can find a committed candidate.
var digestLocks [256]sync.Mutex

type PreparedDedup struct {
	lock *sync.Mutex
	file *os.File
	path string
	info os.FileInfo
}

func (p *PreparedDedup) Close() {
	if p == nil {
		return
	}
	if p.file != nil {
		p.file.Close()
	}
	p.lock.Unlock()
}

const largeDedupThreshold = 2 << 20

// Small files (and entire bounded batches) can use the transaction directly.
func PrepareDedup(ctx context.Context, db *sql.DB, dataDir, digest string, size int64) (*PreparedDedup, error) {
	if size <= largeDedupThreshold {
		return nil, nil
	}
	hash, err := hex.DecodeString(digest)
	if err != nil || len(hash) != sha256.Size {
		return nil, errors.New("invalid upload digest")
	}
	p := &PreparedDedup{lock: &digestLocks[hash[0]]}
	p.lock.Lock()
	source, err := dedupSource(ctx, db, dataDir, "", "", digest, size)
	if err != nil {
		p.Close()
		return nil, err
	}
	if source == "" {
		return p, nil
	}
	f, err := openDedupCandidate(source)
	if err != nil {
		return p, nil
	}
	p.file = f
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != size {
		return p, nil
	}
	h := sha256.New()
	if _, err = io.Copy(h, f); err == nil && hex.EncodeToString(h.Sum(nil)) == digest {
		p.path, p.info = source, info
	}
	return p, nil
}

type rowQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func dedupSource(ctx context.Context, db rowQuerier, dataDir, targetOwner, targetRel, digest string, size int64) (string, error) {
	var owner, rel string
	err := db.QueryRowContext(ctx, `SELECT user_id, rel_path FROM nodes
        WHERE sha256=? AND size_bytes=? AND type='FILE' AND is_trashed=0 AND sha256 != ''
        AND NOT (user_id = ? AND rel_path = ?)
        ORDER BY rowid LIMIT 1`, digest, size, targetOwner, targetRel).Scan(&owner, &rel)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	source, err := ResolveUserFile(dataDir, owner, rel)
	if err != nil {
		return "", nil
	}
	return source, nil
}

// A linked candidate is either the pinned, previously verified inode or a
// small file verified here. Fallback always publishes the uploader's bytes.
func LinkVerifiedUpload(ctx context.Context, tx *sql.Tx, dataDir, targetOwner, targetRel, dst, digest string, size int64, prepared *PreparedDedup) (bool, error) {
	if size == 0 || len(digest) != 64 {
		return false, nil
	}
	var source string
	if prepared != nil {
		source = prepared.path
	} else {
		var err error
		source, err = dedupSource(ctx, tx, dataDir, targetOwner, targetRel, digest, size)
		if err != nil {
			return false, err
		}
	}
	if source == "" || source == dst {
		return false, nil
	}
	info, err := os.Lstat(source)
	if err != nil || !info.Mode().IsRegular() || info.Size() != size {
		return false, nil
	}
	// Link first, then verify the actual inode we are about to publish. An
	// obsolete hash in the database must never expose another file's bytes.
	temp := filepath.Join(filepath.Dir(dst), ".dedup-"+id.NewUUID())
	if err := os.Link(source, temp); err != nil {
		return false, nil
	}
	defer os.Remove(temp)
	if prepared != nil {
		linked, err := os.Lstat(temp)
		if err != nil || !os.SameFile(linked, prepared.info) || !linked.ModTime().Equal(prepared.info.ModTime()) || linked.Size() != size {
			return false, nil
		}
	} else if actual, err := ComputeFileSHA256(temp); err != nil || actual != digest {
		return false, nil
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := os.Rename(temp, dst); err != nil {
		return false, nil
	}
	return true, nil
}
