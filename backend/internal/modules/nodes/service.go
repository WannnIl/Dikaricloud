package nodes

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"dikaricloud/backend/internal/config"
	"dikaricloud/backend/internal/media"
	"dikaricloud/backend/internal/pkg/id"
	"dikaricloud/backend/internal/pkg/response"
	"dikaricloud/backend/internal/storage"
)

var (
	ErrNodeNotFound  = errors.New("file atau folder tidak ditemukan")
	ErrNameConflict  = errors.New("nama file atau folder sudah digunakan di lokasi ini")
	ErrNotAFolder    = errors.New("target bukan merupakan folder")
	ErrCyclicMove    = errors.New("tidak dapat memindahkan folder ke dalam dirinya sendiri atau subfoldernya")
	ErrQuotaExceeded = errors.New("kuota penyimpanan Anda tidak mencukupi")
)

type Node struct {
	ID                string  `json:"id"`
	UserID            string  `json:"userId"`
	ParentID          *string `json:"parentId"`
	Name              string  `json:"name"`
	Type              string  `json:"type"`
	RelPath           string  `json:"relPath"`
	SizeBytes         int64   `json:"sizeBytes"`
	MimeType          string  `json:"mimeType"`
	Extension         string  `json:"extension"`
	SHA256            string  `json:"sha256"`
	IsStarred         bool    `json:"isStarred"`
	ThumbStatus       string  `json:"thumbStatus"`
	HasThumbnail      bool    `json:"hasThumbnail"`
	IsShared          bool    `json:"isShared"`
	IsSafeStream      bool    `json:"isSafeStream"`
	IsTextPreviewable bool    `json:"isTextPreviewable"`
	CreatedAt         string  `json:"createdAt"`
	UpdatedAt         string  `json:"updatedAt"`
}

type Breadcrumb struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type ListParams struct {
	UserID    string
	ParentID  string
	Query     string
	Category  string // "", "folder", "image", "video", "audio", "doc", "archive"
	SortBy    string // "name", "size", "updatedAt", "createdAt"
	SortOrder string // "asc", "desc"
	Page      int
	PageSize  int
}

type ListResult struct {
	Items         []Node       `json:"items"`
	Breadcrumbs   []Breadcrumb `json:"breadcrumbs"`
	CurrentFolder *Node        `json:"currentFolder"`
}

type Service struct {
	db     *sql.DB
	cfg    *config.Config
	thumbs *media.ThumbnailService
}

func NewService(db *sql.DB, cfg *config.Config, thumbs *media.ThumbnailService) *Service {
	return &Service{db: db, cfg: cfg, thumbs: thumbs}
}

func enrichNode(n *Node) {
	n.HasThumbnail = n.ThumbStatus == "READY"
	if n.Type == "FILE" {
		n.IsSafeStream = storage.IsSafeInlineStreamMime(n.MimeType, n.Extension)
		n.IsTextPreviewable = storage.IsTextPreviewable(n.MimeType, n.Extension)
	}
}

func (s *Service) GetActiveNode(ctx context.Context, userID, nodeID string) (*Node, error) {
	var n Node
	var sharedCount, isStarredInt int
	err := s.db.QueryRowContext(ctx, `
		SELECT n.id, n.user_id, n.parent_id, n.name, n.type, n.rel_path, n.size_bytes,
		       n.mime_type, n.extension, n.sha256, n.is_starred, n.thumb_status, n.created_at, n.updated_at,
		       ((SELECT COUNT(1) FROM shares sh WHERE sh.node_id = n.id AND sh.is_active = 1) +
		        (SELECT COUNT(1) FROM user_shares us WHERE us.node_id = n.id)) AS shared_cnt
		FROM nodes n
		WHERE n.id = ? AND n.user_id = ? AND n.is_trashed = 0
	`, nodeID, userID).Scan(
		&n.ID, &n.UserID, &n.ParentID, &n.Name, &n.Type, &n.RelPath, &n.SizeBytes,
		&n.MimeType, &n.Extension, &n.SHA256, &isStarredInt, &n.ThumbStatus, &n.CreatedAt, &n.UpdatedAt,
		&sharedCount,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNodeNotFound
	}
	if err != nil {
		return nil, err
	}
	n.IsStarred = isStarredInt == 1
	n.IsShared = sharedCount > 0
	enrichNode(&n)
	return &n, nil
}

func (s *Service) BuildBreadcrumbs(ctx context.Context, userID string, folder *Node) ([]Breadcrumb, error) {
	crumbs := make([]Breadcrumb, 0)
	curr := folder
	for guard := 0; curr != nil && guard < 64; guard++ {
		crumbs = append(crumbs, Breadcrumb{ID: curr.ID, Name: curr.Name})
		if curr.ParentID == nil || *curr.ParentID == "" {
			break
		}
		parent, err := s.GetActiveNode(ctx, userID, *curr.ParentID)
		if err != nil {
			break
		}
		curr = parent
	}
	for i, j := 0, len(crumbs)-1; i < j; i, j = i+1, j-1 {
		crumbs[i], crumbs[j] = crumbs[j], crumbs[i]
	}
	return crumbs, nil
}

