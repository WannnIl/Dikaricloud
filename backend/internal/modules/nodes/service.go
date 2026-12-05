package nodes

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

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
	ErrTextTooLarge  = errors.New("ukuran file teks maksimal 5 MB")
	ErrNodeChanged   = errors.New("item berubah saat diproses, muat ulang dan coba lagi")
)

type PartialCopyError struct {
	count              int
	cause              error
	CompletedSourceIDs []string
}

func (e *PartialCopyError) Error() string {
	return fmt.Sprintf("Penyalinan terhenti (%s). %d item sudah tersimpan di folder tujuan.", e.cause.Error(), e.count)
}

func (e *PartialCopyError) Unwrap() error { return e.cause }

type FolderCover struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	UpdatedAt    string `json:"updatedAt"`
	MimeType     string `json:"mimeType,omitempty"`
	Ready        bool   `json:"ready"`
	IsSafeStream bool   `json:"isSafeStream,omitempty"`
}

const FolderCoverSelectSQL = `coalesce(cover.id,''), coalesce(cover.name,''), coalesce(cover.updated_at,''),
               coalesce(cover.type,''), coalesce(cover.mime_type,''), coalesce(cover.extension,''),
               coalesce(cover.thumb_status = 'READY',0)`

func FolderCoverJoinSQL(parentAlias string, trashedFlag int) string {
	return fmt.Sprintf(`LEFT JOIN nodes cover ON cover.id = CASE WHEN %s.type = 'FOLDER' THEN COALESCE(
            (
                SELECT c.id FROM nodes c
                WHERE c.user_id = %s.user_id AND c.parent_id = %s.id AND c.is_trashed = %d AND c.type = 'FILE'
                  AND (c.thumb_status = 'READY'
                       OR c.mime_type IN ('image/jpeg','image/png','image/webp','image/gif','image/avif','image/bmp')
                       OR c.mime_type LIKE 'video/%%')
                ORDER BY (c.thumb_status = 'READY') DESC, (c.mime_type LIKE 'image/%%') DESC, c.name COLLATE NOCASE, c.id LIMIT 1
            ),
            (
                SELECT c.id FROM nodes s
                JOIN nodes c ON c.user_id = %s.user_id AND c.parent_id = s.id AND c.is_trashed = %d AND c.type = 'FILE'
                WHERE s.user_id = %s.user_id AND s.parent_id = %s.id AND s.is_trashed = %d AND s.type = 'FOLDER'
                  AND (c.thumb_status = 'READY'
                       OR c.mime_type IN ('image/jpeg','image/png','image/webp','image/gif','image/avif','image/bmp')
                       OR c.mime_type LIKE 'video/%%')
                ORDER BY (c.thumb_status = 'READY') DESC, (c.mime_type LIKE 'image/%%') DESC, s.name COLLATE NOCASE, c.name COLLATE NOCASE, c.id LIMIT 1
            ),
            (
                SELECT c.id FROM nodes c
                WHERE c.user_id = %s.user_id AND c.parent_id = %s.id AND c.is_trashed = %d
                ORDER BY (c.type = 'FILE') DESC, c.name COLLATE NOCASE, c.id LIMIT 1
            )
        ) END`,
		parentAlias,
		parentAlias, parentAlias, trashedFlag,
		parentAlias, trashedFlag, parentAlias, parentAlias, trashedFlag,
		parentAlias, parentAlias, trashedFlag,
	)
}

func FinalizeFolderCover(c FolderCover, coverType, coverExt string) *FolderCover {
	if c.ID == "" {
		return nil
	}
	c.IsSafeStream = coverType == "FILE" && storage.IsSafeInlineStreamMime(c.MimeType, coverExt)
	return &c
}

type Node struct {
	FolderCover       *FolderCover `json:"folderCover,omitempty"`
	ID                string       `json:"id"`
	UserID            string       `json:"userId"`
	ParentID          *string      `json:"parentId"`
	Name              string       `json:"name"`
	Type              string       `json:"type"`
	RelPath           string       `json:"relPath"`
	SizeBytes         int64        `json:"sizeBytes"`
	MimeType          string       `json:"mimeType"`
	Extension         string       `json:"extension"`
	SHA256            string       `json:"sha256"`
	IsStarred         bool         `json:"isStarred"`
	ThumbStatus       string       `json:"thumbStatus"`
	HasThumbnail      bool         `json:"hasThumbnail"`
	IsShared          bool         `json:"isShared"`
	IsSafeStream      bool         `json:"isSafeStream"`
	IsTextPreviewable bool         `json:"isTextPreviewable"`
	CreatedAt         string       `json:"createdAt"`
	UpdatedAt         string       `json:"updatedAt"`
}

