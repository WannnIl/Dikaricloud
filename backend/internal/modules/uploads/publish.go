package uploads

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"dikaricloud/backend/internal/media"
	"dikaricloud/backend/internal/modules/nodes"
	"dikaricloud/backend/internal/pkg/id"
	"dikaricloud/backend/internal/storage"
)

type destination struct {
	id  *string
	rel string
}

type publisher struct {
	s             *Service
	ctx           context.Context
	tx            *sql.Tx
	userID, now   string
	folders       map[string]destination
	undo          []func()
	jobs          []media.Job
	replaced      string
	linkedStaging []string
}

func (s *Service) beginPublish(ctx context.Context, userID string) (*publisher, error) {
	// Acquire SQLite's writer lock before reading sibling names, receipts and quota.
	// Using an explicit transaction lifetime also keeps rollback compensation under the lock.
	tx, err := s.db.BeginTx(context.WithoutCancel(ctx), nil)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE users SET used_bytes = used_bytes WHERE id = ?", userID); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	return &publisher{s: s, ctx: ctx, tx: tx, userID: userID, now: time.Now().UTC().Format(time.RFC3339),
		folders: make(map[string]destination)}, nil
}

func (p *publisher) rewind(mark int) {
	for i := len(p.undo) - 1; i >= mark; i-- {
		p.undo[i]()
	}
	p.undo = p.undo[:mark]
}

func (p *publisher) close() {
	p.rewind(0)
	_ = p.tx.Rollback()
}

func (p *publisher) commit() error {
	if err := p.ctx.Err(); err != nil {
		return err
	}
	if err := p.tx.Commit(); err != nil {
		return err
	}
	p.undo = nil
	for _, temp := range p.linkedStaging {
		_ = os.Remove(temp)
	}
	if p.replaced != "" && p.s.thumbs != nil {
		p.s.thumbs.DeleteThumb(p.replaced)
	}
	for _, job := range p.jobs {
		if p.s.thumbs != nil {
			p.s.thumbs.Enqueue(job)
		}
	}
	return nil
}

func (p *publisher) parent(parentID *string) (destination, error) {
	if parentID == nil || *parentID == "" {
		return destination{}, nil
	}
	var rel, kind string
	err := p.tx.QueryRowContext(p.ctx, "SELECT rel_path, type FROM nodes WHERE id=? AND user_id=? AND is_trashed=0", *parentID, p.userID).Scan(&rel, &kind)
	if errors.Is(err, sql.ErrNoRows) {
		return destination{}, nodes.ErrNodeNotFound
	}
	if err == nil && kind != "FOLDER" {
		return destination{}, nodes.ErrNotAFolder
	}
	return destination{id: parentID, rel: rel}, err
}

const siblingQuery = `SELECT id, type, rel_path FROM nodes
	WHERE user_id=? AND COALESCE(parent_id,'ROOT')=COALESCE(?,'ROOT') AND name=? COLLATE NOCASE AND is_trashed=0`

func (p *publisher) folder(parent destination, name string) (destination, error) {
	rel := path.Join(parent.rel, name)
	if folder, ok := p.folders[rel]; ok {
		return folder, nil
	}
	var nodeID, kind, existingRel string
	err := p.tx.QueryRowContext(p.ctx, siblingQuery, p.userID, parent.id, name).Scan(&nodeID, &kind, &existingRel)
	switch {
	case err == nil:
		if kind != "FOLDER" {
			return destination{}, nodes.ErrNotAFolder
		}
	case errors.Is(err, sql.ErrNoRows):
		nodeID, existingRel = id.NewUUID(), rel
		disk, err := storage.ResolveUserFile(p.s.cfg.DataDir, p.userID, rel)
		if err != nil {
			return destination{}, err
		}
		if err := os.Mkdir(disk, 0o750); err != nil {
			if !os.IsExist(err) {
				return destination{}, err
			}
			info, err := os.Stat(disk)
			if err != nil || !info.IsDir() {
				return destination{}, nodes.ErrNameConflict
			}
		} else {
			p.undo = append(p.undo, func() { _ = os.Remove(disk) })
		}
		if _, err := p.tx.ExecContext(p.ctx, `INSERT INTO nodes
			(id,user_id,parent_id,name,type,rel_path,mime_type,created_at,updated_at)
			VALUES(?,?,?,?,'FOLDER',?,'inode/directory',?,?)`, nodeID, p.userID, parent.id, name, rel, p.now, p.now); err != nil {
			return destination{}, err
		}
	default:
		return destination{}, err
	}
	folder := destination{id: &nodeID, rel: existingRel}
	p.folders[rel] = folder
	return folder, nil
}