func (s *Service) ListNodes(ctx context.Context, p ListParams) (*ListResult, response.PaginationMeta, error) {
	if p.Page < 1 {
		p.Page = 1
	}
	if p.PageSize < 1 || p.PageSize > 500 {
		p.PageSize = 100
	}

	var currentFolder *Node
	breadcrumbs := make([]Breadcrumb, 0)

	if strings.TrimSpace(p.ParentID) != "" {
		folder, err := s.GetActiveNode(ctx, p.UserID, strings.TrimSpace(p.ParentID))
		if err != nil {
			return nil, response.PaginationMeta{}, err
		}
		if folder.Type != "FOLDER" {
			return nil, response.PaginationMeta{}, ErrNotAFolder
		}
		currentFolder = folder
		breadcrumbs, _ = s.BuildBreadcrumbs(ctx, p.UserID, folder)
	}

	conds := []string{"n.user_id = ?", "n.is_trashed = 0"}
	args := []any{p.UserID}

	hasSearchOrFilter := strings.TrimSpace(p.Query) != "" || strings.TrimSpace(p.Category) != ""
	if !hasSearchOrFilter {
		if currentFolder == nil {
			conds = append(conds, "n.parent_id IS NULL")
		} else {
			conds = append(conds, "n.parent_id = ?")
			args = append(args, currentFolder.ID)
		}
	} else if currentFolder != nil {
		prefix := currentFolder.RelPath + "/"
		conds = append(conds, "SUBSTR(n.rel_path, 1, ?) = ?")
		args = append(args, len(prefix), prefix)
	}

	if q := strings.TrimSpace(p.Query); q != "" {
		conds = append(conds, "INSTR(LOWER(n.name), LOWER(?)) > 0")
		args = append(args, q)
	}

	switch strings.ToLower(strings.TrimSpace(p.Category)) {
	case "starred", "favorites":
		conds = append(conds, "n.is_starred = 1")
	case "folder", "folders":
		conds = append(conds, "n.type = 'FOLDER'")
	case "image", "images":
		conds = append(conds, "n.type = 'FILE' AND n.mime_type LIKE 'image/%'")
	case "video", "videos":
		conds = append(conds, "n.type = 'FILE' AND n.mime_type LIKE 'video/%'")
	case "audio":
		conds = append(conds, "n.type = 'FILE' AND n.mime_type LIKE 'audio/%'")
	case "doc", "docs", "document":
		conds = append(conds, `n.type = 'FILE' AND (
			n.mime_type = 'application/pdf' OR n.mime_type LIKE 'text/%' OR
			n.extension IN ('.doc','.docx','.xls','.xlsx','.ppt','.pptx','.odt','.ods','.md','.txt','.csv','.json','.yaml','.yml')
		)`)
	case "archive", "archives":
		conds = append(conds, "n.type = 'FILE' AND n.extension IN ('.zip','.rar','.7z','.tar','.gz','.tgz','.bz2','.xz')")
	}

	whereSQL := "WHERE " + strings.Join(conds, " AND ")

	var total int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(1) FROM nodes n "+whereSQL, args...).Scan(&total); err != nil {
		return nil, response.PaginationMeta{}, err
	}

	orderCol := "n.name COLLATE NOCASE"
	switch p.SortBy {
	case "size", "sizeBytes":
		orderCol = "n.size_bytes"
	case "updatedAt", "modified":
		orderCol = "n.updated_at"
	case "createdAt":
		orderCol = "n.created_at"
	}
	orderDir := "ASC"
	if strings.EqualFold(p.SortOrder, "desc") {
		orderDir = "DESC"
	}

	orderSQL := fmt.Sprintf("ORDER BY CASE WHEN n.type = 'FOLDER' THEN 0 ELSE 1 END ASC, %s %s", orderCol, orderDir)
	offset := (p.Page - 1) * p.PageSize
	queryArgs := append(append([]any{}, args...), p.PageSize, offset)

	rows, err := s.db.QueryContext(ctx, `
		SELECT n.id, n.user_id, n.parent_id, n.name, n.type, n.rel_path, n.size_bytes,
		       n.mime_type, n.extension, n.sha256, n.is_starred, n.thumb_status, n.created_at, n.updated_at,
		       ((SELECT COUNT(1) FROM shares sh WHERE sh.node_id = n.id AND sh.is_active = 1) +
		        (SELECT COUNT(1) FROM user_shares us WHERE us.node_id = n.id)) AS shared_cnt
		FROM nodes n
		`+whereSQL+` `+orderSQL+`
		LIMIT ? OFFSET ?
	`, queryArgs...)
	if err != nil {
		return nil, response.PaginationMeta{}, err
	}
	defer rows.Close()

	items := make([]Node, 0)
	for rows.Next() {
		var n Node
		var sharedCnt, isStarredInt int
		if err := rows.Scan(
			&n.ID, &n.UserID, &n.ParentID, &n.Name, &n.Type, &n.RelPath, &n.SizeBytes,
			&n.MimeType, &n.Extension, &n.SHA256, &isStarredInt, &n.ThumbStatus, &n.CreatedAt, &n.UpdatedAt,
			&sharedCnt,
		); err != nil {
			return nil, response.PaginationMeta{}, err
		}
		n.IsStarred = isStarredInt == 1
		n.IsShared = sharedCnt > 0
		enrichNode(&n)
		items = append(items, n)
	}
	if err := rows.Err(); err != nil {
		return nil, response.PaginationMeta{}, err
	}

	totalPages := (total + p.PageSize - 1) / p.PageSize
	if totalPages == 0 {
		totalPages = 1
	}

	return &ListResult{
			Items:         items,
			Breadcrumbs:   breadcrumbs,
			CurrentFolder: currentFolder,
		}, response.PaginationMeta{
			Page:       p.Page,
			PageSize:   p.PageSize,
			TotalItems: total,
			TotalPages: totalPages,
		}, nil
}