type Breadcrumb struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type ListParams struct {
	ChildrenOnly bool
	UserID       string
	ParentID     string
	Query        string
	Category     string // "", "folder", "image", "video", "audio", "doc", "archive"
	SortBy       string // "name", "size", "updatedAt", "createdAt"
	SortOrder    string // "asc", "desc"
	Page         int
	PageSize     int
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
	return getActiveNode(ctx, s.db, userID, nodeID)
}

func getActiveNode(ctx context.Context, db rowQuerier, userID, nodeID string) (*Node, error) {
	var n Node
	var sharedCount, isStarredInt int
	err := db.QueryRowContext(ctx, `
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
	if p.ChildrenOnly || !hasSearchOrFilter {
		if currentFolder == nil {
			conds = append(conds, "n.parent_id IS NULL")
		} else {
			conds = append(conds, "n.parent_id = ?")
			args = append(args, currentFolder.ID)
		}
	} else if currentFolder != nil {
		prefix := currentFolder.RelPath + "/"
		conds = append(conds, "SUBSTR(n.rel_path, 1, ?) = ?")
		args = append(args, utf8.RuneCountInString(prefix), prefix)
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

	orderSQL := fmt.Sprintf("ORDER BY CASE WHEN n.type = 'FOLDER' THEN 0 ELSE 1 END ASC, %s %s, n.id ASC", orderCol, orderDir)
	offset := (p.Page - 1) * p.PageSize
	queryArgs := append(append([]any{}, args...), p.PageSize, offset)

	rows, err := s.db.QueryContext(ctx, `
		SELECT n.id, n.user_id, n.parent_id, n.name, n.type, n.rel_path, n.size_bytes,
		       n.mime_type, n.extension, n.sha256, n.is_starred, n.thumb_status, n.created_at, n.updated_at,
		       ((SELECT COUNT(1) FROM shares sh WHERE sh.node_id = n.id AND sh.is_active = 1) +
		        (SELECT COUNT(1) FROM user_shares us WHERE us.node_id = n.id)) AS shared_cnt,
               `+FolderCoverSelectSQL+`
        FROM nodes n
        `+FolderCoverJoinSQL("n", 0)+`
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
		var cover FolderCover
		var coverType, coverExt string
		var sharedCnt, isStarredInt int
		if err := rows.Scan(
			&n.ID, &n.UserID, &n.ParentID, &n.Name, &n.Type, &n.RelPath, &n.SizeBytes,
			&n.MimeType, &n.Extension, &n.SHA256, &isStarredInt, &n.ThumbStatus, &n.CreatedAt, &n.UpdatedAt,
			&sharedCnt, &cover.ID, &cover.Name, &cover.UpdatedAt, &coverType, &cover.MimeType, &coverExt, &cover.Ready,
		); err != nil {
			return nil, response.PaginationMeta{}, err
		}
		n.FolderCover = FinalizeFolderCover(cover, coverType, coverExt)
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

// WriteGuard rechecks authorization after the transaction acquires the SQLite writer lock.
type WriteGuard func(*sql.Tx) error

func (g WriteGuard) check(tx *sql.Tx) error {
	if g == nil {
		return nil
	}
	return g(tx)
}

func (s *Service) CreateFolder(ctx context.Context, userID string, parentID *string, rawName string) (*Node, error) {
	return s.CreateFolderChecked(ctx, userID, parentID, rawName, nil)
}

func (s *Service) CreateFolderChecked(ctx context.Context, userID string, parentID *string, rawName string, guard WriteGuard) (*Node, error) {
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
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339)
	nodeID := id.NewUUID()
	result, err := tx.ExecContext(ctx, `
		INSERT INTO nodes (id, user_id, parent_id, name, type, rel_path, size_bytes, mime_type, extension, thumb_status, is_trashed, created_at, updated_at)
		SELECT ?, ?, ?, ?, 'FOLDER', ?, 0, 'inode/directory', '', 'NONE', 0, ?, ?
		WHERE ? IS NULL OR EXISTS (SELECT 1 FROM nodes WHERE id=? AND user_id=? AND type='FOLDER' AND is_trashed=0 AND rel_path=?)
	`, nodeID, userID, normalizedParentID, name, relPath, now, now, normalizedParentID, normalizedParentID, userID, parentRel)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return nil, ErrNameConflict
		}
		return nil, err
	}

	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return nil, ErrNodeChanged
	}
	if err := guard.check(tx); err != nil {
		return nil, err
	}
	// The writer transaction keeps a concurrent directory move or Trash from
	// separating the new physical directory from its parent in the index.
	if err := os.MkdirAll(diskPath, 0o750); err != nil {
		return nil, fmt.Errorf("mkdir folder: %w", err)
	}
	if err := tx.Commit(); err != nil {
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

	tx, err := s.db.BeginTx(context.WithoutCancel(ctx), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	now := time.Now().UTC().Format(time.RFC3339)
	newExt := ""
	if node.Type == "FILE" {
		newExt = strings.ToLower(filepath.Ext(newName))
	}

	result, err := tx.ExecContext(ctx, `
		UPDATE nodes SET name = ?, rel_path = ?, extension = ?, updated_at = ?
		WHERE id = ? AND user_id = ? AND is_trashed = 0 AND rel_path = ?
	`, newName, newRelPath, newExt, now, node.ID, userID, node.RelPath)
	if err != nil {
		return nil, err
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		return nil, ErrNodeChanged
	}

	if node.Type == "FOLDER" {
		if err := updateDescendantPaths(ctx, tx, userID, node.ID, newRelPath, now); err != nil {
			return nil, err
		}
	}

	if err := storage.CommitFileMove(ctx, s.db, tx, s.cfg.DataDir, oldDiskPath, newDiskPath); err != nil {
		return nil, fmt.Errorf("rename physical file: %w", err)
	}

	return s.GetActiveNode(ctx, userID, node.ID)
}

func (s *Service) MoveNodes(ctx context.Context, userID string, nodeIDs []string, targetParentID *string, options ...TransferOptions) ([]Node, error) {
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

	opts := transferOptions(options)
	replacements, err := s.planTransfer(ctx, userID, srcNodes, dstParentID, true, opts)
	if err != nil {
		return nil, err
	}

	// Pre-validate cycles and legacy name conflicts before mutating anything
	for _, n := range srcNodes {
		if sameParent(n.ParentID, dstParentID) {
			continue
		}
		if n.Type == "FOLDER" && dstParentRel != "" {
			if dstParentRel == n.RelPath || strings.HasPrefix(dstParentRel, n.RelPath+"/") {
				return nil, ErrCyclicMove
			}
		}
		if opts.ConflictPolicy == "" {
			if err := s.checkSiblingConflict(ctx, userID, dstParentID, n.Name, n.ID); err != nil {
				return nil, fmt.Errorf("%w: %s", ErrNameConflict, n.Name)
			}
		}
	}

	moved := make([]Node, 0, len(srcNodes))
	now := time.Now().UTC().Format(time.RFC3339)

	for _, n := range srcNodes {
		if sameParent(n.ParentID, dstParentID) {
			moved = append(moved, n)
			continue
		}

		target := replacements[n.ID]
		name := n.Name
		if target.ID != "" {
			name = target.Name
		} else if opts.ConflictPolicy != "" {
			name, err = s.FindUniqueSiblingName(ctx, userID, dstParentID, name, "Copy")
			if err != nil {
				return nil, err
			}
		}
		newRelPath := name
		if dstParentRel != "" {
			newRelPath = dstParentRel + "/" + name
		}

		oldDisk, err := storage.ResolveUserFile(s.cfg.DataDir, userID, n.RelPath)
		if err != nil {
			return nil, err
		}
		newDisk, err := storage.ResolveUserFile(s.cfg.DataDir, userID, newRelPath)
		if err != nil {
			return nil, err
		}

		tx, err := s.db.BeginTx(context.WithoutCancel(ctx), nil)
		if err != nil {
			return nil, err
		}

		var backup string
		if target.ID != "" {
			backup, err = s.stageTransferReplacement(ctx, tx, userID, target, now)
			if err != nil {
				_ = tx.Rollback()
				return nil, err
			}
		}

		result, err := tx.ExecContext(ctx, `
			WITH RECURSIVE ancestors(id, parent_id) AS (
				SELECT id, parent_id FROM nodes WHERE id = ? AND user_id = ? AND is_trashed = 0
				UNION
				SELECT n.id, n.parent_id FROM nodes n JOIN ancestors a ON a.parent_id = n.id WHERE n.user_id = ?
			)
			UPDATE nodes SET parent_id = ?, name = ?, rel_path = ?, updated_at = ?
			WHERE id = ? AND user_id = ? AND is_trashed = 0 AND rel_path = ?
			  AND (? IS NULL OR EXISTS (SELECT 1 FROM nodes dest WHERE dest.id = ? AND dest.user_id = ? AND dest.is_trashed = 0 AND dest.rel_path = ?))
			  AND id NOT IN (SELECT id FROM ancestors)
		`, dstParentID, userID, userID, dstParentID, name, newRelPath, now, n.ID, userID, n.RelPath, dstParentID, dstParentID, userID, dstParentRel)
		if err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		if count, err := result.RowsAffected(); err != nil || count != 1 {
			_ = tx.Rollback()
			return nil, ErrNodeChanged
		}

		if n.Type == "FOLDER" {
			if err := updateDescendantPaths(ctx, tx, userID, n.ID, newRelPath, now); err != nil {
				_ = tx.Rollback()
				return nil, err
			}
		}

		if backup != "" {
			err = storage.CommitFileReplacement(ctx, s.db, tx, s.cfg.DataDir, oldDisk, newDisk, backup)
		} else {
			err = storage.CommitFileMove(ctx, s.db, tx, s.cfg.DataDir, oldDisk, newDisk)
		}
		if err != nil {
			_ = tx.Rollback()
			return nil, fmt.Errorf("move physical path: %w", err)
		}

		updated, err := s.GetActiveNode(ctx, userID, n.ID)
		if err == nil {
			moved = append(moved, *updated)
		}
	}

	return moved, nil
}

func updateDescendantPaths(ctx context.Context, tx *sql.Tx, userID, folderID, newPath, now string) error {
	_, err := tx.ExecContext(ctx, `
		WITH RECURSIVE subtree(id, new_path) AS (
			SELECT id, ? || '/' || name FROM nodes WHERE user_id = ? AND parent_id = ? AND is_trashed = 0
			UNION ALL
			SELECT c.id, p.new_path || '/' || c.name FROM nodes c JOIN subtree p ON c.parent_id = p.id
			WHERE c.user_id = ? AND c.is_trashed = 0
		)
		UPDATE nodes SET rel_path = s.new_path, updated_at = ? FROM subtree s WHERE nodes.id = s.id
	`, newPath, userID, folderID, userID, now)
	return err
}

type CopySource struct {
	Node      Node
	ReadGuard func(*sql.Tx, string) error
}

func (s *Service) CopyNodes(ctx context.Context, userID string, nodeIDs []string, targetParentID *string, options ...TransferOptions) ([]Node, error) {
	srcNodes, err := s.loadUniqueTopLevelNodes(ctx, userID, nodeIDs)
	if err != nil {
		return nil, err
	}
	sources := make([]CopySource, len(srcNodes))
	for i, node := range srcNodes {
		sources[i].Node = node
	}
	return s.CopySourcesTo(ctx, userID, sources, targetParentID, transferOptions(options))
}

// CopySourcesTo accepts server-resolved sources and requires a read guard for every
// source owned by a different account. The destination and quota always belong to userID.
func (s *Service) CopySourcesTo(ctx context.Context, userID string, sources []CopySource, targetParentID *string, options TransferOptions) ([]Node, error) {
	if len(sources) == 0 {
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

	srcNodes := make([]Node, len(sources))
	for i, source := range sources {
		n := source.Node
		srcNodes[i] = n
		if n.UserID != userID && source.ReadGuard == nil {
			return nil, ErrNodeNotFound
		}
		if n.Type == "FOLDER" && n.UserID == userID &&
			(dstParentRel == n.RelPath || strings.HasPrefix(dstParentRel, n.RelPath+"/")) {
			return nil, ErrCyclicMove
		}
	}

	replacements, err := s.planTransfer(ctx, userID, srcNodes, dstParentID, false, options)
	if err != nil {
		return nil, err
	}

	// Calculate total bytes needed for quota check
	var totalBytesNeeded int64
	for _, n := range srcNodes {
		sz, err := s.calcSubtreeBytes(ctx, n.UserID, &n)
		if err != nil {
			return nil, err
		}
		totalBytesNeeded += sz
	}

	if err := s.CheckQuotaAvailable(ctx, userID, totalBytesNeeded); err != nil {
		return nil, err
	}

	copied := make([]Node, 0, len(srcNodes))
	completedSourceIDs := make([]string, 0, len(srcNodes))
	committed := 0
	for _, source := range sources {
		var cloned *Node
		var err error
		if source.ReadGuard != nil && source.Node.Type == "FOLDER" {
			cloned, err = s.copySharedFolder(ctx, userID, source, dstParentID, dstParentRel)
			if err == nil {
				committed++
			}
		} else {
			cloned, err = s.cloneNodeRecursive(ctx, userID, source, dstParentID, dstParentRel, &committed, replacements[source.Node.ID])
		}
		if err != nil {
			if committed > 0 {
				return nil, &PartialCopyError{count: committed, cause: err, CompletedSourceIDs: completedSourceIDs}
			}
			return nil, err
		}
		copied = append(copied, *cloned)
		completedSourceIDs = append(completedSourceIDs, source.Node.ID)
	}

	return copied, nil
}

func (s *Service) CheckQuotaAvailable(ctx context.Context, userID string, additionalBytes int64) error {
	if additionalBytes <= 0 {
		return nil
	}
	available, err := s.AvailableUploadBytes(ctx, userID)
	if err != nil {
		return err
	}
	if additionalBytes > available {
		return ErrQuotaExceeded
	}
	return nil
}

const UploadDiskMargin = 64 << 20

func (s *Service) AvailableUploadBytes(ctx context.Context, userID string) (int64, error) {
	var quota, used, reserved, staged int64
	err := s.db.QueryRowContext(ctx, `
		SELECT quota_bytes, used_bytes, (SELECT COALESCE(SUM(total_size-replacement_credit), 0)
			FROM upload_sessions WHERE user_id = u.id AND expires_at > ?1),
			(SELECT COALESCE(SUM(total_size-COALESCE(staged_bytes,0)), 0) FROM upload_sessions WHERE expires_at > ?1)
		FROM users u WHERE u.id = ?2
	`, time.Now().UTC().Format(time.RFC3339), userID).Scan(&quota, &used, &reserved, &staged)
	if err != nil {
		return 0, err
	}
	available := int64(math.MaxInt64)
	if quota > 0 {
		available = max(quota-used-reserved, 0)
	}
	disk, err := storage.GetDiskUsage(s.cfg.DataDir)
	if err != nil {
		return 0, err
	}
	available = min(available, max(int64(min(disk.FreeBytes, uint64(math.MaxInt64)))-UploadDiskMargin-staged, 0))
	return available, nil
}

// ChargeQuota applies the size change under the same write transaction as the node.
// A completed upload must release its own reservation in this transaction first.
func ChargeQuota(ctx context.Context, tx *sql.Tx, userID string, delta int64) error {
	now := time.Now().UTC().Format(time.RFC3339)
	result, err := tx.ExecContext(ctx, `
		UPDATE users SET used_bytes = MAX(0, used_bytes + ?), updated_at = ?
		WHERE id = ? AND (? <= 0 OR quota_bytes = 0 OR ? <= quota_bytes - used_bytes -
			(SELECT COALESCE(SUM(total_size-replacement_credit), 0) FROM upload_sessions WHERE user_id = ? AND expires_at > ?))
	`, delta, now, userID, delta, delta, userID, now)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return ErrQuotaExceeded
	}
	return err
}

func (s *Service) FindUniqueSiblingName(ctx context.Context, userID string, parentID *string, desiredName, copySuffix string) (string, error) {
	return FindUniqueSiblingName(ctx, s.db, userID, parentID, desiredName, copySuffix)
}

type rowQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func FindUniqueSiblingName(ctx context.Context, db rowQuerier, userID string, parentID *string, desiredName, copySuffix string) (string, error) {
	if err := checkSiblingConflict(ctx, db, userID, parentID, desiredName, ""); err == nil {
		return desiredName, nil
	} else if !errors.Is(err, ErrNameConflict) {
		return "", err
	}
	ext := path.Ext(desiredName)
	base := strings.TrimSuffix(desiredName, ext)
	if base == "" {
		base, ext = desiredName, ""
	}
	for i := 1; i <= 999; i++ {
		suffix := fmt.Sprintf(" (%d)", i)
		if copySuffix != "" {
			suffix = " (" + copySuffix + ")"
			if i > 1 {
				suffix = fmt.Sprintf(" (%s %d)", copySuffix, i)
			}
		}
		name, extension := base, ext
		budget := storage.MaxNameBytes - len(suffix) - len(extension)
		if budget < utf8.UTFMax {
			name, extension = desiredName, ""
			budget = storage.MaxNameBytes - len(suffix)
		}
		if len(name) > budget {
			for !utf8.RuneStart(name[budget]) {
				budget--
			}
			name = name[:budget]
		}
		candidate := name + suffix + extension
		if err := checkSiblingConflict(ctx, db, userID, parentID, candidate, ""); err == nil {
			return candidate, nil
		} else if !errors.Is(err, ErrNameConflict) {
			return "", err
		}
	}
	return "", ErrNameConflict
}

func (s *Service) cloneNodeRecursive(ctx context.Context, userID string, source CopySource, dstParentID *string, dstParentRel string, committed *int, replacement Node) (*Node, error) {
	src := &source.Node
	targetName := replacement.Name
	if replacement.ID == "" {
		var err error
		targetName, err = s.FindUniqueSiblingName(ctx, userID, dstParentID, src.Name, "Copy")
		if err != nil {
			return nil, err
		}
	}
	newRelPath := targetName
	if dstParentRel != "" {
		newRelPath = dstParentRel + "/" + targetName
	}

	dstDisk, err := storage.ResolveUserFile(s.cfg.DataDir, userID, newRelPath)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC().Format(time.RFC3339)
	newID := id.NewUUID()

	if src.Type == "FILE" {
		tempPath := filepath.Join(s.cfg.UploadsDir(), "copy-"+newID)
		defer os.Remove(tempPath)
		var guards []func(*sql.Tx, string) error
		if source.ReadGuard != nil {
			guards = append(guards, source.ReadGuard)
		}
		file, err := storage.OpenIndexedFile(ctx, s.db, s.cfg.DataDir, src.UserID, src.ID, src.SHA256, src.RelPath, guards...)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNodeChanged
		}
		if err != nil {
			return nil, err
		}
		copyErr := storage.CopyOpenedFile(file, tempPath)
		if err := errors.Join(copyErr, file.Close()); err != nil {
			return nil, err
		}
		txContext := ctx
		if replacement.ID != "" || source.ReadGuard != nil {
			txContext = context.WithoutCancel(ctx)
		}
		tx, err := s.db.BeginTx(txContext, nil)
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()
		if err := ChargeQuota(ctx, tx, userID, src.SizeBytes); err != nil {
			return nil, err
		}
		if err := recheckCopyReadGuard(tx, source); err != nil {
			return nil, err
		}
		var backup string
		if replacement.ID != "" {
			backup, err = s.stageTransferReplacement(ctx, tx, userID, replacement, now)
			if err != nil {
				return nil, err
			}
		}
		thumbStatus := src.ThumbStatus
		if thumbStatus == "PENDING" || thumbStatus == "READY" {
			thumbStatus = "NONE"
		}
		result, err := tx.ExecContext(ctx, `
			INSERT INTO nodes (id, user_id, parent_id, name, type, rel_path, size_bytes, mime_type, extension, sha256, thumb_status, is_trashed, created_at, updated_at)
			SELECT ?, ?, ?, ?, 'FILE', ?, ?, ?, ?, ?, ?, 0, ?, ?
			FROM nodes WHERE id = ? AND user_id = ? AND is_trashed = 0 AND rel_path = ? AND size_bytes = ? AND sha256 = ?
			  AND (? IS NULL OR EXISTS (
				SELECT 1 FROM nodes dest WHERE dest.id = ? AND dest.user_id = ? AND dest.is_trashed = 0 AND dest.rel_path = ?))
		`, newID, userID, dstParentID, targetName, newRelPath, src.SizeBytes, src.MimeType, src.Extension, src.SHA256, thumbStatus, now, now,
			src.ID, src.UserID, src.RelPath, src.SizeBytes, src.SHA256, dstParentID, dstParentID, userID, dstParentRel)
		if err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "unique") {
				return nil, ErrNameConflict
			}
			return nil, err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return nil, err
		}
		if count == 0 {
			return nil, ErrNodeChanged
		}
		copied, err := getActiveNode(ctx, tx, userID, newID)
		if err != nil {
			return nil, err
		}
		if backup != "" {
			if err := storage.CommitFileReplacement(ctx, s.db, tx, s.cfg.DataDir, tempPath, dstDisk, backup); err != nil {
				return nil, err
			}
		} else if source.ReadGuard != nil {
			if err := storage.CommitFileMove(ctx, s.db, tx, s.cfg.DataDir, tempPath, dstDisk); err != nil {
				return nil, err
			}
		} else {
			if err := storage.AtomicMove(tempPath, dstDisk); err != nil {
				return nil, err
			}
			if err := tx.Commit(); err != nil {
				_ = os.Remove(dstDisk)
				return nil, err
			}
		}
		(*committed)++
		if s.thumbs != nil && (src.ThumbStatus == "READY" || src.ThumbStatus == "PENDING") {
			s.thumbs.Enqueue(media.Job{NodeID: newID, UserID: userID, Revision: src.SHA256, MimeType: src.MimeType, Ext: src.Extension})
		}
		return copied, nil
	}

	// Pin the source folder and destination while installing the new directory.
	tx, err := s.db.BeginTx(context.WithoutCancel(ctx), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `
		INSERT INTO nodes (id, user_id, parent_id, name, type, rel_path, size_bytes, mime_type, extension, thumb_status, is_trashed, created_at, updated_at)
		SELECT ?, ?, ?, ?, 'FOLDER', ?, 0, 'inode/directory', '', 'NONE', 0, ?, ?
		FROM nodes WHERE id=? AND user_id=? AND type='FOLDER' AND is_trashed=0 AND rel_path=?
		  AND (? IS NULL OR EXISTS (
		    SELECT 1 FROM nodes d WHERE d.id=? AND d.user_id=? AND d.type='FOLDER' AND d.is_trashed=0 AND d.rel_path=?))
	`, newID, userID, dstParentID, targetName, newRelPath, now, now, src.ID, src.UserID, src.RelPath,
		dstParentID, dstParentID, userID, dstParentRel)
	if err != nil {
		return nil, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	if count == 0 {
		return nil, ErrNodeChanged
	}
	if err := recheckCopyReadGuard(tx, source); err != nil {
		return nil, err
	}
	tempDir := filepath.Join(s.cfg.UploadsDir(), "copy-"+newID)
	if err := os.Mkdir(tempDir, 0o750); err != nil {
		return nil, err
	}
	defer os.Remove(tempDir)
	if err := storage.CommitFileMove(ctx, s.db, tx, s.cfg.DataDir, tempDir, dstDisk); err != nil {
		return nil, err
	}

	(*committed)++
	// Clone direct active children recursively
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, user_id, parent_id, name, type, rel_path, size_bytes, mime_type, extension, sha256, thumb_status, created_at, updated_at
		FROM nodes
		WHERE user_id = ? AND parent_id = ? AND is_trashed = 0
	`, src.UserID, src.ID)
	if err != nil {
		return nil, err
	}
	children := make([]Node, 0)
	for rows.Next() {
		var c Node
		if err := rows.Scan(&c.ID, &c.UserID, &c.ParentID, &c.Name, &c.Type, &c.RelPath, &c.SizeBytes, &c.MimeType, &c.Extension, &c.SHA256, &c.ThumbStatus, &c.CreatedAt, &c.UpdatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		children = append(children, c)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	parentRef := newID
	for _, child := range children {
		if !strings.HasPrefix(child.RelPath, src.RelPath+"/") {
			return nil, ErrNodeChanged
		}
		if _, err := s.cloneNodeRecursive(ctx, userID, CopySource{Node: child, ReadGuard: source.ReadGuard}, &parentRef, newRelPath, committed, Node{}); err != nil {
			return nil, err
		}
	}

	return s.GetActiveNode(ctx, userID, newID)
}

func recheckCopyReadGuard(tx *sql.Tx, source CopySource) error {
	if source.ReadGuard != nil {
		if err := source.ReadGuard(tx, source.Node.RelPath); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNodeNotFound
			}
			return err
		}
	}
	return nil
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
	`, userID, utf8.RuneCountInString(prefix), prefix).Scan(&total)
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
	return checkSiblingConflict(ctx, s.db, userID, parentID, name, excludeNodeID)
}