// installUpload keeps the independently writable staging inode until commit
// when a hard link is used. A rolled-back session can safely receive chunks.
func (p *publisher) installUpload(file stagedFile, rel, disk string) error {
	if p.s.cfg.SmartDedupEnabled {
		linked, err := storage.LinkVerifiedUpload(p.ctx, p.tx, p.s.cfg.DataDir, p.userID, rel, disk, file.sha256, file.Size, file.prepared)
		if err != nil {
			return err
		}
		if linked {
			p.linkedStaging = append(p.linkedStaging, file.tempPath)
			p.undo = append(p.undo, func() { _ = os.Remove(disk) })
			return nil
		}
	}
	if err := storage.AtomicMove(file.tempPath, disk); err != nil {
		return err
	}
	p.undo = append(p.undo, func() { _ = storage.AtomicMove(disk, file.tempPath) })
	return nil
}

// publishNew reserves a unique destination on disk without replacing a sibling.
// The staged source is restored if any later database operation fails.
func (p *publisher) publishNew(parent destination, desired string, file stagedFile) (string, error) {
	name, err := nodes.FindUniqueSiblingName(p.ctx, p.tx, p.userID, parent.id, desired, "")
	if err != nil {
		return "", err
	}
	rel := path.Join(parent.rel, name)
	disk, err := storage.ResolveUserFile(p.s.cfg.DataDir, p.userID, rel)
	if err != nil {
		return "", err
	}
	placeholder, err := os.OpenFile(disk, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if os.IsExist(err) {
		return "", nodes.ErrNameConflict
	}
	if err != nil {
		return "", err
	}
	if err := placeholder.Close(); err != nil {
		_ = os.Remove(disk)
		return "", err
	}
	if err := p.installUpload(file, rel, disk); err != nil {
		_ = os.Remove(disk)
		return "", err
	}
	nodeID := id.NewUUID()
	_, err = p.tx.ExecContext(p.ctx, `INSERT INTO nodes
			(id,user_id,parent_id,name,type,rel_path,size_bytes,mime_type,extension,sha256,created_at,updated_at)
			VALUES(?,?,?,?,'FILE',?,?,?,?,?,?,?)`, nodeID, p.userID, parent.id, name, rel, file.Size, file.mime, file.ext, file.sha256, p.now, p.now)
	if err != nil {
		return "", err
	}
	p.jobs = append(p.jobs, media.Job{NodeID: nodeID, UserID: p.userID, RelPath: rel, MimeType: file.mime, Ext: file.ext})
	return nodeID, nil
}

func (p *publisher) replaceExisting(parent destination, name string, file stagedFile) (string, string, error) {
	var nodeID, rel string
	var oldSize int64
	err := p.tx.QueryRowContext(p.ctx, `SELECT id,rel_path,size_bytes FROM nodes WHERE user_id=?
		AND COALESCE(parent_id,'ROOT')=COALESCE(?,'ROOT') AND name=? COLLATE NOCASE AND is_trashed=0 AND type='FILE'`, p.userID, parent.id, name).Scan(&nodeID, &rel, &oldSize)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	if err := nodes.ChargeQuota(p.ctx, p.tx, p.userID, file.Size-oldSize); err != nil {
		return "", "", err
	}
	disk, err := storage.ResolveUserFile(p.s.cfg.DataDir, p.userID, rel)
	if err != nil {
		return "", "", err
	}
	// A sibling backup also works when the staging directory is on another filesystem.
	tmp, err := os.CreateTemp(filepath.Dir(disk), ".replace-*")
	if err != nil {
		return "", "", err
	}
	backup := tmp.Name()
	if err := tmp.Close(); err != nil {
		_ = os.Remove(backup)
		return "", "", err
	}
	if err := os.Rename(disk, backup); err != nil {
		_ = os.Remove(backup)
		return "", "", err
	}
	p.undo = append(p.undo, func() { _ = os.Rename(backup, disk) })
	if err := p.installUpload(file, rel, disk); err != nil {
		return "", "", err
	}
	_, err = p.tx.ExecContext(p.ctx, `UPDATE nodes SET size_bytes=?, mime_type=?,extension=?,sha256=?,thumb_status='NONE',updated_at=? WHERE id=?`,
		file.Size, file.mime, file.ext, file.sha256, p.now, nodeID)
	if err != nil {
		return "", "", err
	}
	p.replaced = nodeID
	p.jobs = append(p.jobs, media.Job{NodeID: nodeID, UserID: p.userID, RelPath: rel, MimeType: file.mime, Ext: file.ext})
	return nodeID, backup, nil
}

func (p *publisher) receipt(key, fingerprint string) (string, error) {
	var nodeID, existing string
	err := p.tx.QueryRowContext(p.ctx, `SELECT node_id, fingerprint FROM upload_receipts WHERE user_id=? AND request_key=?`, p.userID, key).Scan(&nodeID, &existing)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err == nil && fingerprint != existing {
		return "", errReceiptMismatch
	}
	return nodeID, err
}

func (p *publisher) remember(key, fingerprint, nodeID string) error {
	expires := time.Now().UTC().Add(7 * 24 * time.Hour).Format(time.RFC3339)
	_, err := p.tx.ExecContext(p.ctx, `INSERT INTO upload_receipts(user_id,request_key,fingerprint,node_id,expires_at)
		VALUES(?,?,?,?,?)`, p.userID, key, fingerprint, nodeID, expires)
	return err
}

func (s *Service) storeBatch(ctx context.Context, userID string, m batchManifest) ([]batchResult, error) {
	p, err := s.beginPublish(ctx, userID)
	if err != nil {
		return nil, err
	}
	defer p.close()
	root, err := p.parent(m.ParentID)
	if err != nil {
		return nil, err
	}
	results := make([]batchResult, 0, len(m.Files))
	for _, file := range m.Files {
		mark := len(p.undo)
		if _, err := p.tx.ExecContext(ctx, "SAVEPOINT batch_file"); err != nil {
			return nil, err
		}
		nodeID, err := p.storeEntry(root, file)
		item := batchResult{ID: file.ID, NodeID: nodeID}
		if err != nil {
			switch {
			case errors.Is(err, nodes.ErrQuotaExceeded), errors.Is(err, nodes.ErrNameConflict), errors.Is(err, nodes.ErrNotAFolder),
				errors.Is(err, storage.ErrInvalidName), errors.Is(err, storage.ErrPathTraversal), errors.Is(err, errReceiptMismatch):
				item.Error = err.Error()
			default:
				return nil, err
			}
			if _, err := p.tx.ExecContext(ctx, "ROLLBACK TO batch_file"); err != nil {
				return nil, err
			}
			p.rewind(mark)
			clear(p.folders)
		}
		if _, err := p.tx.ExecContext(ctx, "RELEASE batch_file"); err != nil {
			return nil, err
		}
		results = append(results, item)
	}
	if err := p.commit(); err != nil {
		return nil, err
	}
	return results, nil
}

func (p *publisher) storeEntry(parent destination, file stagedFile) (string, error) {
	if strings.HasPrefix(file.RelativePath, "/") || strings.HasPrefix(file.RelativePath, `\`) || filepath.IsAbs(file.RelativePath) {
		return "", storage.ErrPathTraversal
	}
	parts, err := storage.SplitCleanRelPath(file.RelativePath)
	if err != nil {
		return "", err
	}
	if len(parts) == 0 || len(parts) > 128 {
		return "", storage.ErrInvalidName
	}
	parentID := ""
	if parent.id != nil {
		parentID = *parent.id
	}
	fingerprint := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%t\x00%s", parentID, file.RelativePath, file.Directory, file.sha256))))
	key := "batch-" + file.ID
	if nodeID, err := p.receipt(key, fingerprint); err != nil || nodeID != "" {
		return nodeID, err
	}
	if err := nodes.ChargeQuota(p.ctx, p.tx, p.userID, file.Size); err != nil {
		return "", err
	}
	dirs := parts[:len(parts)-1]
	if file.Directory {
		dirs = parts
	}
	for _, name := range dirs {
		parent, err = p.folder(parent, name)
		if err != nil {
			return "", err
		}
	}
	var nodeID string
	if file.Directory {
		nodeID = *parent.id
	} else {
		name := parts[len(parts)-1]
		file.mime, file.ext = storage.DetectMimeAndExt(file.tempPath, name)
		nodeID, err = p.publishNew(parent, name, file)
		if err != nil {
			return "", err
		}
	}
	return nodeID, p.remember(key, fingerprint, nodeID)
}