func (s *Service) ListRecent(ctx context.Context, userID string, limit int) ([]Node, error) {
	if limit < 1 || limit > 100 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT n.id, n.user_id, n.parent_id, n.name, n.type, n.rel_path, n.size_bytes,
		       n.mime_type, n.extension, n.sha256, n.is_starred, n.thumb_status, n.created_at, n.updated_at,
		       ((SELECT COUNT(1) FROM shares sh WHERE sh.node_id = n.id AND sh.is_active = 1) +
		        (SELECT COUNT(1) FROM user_shares us WHERE us.node_id = n.id)) AS shared_cnt
		FROM nodes n
		WHERE n.user_id = ? AND n.type = 'FILE' AND n.is_trashed = 0
		ORDER BY n.updated_at DESC
		LIMIT ?
	`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Node, 0)
	for rows.Next() {
		var n Node
		var sharedCnt, isStarredInt int
		if err := rows.Scan(
			&n.ID, &n.UserID, &n.ParentID, &n.Name, &n.Type, &n.RelPath, &n.SizeBytes,
			&n.MimeType, &n.Extension, &n.SHA256, &isStarredInt, &n.ThumbStatus, &n.CreatedAt, &n.UpdatedAt,
			&sharedCnt,
		); err != nil {
			return nil, err
		}
		n.IsStarred = isStarredInt == 1
		n.IsShared = sharedCnt > 0
		enrichNode(&n)
		out = append(out, n)
	}
	return out, rows.Err()
}

func (s *Service) CreateFolder(ctx context.Context, userID string, parentID *string, rawName string) (*Node, error) {
	name, err := storage.ValidateName(rawName)
	if err != nil {
		return nil, err
	}

	var parentRel string
	var normalizedParentID *string
	if parentID != nil && strings.TrimSpace(*parentID) != "" {
		pid := strings.TrimSpace(*parentID)
		parentNode, err := s.GetActiveNode(ctx, userID, pid)
		if err != nil {
			return nil, err
		}
		if parentNode.Type != "FOLDER" {
			return nil, ErrNotAFolder
		}
		parentRel = parentNode.RelPath
		normalizedParentID = &parentNode.ID
	}

	if err := s.checkSiblingConflict(ctx, userID, normalizedParentID, name, ""); err != nil {
		return nil, err
	}

	relPath := name
	if parentRel != "" {
		relPath = parentRel + "/" + name
	}

	diskPath, err := storage.ResolveUserFile(s.cfg.DataDir, userID, relPath)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(diskPath, 0o750); err != nil {
		return nil, fmt.Errorf("mkdir folder: %w", err)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	nodeID := id.NewUUID()
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO nodes (id, user_id, parent_id, name, type, rel_path, size_bytes, mime_type, extension, thumb_status, is_trashed, created_at, updated_at)
		VALUES (?, ?, ?, ?, 'FOLDER', ?, 0, 'inode/directory', '', 'NONE', 0, ?, ?)
	`, nodeID, userID, normalizedParentID, name, relPath, now, now)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return nil, ErrNameConflict
		}
		return nil, err
	}

	return s.GetActiveNode(ctx, userID, nodeID)
}