func checkSiblingConflict(ctx context.Context, db rowQuerier, userID string, parentID *string, name, excludeNodeID string) error {
	var existingID string
	err := db.QueryRowContext(ctx, `
		SELECT id FROM nodes
		WHERE user_id = ? AND COALESCE(parent_id, 'ROOT') = COALESCE(NULLIF(?, ''), 'ROOT')
		  AND is_trashed = 0 AND name = ? COLLATE NOCASE AND id != ?
		LIMIT 1
	`, userID, parentID, name, excludeNodeID).Scan(&existingID)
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
	return s.CreateTextFileChecked(ctx, userID, parentID, rawName, content, nil)
}

func (s *Service) CreateTextFileChecked(ctx context.Context, userID string, parentID *string, rawName, content string, guard WriteGuard) (*Node, error) {
	name, err := storage.ValidateName(rawName)
	if err != nil {
		return nil, err
	}
	if len(content) > 5*1024*1024 {
		return nil, ErrTextTooLarge
	}

	sizeBytes := int64(len(content))
	if err := s.CheckQuotaAvailable(ctx, userID, sizeBytes); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := ChargeQuota(ctx, tx, userID, sizeBytes); err != nil {
		return nil, err
	}
	if err := guard.check(tx); err != nil {
		return nil, err
	}
	var parentRel string
	var normalizedParentID *string
	if parentID != nil && strings.TrimSpace(*parentID) != "" {
		pid := strings.TrimSpace(*parentID)
		var parentType string
		err := tx.QueryRowContext(ctx, "SELECT rel_path, type FROM nodes WHERE id = ? AND user_id = ? AND is_trashed = 0", pid, userID).Scan(&parentRel, &parentType)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNodeNotFound
		}
		if err != nil {
			return nil, err
		}
		if parentType != "FOLDER" {
			return nil, ErrNotAFolder
		}
		normalizedParentID = &pid
	}

	if err := checkSiblingConflict(ctx, tx, userID, normalizedParentID, name, ""); err != nil {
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

	f, err := os.OpenFile(diskPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
	if errors.Is(err, os.ErrExist) {
		return nil, ErrNameConflict
	}
	if err != nil {
		return nil, err
	}
	_, writeErr := f.WriteString(content)
	closeErr := f.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		_ = os.Remove(diskPath)
		return nil, err
	}

	realMime, ext := storage.DetectMimeAndExt(diskPath, name)
	shaHex := id.SHA256Hex(content)
	now := time.Now().UTC().Format(time.RFC3339)
	nodeID := id.NewUUID()

	_, err = tx.ExecContext(ctx, `
		INSERT INTO nodes (id, user_id, parent_id, name, type, rel_path, size_bytes, mime_type, extension, sha256, thumb_status, is_trashed, created_at, updated_at)
		VALUES (?, ?, ?, ?, 'FILE', ?, ?, ?, ?, ?, 'NONE', 0, ?, ?)
	`, nodeID, userID, normalizedParentID, name, relPath, sizeBytes, realMime, ext, shaHex, now, now)
	if err != nil {
		_ = os.Remove(diskPath)
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return nil, ErrNameConflict
		}
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		_ = os.Remove(diskPath)
		return nil, err
	}

	return s.GetActiveNode(ctx, userID, nodeID)
}