// EnsureFolderHierarchy idempotently creates nested subfolders (e.g. ["Photos", "2026"]) under startParentID.
func (s *Service) EnsureFolderHierarchy(ctx context.Context, userID string, startParentID *string, folderSegments []string) (*string, string, error) {
	currParentID := startParentID
	var currRelPath string

	if currParentID != nil && strings.TrimSpace(*currParentID) != "" {
		pid := strings.TrimSpace(*currParentID)
		pNode, err := s.GetActiveNode(ctx, userID, pid)
		if err != nil {
			return nil, "", err
		}
		if pNode.Type != "FOLDER" {
			return nil, "", ErrNotAFolder
		}
		currParentID = &pNode.ID
		currRelPath = pNode.RelPath
	} else {
		currParentID = nil
	}

	for _, rawSeg := range folderSegments {
		seg, err := storage.SanitizeUploadSegment(rawSeg)
		if err != nil {
			return nil, "", err
		}

		// Look for existing active folder first
		var existingID, existingType, existingRel string
		var qErr error
		if currParentID == nil {
			qErr = s.db.QueryRowContext(ctx, `
				SELECT id, type, rel_path FROM nodes
				WHERE user_id = ? AND parent_id IS NULL AND is_trashed = 0 AND name = ? COLLATE NOCASE
				LIMIT 1
			`, userID, seg).Scan(&existingID, &existingType, &existingRel)
		} else {
			qErr = s.db.QueryRowContext(ctx, `
				SELECT id, type, rel_path FROM nodes
				WHERE user_id = ? AND parent_id = ? AND is_trashed = 0 AND name = ? COLLATE NOCASE
				LIMIT 1
			`, userID, *currParentID, seg).Scan(&existingID, &existingType, &existingRel)
		}

		if qErr == nil {
			if existingType != "FOLDER" {
				return nil, "", fmt.Errorf("tidak dapat membuat folder %q karena sudah ada file dengan nama sama", seg)
			}
			idCopy := existingID
			currParentID = &idCopy
			currRelPath = existingRel
			continue
		}
		if !errors.Is(qErr, sql.ErrNoRows) {
			return nil, "", qErr
		}

		created, err := s.CreateFolder(ctx, userID, currParentID, seg)
		if err != nil {
			if errors.Is(err, ErrNameConflict) {
				// Concurrent chunk init created the same folder simultaneously; re-query it!
				var retryID, retryRel string
				if currParentID == nil {
					_ = s.db.QueryRowContext(ctx, `SELECT id, rel_path FROM nodes WHERE user_id = ? AND parent_id IS NULL AND is_trashed = 0 AND type = 'FOLDER' AND name = ? COLLATE NOCASE`, userID, seg).Scan(&retryID, &retryRel)
				} else {
					_ = s.db.QueryRowContext(ctx, `SELECT id, rel_path FROM nodes WHERE user_id = ? AND parent_id = ? AND is_trashed = 0 AND type = 'FOLDER' AND name = ? COLLATE NOCASE`, userID, *currParentID, seg).Scan(&retryID, &retryRel)
				}
				if retryID != "" {
					currParentID = &retryID
					currRelPath = retryRel
					continue
				}
			}
			return nil, "", err
		}
		idCopy := created.ID
		currParentID = &idCopy
		currRelPath = created.RelPath
	}

	return currParentID, currRelPath, nil
}

func (s *Service) RenameNode(ctx context.Context, userID, nodeID, rawNewName string) (*Node, error) {
	newName, err := storage.ValidateName(rawNewName)
	if err != nil {
		return nil, err
	}

	node, err := s.GetActiveNode(ctx, userID, nodeID)
	if err != nil {
		return nil, err
	}
	if node.Name == newName {
		return node, nil
	}

	if err := s.checkSiblingConflict(ctx, userID, node.ParentID, newName, node.ID); err != nil {
		return nil, err
	}

	parentDir := ""
	if idx := strings.LastIndex(node.RelPath, "/"); idx >= 0 {
		parentDir = node.RelPath[:idx]
	}
	newRelPath := newName
	if parentDir != "" {
		newRelPath = parentDir + "/" + newName
	}

	oldDiskPath, err := storage.ResolveUserFile(s.cfg.DataDir, userID, node.RelPath)
	if err != nil {
		return nil, err
	}
	newDiskPath, err := storage.ResolveUserFile(s.cfg.DataDir, userID, newRelPath)
	if err != nil {
		return nil, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	now := time.Now().UTC().Format(time.RFC3339)
	newExt := ""
	if node.Type == "FILE" {
		newExt = strings.ToLower(filepath.Ext(newName))
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE nodes SET name = ?, rel_path = ?, extension = ?, updated_at = ?
		WHERE id = ? AND user_id = ?
	`, newName, newRelPath, newExt, now, node.ID, userID); err != nil {
		return nil, err
	}

	if node.Type == "FOLDER" {
		oldPrefix := node.RelPath + "/"
		newPrefix := newRelPath + "/"
		if _, err := tx.ExecContext(ctx, `
			UPDATE nodes
			SET rel_path = ? || SUBSTR(rel_path, ?), updated_at = ?
			WHERE user_id = ? AND is_trashed = 0 AND SUBSTR(rel_path, 1, ?) = ?
		`, newPrefix, len(oldPrefix)+1, now, userID, len(oldPrefix), oldPrefix); err != nil {
			return nil, err
		}
	}

	if err := storage.AtomicMove(oldDiskPath, newDiskPath); err != nil {
		return nil, fmt.Errorf("rename physical file: %w", err)
	}

	if err := tx.Commit(); err != nil {
		_ = storage.AtomicMove(newDiskPath, oldDiskPath)
		return nil, err
	}

	return s.GetActiveNode(ctx, userID, node.ID)
}

func (s *Service) MoveNodes(ctx context.Context, userID string, nodeIDs []string, targetParentID *string) ([]Node, error) {
	if len(nodeIDs) == 0 {
		return []Node{}, nil
	}

	var dstParentID *string
	var dstParentRel string
	if targetParentID != nil && strings.TrimSpace(*targetParentID) != "" {
		pid := strings.TrimSpace(*targetParentID)
		dstFolder, err := s.GetActiveNode(ctx, userID, pid)
		if err != nil {
			return nil, err
		}
		if dstFolder.Type != "FOLDER" {
			return nil, ErrNotAFolder
		}
		dstParentID = &dstFolder.ID
		dstParentRel = dstFolder.RelPath
	}

	srcNodes, err := s.loadUniqueTopLevelNodes(ctx, userID, nodeIDs)
	if err != nil {
		return nil, err
	}

	// Pre-validate cycles and name conflicts before mutating anything
	for _, n := range srcNodes {
		if sameParent(n.ParentID, dstParentID) {
			continue
		}
		if n.Type == "FOLDER" && dstParentRel != "" {
			if dstParentRel == n.RelPath || strings.HasPrefix(dstParentRel, n.RelPath+"/") {
				return nil, ErrCyclicMove
			}
		}
		if err := s.checkSiblingConflict(ctx, userID, dstParentID, n.Name, n.ID); err != nil {
			return nil, fmt.Errorf("%w: %s", ErrNameConflict, n.Name)
		}
	}

	moved := make([]Node, 0, len(srcNodes))
	now := time.Now().UTC().Format(time.RFC3339)

	for _, n := range srcNodes {
		if sameParent(n.ParentID, dstParentID) {
			moved = append(moved, n)
			continue
		}

		newRelPath := n.Name
		if dstParentRel != "" {
			newRelPath = dstParentRel + "/" + n.Name
		}

		oldDisk, err := storage.ResolveUserFile(s.cfg.DataDir, userID, n.RelPath)
		if err != nil {
			return nil, err
		}
		newDisk, err := storage.ResolveUserFile(s.cfg.DataDir, userID, newRelPath)
		if err != nil {
			return nil, err
		}

		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return nil, err
		}

		_, err = tx.ExecContext(ctx, `
			UPDATE nodes SET parent_id = ?, rel_path = ?, updated_at = ?
			WHERE id = ? AND user_id = ?
		`, dstParentID, newRelPath, now, n.ID, userID)
		if err != nil {
			_ = tx.Rollback()
			return nil, err
		}

		if n.Type == "FOLDER" {
			oldPrefix := n.RelPath + "/"
			newPrefix := newRelPath + "/"
			_, err = tx.ExecContext(ctx, `
				UPDATE nodes
				SET rel_path = ? || SUBSTR(rel_path, ?), updated_at = ?
				WHERE user_id = ? AND is_trashed = 0 AND SUBSTR(rel_path, 1, ?) = ?
			`, newPrefix, len(oldPrefix)+1, now, userID, len(oldPrefix), oldPrefix)
			if err != nil {
				_ = tx.Rollback()
				return nil, err
			}
		}

		if err := storage.AtomicMove(oldDisk, newDisk); err != nil {
			_ = tx.Rollback()
			return nil, fmt.Errorf("move physical path: %w", err)
		}

		if err := tx.Commit(); err != nil {
			_ = storage.AtomicMove(newDisk, oldDisk)
			return nil, err
		}

		updated, err := s.GetActiveNode(ctx, userID, n.ID)
		if err == nil {
			moved = append(moved, *updated)
		}
	}

	return moved, nil
}

func (s *Service) CopyNodes(ctx context.Context, userID string, nodeIDs []string, targetParentID *string) ([]Node, error) {
	if len(nodeIDs) == 0 {
		return []Node{}, nil
	}

	var dstParentID *string
	var dstParentRel string
	if targetParentID != nil && strings.TrimSpace(*targetParentID) != "" {
		pid := strings.TrimSpace(*targetParentID)
		dstFolder, err := s.GetActiveNode(ctx, userID, pid)
		if err != nil {
			return nil, err
		}
		if dstFolder.Type != "FOLDER" {
			return nil, ErrNotAFolder
		}
		dstParentID = &dstFolder.ID
		dstParentRel = dstFolder.RelPath
	}

	srcNodes, err := s.loadUniqueTopLevelNodes(ctx, userID, nodeIDs)
	if err != nil {
		return nil, err
	}

	// Prevent copying a folder into itself or its own subfolder
	for _, n := range srcNodes {
		if n.Type == "FOLDER" && dstParentRel != "" {
			if dstParentRel == n.RelPath || strings.HasPrefix(dstParentRel, n.RelPath+"/") {
				return nil, ErrCyclicMove
			}
		}
	}

	// Calculate total bytes needed for quota check
	var totalBytesNeeded int64
	for _, n := range srcNodes {
		sz, err := s.calcSubtreeBytes(ctx, userID, &n)
		if err != nil {
			return nil, err
		}
		totalBytesNeeded += sz
	}

	if err := s.CheckQuotaAvailable(ctx, userID, totalBytesNeeded); err != nil {
		return nil, err
	}

	copied := make([]Node, 0, len(srcNodes))
	for _, n := range srcNodes {
		cloned, err := s.cloneNodeRecursive(ctx, userID, &n, dstParentID, dstParentRel)
		if err != nil {
			return nil, err
		}
		copied = append(copied, *cloned)
	}

	return copied, nil
}

func (s *Service) CheckQuotaAvailable(ctx context.Context, userID string, additionalBytes int64) error {
	if additionalBytes <= 0 {
		return nil
	}
	var quota, used int64
	if err := s.db.QueryRowContext(ctx, "SELECT quota_bytes, used_bytes FROM users WHERE id = ?", userID).Scan(&quota, &used); err != nil {
		return err
	}
	var reserved int64
	nowStr := time.Now().UTC().Format(time.RFC3339)
	_ = s.db.QueryRowContext(ctx, "SELECT COALESCE(SUM(total_size), 0) FROM upload_sessions WHERE user_id = ? AND expires_at > ?", userID, nowStr).Scan(&reserved)

	if quota > 0 && used+reserved+additionalBytes > quota {
		return ErrQuotaExceeded
	}

	// Also enforce real-time shared physical disk free space (with 64 MiB filesystem safety margin)
	if disk, dErr := storage.GetDiskUsage(s.cfg.DataDir); dErr == nil && disk.FreeBytes > 0 {
		const safetyMargin uint64 = 64 * 1024 * 1024
		if uint64(reserved+additionalBytes)+safetyMargin > disk.FreeBytes {
			return ErrQuotaExceeded
		}
	}
	return nil
}

func (s *Service) FindUniqueSiblingName(ctx context.Context, userID string, parentID *string, desiredName, copySuffix string) (string, error) {
	if err := s.checkSiblingConflict(ctx, userID, parentID, desiredName, ""); err == nil {
		return desiredName, nil
	}
	ext := path.Ext(desiredName)
	base := strings.TrimSuffix(desiredName, ext)
	for i := 1; i <= 999; i++ {
		var candidate string
		if copySuffix != "" {
			if i == 1 {
				candidate = fmt.Sprintf("%s (%s)%s", base, copySuffix, ext)
			} else {
				candidate = fmt.Sprintf("%s (%s %d)%s", base, copySuffix, i, ext)
			}
		} else {
			candidate = fmt.Sprintf("%s (%d)%s", base, i, ext)
		}
		if err := s.checkSiblingConflict(ctx, userID, parentID, candidate, ""); err == nil {
			return candidate, nil
		}
	}
	return "", ErrNameConflict
}

func (s *Service) cloneNodeRecursive(ctx context.Context, userID string, src *Node, dstParentID *string, dstParentRel string) (*Node, error) {
	targetName, err := s.FindUniqueSiblingName(ctx, userID, dstParentID, src.Name, "Copy")
	if err != nil {
		return nil, err
	}
	newRelPath := targetName
	if dstParentRel != "" {
		newRelPath = dstParentRel + "/" + targetName
	}

	srcDisk, err := storage.ResolveUserFile(s.cfg.DataDir, userID, src.RelPath)
	if err != nil {
		return nil, err
	}
	dstDisk, err := storage.ResolveUserFile(s.cfg.DataDir, userID, newRelPath)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC().Format(time.RFC3339)
	newID := id.NewUUID()

	if src.Type == "FILE" {
		if err := storage.CopyPath(srcDisk, dstDisk); err != nil {
			return nil, err
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			_ = os.Remove(dstDisk)
			return nil, err
		}
		thumbStatus := src.ThumbStatus
		if thumbStatus == "PENDING" {
			thumbStatus = "NONE"
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO nodes (id, user_id, parent_id, name, type, rel_path, size_bytes, mime_type, extension, sha256, thumb_status, is_trashed, created_at, updated_at)
			VALUES (?, ?, ?, ?, 'FILE', ?, ?, ?, ?, ?, ?, 0, ?, ?)
		`, newID, userID, dstParentID, targetName, newRelPath, src.SizeBytes, src.MimeType, src.Extension, src.SHA256, thumbStatus, now, now)
		if err != nil {
			_ = tx.Rollback()
			_ = os.Remove(dstDisk)
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE users SET used_bytes = used_bytes + ?, updated_at = ? WHERE id = ?", src.SizeBytes, now, userID); err != nil {
			_ = tx.Rollback()
			_ = os.Remove(dstDisk)
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			_ = os.Remove(dstDisk)
			return nil, err
		}
		if src.ThumbStatus == "READY" && s.thumbs != nil {
			s.thumbs.CopyThumb(src.ID, newID)
		}
		return s.GetActiveNode(ctx, userID, newID)
	}

	// Folder clone
	if err := os.MkdirAll(dstDisk, 0o750); err != nil {
		return nil, err
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO nodes (id, user_id, parent_id, name, type, rel_path, size_bytes, mime_type, extension, thumb_status, is_trashed, created_at, updated_at)
		VALUES (?, ?, ?, ?, 'FOLDER', ?, 0, 'inode/directory', '', 'NONE', 0, ?, ?)
	`, newID, userID, dstParentID, targetName, newRelPath, now, now)
	if err != nil {
		return nil, err
	}

	// Clone direct active children recursively
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, user_id, parent_id, name, type, rel_path, size_bytes, mime_type, extension, sha256, thumb_status, created_at, updated_at
		FROM nodes
		WHERE user_id = ? AND parent_id = ? AND is_trashed = 0
	`, userID, src.ID)
	if err != nil {
		return nil, err
	}
	children := make([]Node, 0)
	for rows.Next() {
		var c Node
		if err := rows.Scan(&c.ID, &c.UserID, &c.ParentID, &c.Name, &c.Type, &c.RelPath, &c.SizeBytes, &c.MimeType, &c.Extension, &c.SHA256, &c.ThumbStatus, &c.CreatedAt, &c.UpdatedAt); err == nil {
			children = append(children, c)
		}
	}
	rows.Close()

	parentRef := newID
	for i := range children {
		if _, err := s.cloneNodeRecursive(ctx, userID, &children[i], &parentRef, newRelPath); err != nil {
			return nil, err
		}
	}

	return s.GetActiveNode(ctx, userID, newID)
}