func (s *Service) UpdateTextContent(ctx context.Context, userID, nodeID, content string) (*Node, error) {
	return s.UpdateTextContentChecked(ctx, userID, nodeID, content, nil, nil)
}

func (s *Service) UpdateTextContentChecked(ctx context.Context, userID, nodeID, content string, expectedSHA256 *string, guard WriteGuard) (*Node, error) {
	if len(content) > 5*1024*1024 {
		return nil, ErrTextTooLarge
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

	if expectedSHA256 != nil {
		if node.SHA256 == "" {
			// Older databases did not record hashes. Only complete previews are editable.
			if node.SizeBytes > maxPreviewTextBytes {
				return nil, ErrNodeChanged
			}
			entry := manifestEntry{ID: node.ID, RelPath: node.RelPath, SizeBytes: node.SizeBytes}
			if err := s.populateLegacyDigest(ctx, userID, &entry); err != nil {
				return nil, err
			}
			node.SHA256 = entry.SHA256
		}
		if *expectedSHA256 != node.SHA256 {
			return nil, ErrNodeChanged
		}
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
	tmpPath := filepath.Join(s.cfg.UploadsDir(), "text-"+id.NewUUID())
	defer os.Remove(tmpPath)
	if err := os.WriteFile(tmpPath, []byte(content), 0o640); err != nil {
		return nil, err
	}
	shaHex := id.SHA256Hex(content)
	now := time.Now().UTC().Format(time.RFC3339)

	tx, err := s.db.BeginTx(context.WithoutCancel(ctx), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `
		UPDATE nodes SET size_bytes = ?, sha256 = ?, updated_at = ?
		WHERE id = ? AND user_id = ? AND is_trashed = 0 AND rel_path = ? AND size_bytes = ? AND sha256 = ?
	`, newSize, shaHex, now, node.ID, userID, node.RelPath, node.SizeBytes, node.SHA256)
	if err != nil {
		return nil, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if affected != 1 {
		return nil, ErrNodeChanged
	}
	if err := guard.check(tx); err != nil {
		return nil, err
	}
	if err := ChargeQuota(ctx, tx, userID, delta); err != nil {
		return nil, err
	}
	// Return the revision written by this transaction even if another edit follows immediately.
	updated, err := getActiveNode(ctx, tx, userID, node.ID)
	if err != nil {
		return nil, err
	}
	if err := storage.CommitFileRevision(ctx, s.db, tx, s.cfg.DataDir, userID, tmpPath, diskPath, false, nil); err != nil {
		return nil, err
	}

	return updated, nil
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