func (s *Service) calcSubtreeBytes(ctx context.Context, userID string, n *Node) (int64, error) {
	if n.Type == "FILE" {
		return n.SizeBytes, nil
	}
	prefix := n.RelPath + "/"
	var total int64
	err := s.db.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(size_bytes), 0)
		FROM nodes
		WHERE user_id = ? AND is_trashed = 0 AND type = 'FILE' AND SUBSTR(rel_path, 1, ?) = ?
	`, userID, len(prefix), prefix).Scan(&total)
	return total, err
}

func (s *Service) loadUniqueTopLevelNodes(ctx context.Context, userID string, nodeIDs []string) ([]Node, error) {
	seen := make(map[string]bool, len(nodeIDs))
	list := make([]Node, 0, len(nodeIDs))
	for _, rawID := range nodeIDs {
		nid := strings.TrimSpace(rawID)
		if nid == "" || seen[nid] {
			continue
		}
		seen[nid] = true
		n, err := s.GetActiveNode(ctx, userID, nid)
		if err != nil {
			return nil, err
		}
		list = append(list, *n)
	}
	// Sort shallowest paths first and omit children whose ancestor folder is already in the selection
	sort.Slice(list, func(i, j int) bool {
		return strings.Count(list[i].RelPath, "/") < strings.Count(list[j].RelPath, "/")
	})
	filtered := make([]Node, 0, len(list))
	for _, candidate := range list {
		covered := false
		for _, kept := range filtered {
			if kept.Type == "FOLDER" && strings.HasPrefix(candidate.RelPath, kept.RelPath+"/") {
				covered = true
				break
			}
		}
		if !covered {
			filtered = append(filtered, candidate)
		}
	}
	return filtered, nil
}

func (s *Service) checkSiblingConflict(ctx context.Context, userID string, parentID *string, name, excludeNodeID string) error {
	var existingID string
	var err error
	if parentID == nil || *parentID == "" {
		err = s.db.QueryRowContext(ctx, `
			SELECT id FROM nodes
			WHERE user_id = ? AND parent_id IS NULL AND is_trashed = 0 AND name = ? COLLATE NOCASE AND id != ?
			LIMIT 1
		`, userID, name, excludeNodeID).Scan(&existingID)
	} else {
		err = s.db.QueryRowContext(ctx, `
			SELECT id FROM nodes
			WHERE user_id = ? AND parent_id = ? AND is_trashed = 0 AND name = ? COLLATE NOCASE AND id != ?
			LIMIT 1
		`, userID, *parentID, name, excludeNodeID).Scan(&existingID)
	}
	if err == nil && existingID != "" {
		return ErrNameConflict
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return nil
}

func sameParent(a, b *string) bool {
	sa := ""
	if a != nil {
		sa = *a
	}
	sb := ""
	if b != nil {
		sb = *b
	}
	return sa == sb
}

type DuplicateGroup struct {
	SHA256      string `json:"sha256"`
	SizeBytes   int64  `json:"sizeBytes"`
	Count       int    `json:"count"`
	WastedBytes int64  `json:"wastedBytes"`
	Files       []Node `json:"files"`
}

func (s *Service) SetStarred(ctx context.Context, userID, nodeID string, starred bool) (*Node, error) {
	if _, err := s.GetActiveNode(ctx, userID, nodeID); err != nil {
		return nil, err
	}
	val := 0
	if starred {
		val = 1
	}
	if _, err := s.db.ExecContext(ctx, `
		UPDATE nodes SET is_starred = ? WHERE id = ? AND user_id = ? AND is_trashed = 0
	`, val, nodeID, userID); err != nil {
		return nil, err
	}
	return s.GetActiveNode(ctx, userID, nodeID)
}

func (s *Service) CreateTextFile(ctx context.Context, userID string, parentID *string, rawName, content string) (*Node, error) {
	name, err := storage.ValidateName(rawName)
	if err != nil {
		return nil, err
	}
	if len(content) > 5*1024*1024 {
		return nil, errors.New("ukuran file teks maksimal 5 MB")
	}

	var parentRel string
	var normalizedParentID *string
	if parentID != nil && strings.TrimSpace(*parentID) != "" {
		pid := strings.TrimSpace(*parentID)
		pNode, err := s.GetActiveNode(ctx, userID, pid)
		if err != nil {
			return nil, err
		}
		if pNode.Type != "FOLDER" {
			return nil, ErrNotAFolder
		}
		parentRel = pNode.RelPath
		normalizedParentID = &pNode.ID
	}

	if err := s.checkSiblingConflict(ctx, userID, normalizedParentID, name, ""); err != nil {
		return nil, err
	}

	sizeBytes := int64(len(content))
	if err := s.CheckQuotaAvailable(ctx, userID, sizeBytes); err != nil {
		return nil, err
	}

	relPath := name
	if parentRel != "" {
		relPath = parentRel + "/" + name
	}
	diskPath, err := storage.ResolveUserFile(s.cfg.DataDir, userID, relPath)
	if err != nil {
		return nil, err
	}

	if err := os.MkdirAll(filepath.Dir(diskPath), 0o750); err != nil {
		return nil, err
	}
	if err := os.WriteFile(diskPath, []byte(content), 0o640); err != nil {
		return nil, err
	}

	realMime, ext := storage.DetectMimeAndExt(diskPath, name)
	shaHex, _ := storage.ComputeFileSHA256(diskPath)
	now := time.Now().UTC().Format(time.RFC3339)
	nodeID := id.NewUUID()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		_ = os.Remove(diskPath)
		return nil, err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO nodes (id, user_id, parent_id, name, type, rel_path, size_bytes, mime_type, extension, sha256, thumb_status, is_trashed, created_at, updated_at)
		VALUES (?, ?, ?, ?, 'FILE', ?, ?, ?, ?, ?, 'NONE', 0, ?, ?)
	`, nodeID, userID, normalizedParentID, name, relPath, sizeBytes, realMime, ext, shaHex, now, now)
	if err != nil {
		_ = tx.Rollback()
		_ = os.Remove(diskPath)
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return nil, ErrNameConflict
		}
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE users SET used_bytes = used_bytes + ?, updated_at = ? WHERE id = ?", sizeBytes, now, userID); err != nil {
		_ = tx.Rollback()
		_ = os.Remove(diskPath)
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		_ = os.Remove(diskPath)
		return nil, err
	}

	return s.GetActiveNode(ctx, userID, nodeID)
}

func (s *Service) UpdateTextContent(ctx context.Context, userID, nodeID, content string) (*Node, error) {
	if len(content) > 5*1024*1024 {
		return nil, errors.New("ukuran konten teks maksimal 5 MB")
	}
	node, err := s.GetActiveNode(ctx, userID, nodeID)
	if err != nil {
		return nil, err
	}
	if node.Type != "FILE" {
		return nil, errors.New("hanya file yang dapat diedit isinya")
	}
	if !storage.IsTextPreviewable(node.MimeType, node.Extension) {
		return nil, errors.New("format file biner tidak didukung untuk editor teks")
	}

	newSize := int64(len(content))
	delta := newSize - node.SizeBytes
	if delta > 0 {
		if err := s.CheckQuotaAvailable(ctx, userID, delta); err != nil {
			return nil, err
		}
	}

	diskPath, err := storage.ResolveUserFile(s.cfg.DataDir, userID, node.RelPath)
	if err != nil {
		return nil, err
	}
	tmpPath := diskPath + ".tmp-" + id.NewUUID()[:8]
	if err := os.WriteFile(tmpPath, []byte(content), 0o640); err != nil {
		return nil, err
	}
	if err := storage.AtomicMove(tmpPath, diskPath); err != nil {
		_ = os.Remove(tmpPath)
		return nil, err
	}

	shaHex, _ := storage.ComputeFileSHA256(diskPath)
	now := time.Now().UTC().Format(time.RFC3339)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE nodes SET size_bytes = ?, sha256 = ?, updated_at = ?
		WHERE id = ? AND user_id = ?
	`, newSize, shaHex, now, node.ID, userID); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE users SET used_bytes = MAX(0, used_bytes + ?), updated_at = ? WHERE id = ?
	`, delta, now, userID); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return s.GetActiveNode(ctx, userID, node.ID)
}

func (s *Service) FindDuplicates(ctx context.Context, userID string) ([]DuplicateGroup, int64, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT n.id, n.user_id, n.parent_id, n.name, n.type, n.rel_path, n.size_bytes,
		       n.mime_type, n.extension, n.sha256, n.is_starred, n.thumb_status, n.created_at, n.updated_at,
		       ((SELECT COUNT(1) FROM shares sh WHERE sh.node_id = n.id AND sh.is_active = 1) +
		        (SELECT COUNT(1) FROM user_shares us WHERE us.node_id = n.id)) AS shared_cnt
		FROM nodes n
		WHERE n.user_id = ? AND n.is_trashed = 0 AND n.type = 'FILE' AND n.size_bytes > 0 AND n.sha256 != ''
		  AND n.sha256 IN (
		      SELECT sha256 FROM nodes
		      WHERE user_id = ? AND is_trashed = 0 AND type = 'FILE' AND size_bytes > 0 AND sha256 != ''
		      GROUP BY sha256 HAVING COUNT(1) > 1
		  )
		ORDER BY n.size_bytes DESC, n.sha256 ASC, n.created_at ASC
	`, userID, userID)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	groupMap := make(map[string]*DuplicateGroup)
	order := make([]string, 0)
	for rows.Next() {
		var n Node
		var sharedCnt, isStarredInt int
		if err := rows.Scan(
			&n.ID, &n.UserID, &n.ParentID, &n.Name, &n.Type, &n.RelPath, &n.SizeBytes,
			&n.MimeType, &n.Extension, &n.SHA256, &isStarredInt, &n.ThumbStatus, &n.CreatedAt, &n.UpdatedAt,
			&sharedCnt,
		); err != nil {
			return nil, 0, err
		}
		n.IsStarred = isStarredInt == 1
		n.IsShared = sharedCnt > 0
		enrichNode(&n)

		g, ok := groupMap[n.SHA256]
		if !ok {
			g = &DuplicateGroup{
				SHA256:    n.SHA256,
				SizeBytes: n.SizeBytes,
				Files:     make([]Node, 0),
			}
			groupMap[n.SHA256] = g
			order = append(order, n.SHA256)
		}
		g.Files = append(g.Files, n)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	out := make([]DuplicateGroup, 0, len(order))
	var totalWasted int64
	for _, h := range order {
		g := groupMap[h]
		g.Count = len(g.Files)
		if g.Count > 1 {
			g.WastedBytes = int64(g.Count-1) * g.SizeBytes
			totalWasted += g.WastedBytes
			out = append(out, *g)
		}
	}
	return out, totalWasted, nil
}
