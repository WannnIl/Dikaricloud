package shares

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"dikaricloud/backend/internal/modules/nodes"
	"dikaricloud/backend/internal/pkg/id"
	"dikaricloud/backend/internal/storage"
)

var (
	ErrInternalShareDenied = errors.New("anda tidak memiliki izin untuk mengakses item bersama ini")
	ErrEditorRequired      = errors.New("hanya kolaborator (EDITOR) yang dapat mengubah atau mengunggah ke folder ini")
	ErrRecipientNotFound   = errors.New("pengguna tujuan tidak ditemukan atau tidak aktif")
	ErrCannotShareToSelf   = errors.New("tidak dapat membagikan item ke akun Anda sendiri")
)

type FamilyMemberOption struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
}

type InternalShareRecord struct {
	ID                   string  `json:"id"`
	NodeID               string  `json:"nodeId"`
	NodeName             string  `json:"nodeName"`
	NodeType             string  `json:"nodeType"`
	OwnerID              string  `json:"ownerId"`
	RecipientID          *string `json:"recipientId"`
	RecipientUsername    *string `json:"recipientUsername"`
	RecipientDisplayName *string `json:"recipientDisplayName"`
	IsFamilyWide         bool    `json:"isFamilyWide"`
	Permission           string  `json:"permission"` // VIEWER | EDITOR
	CreatedAt            string  `json:"createdAt"`
	UpdatedAt            string  `json:"updatedAt"`
}

type CreateInternalShareInput struct {
	NodeID            string `json:"nodeId"`
	RecipientUsername string `json:"recipientUsername"`
	IsFamilyWide      bool   `json:"isFamilyWide"`
	Permission        string `json:"permission"`
}

type SharedWithMeItem struct {
	ShareID          string     `json:"shareId"`
	Permission       string     `json:"permission"`
	IsFamilyWide     bool       `json:"isFamilyWide"`
	OwnerID          string     `json:"ownerId"`
	OwnerUsername    string     `json:"ownerUsername"`
	OwnerDisplayName string     `json:"ownerDisplayName"`
	SharedAt         string     `json:"sharedAt"`
	Node             nodes.Node `json:"node"`
}

type SharedWithMeBrowseResult struct {
	ShareID          string             `json:"shareId"`
	Permission       string             `json:"permission"`
	OwnerUsername    string             `json:"ownerUsername"`
	OwnerDisplayName string             `json:"ownerDisplayName"`
	RootNode         nodes.Node         `json:"rootNode"`
	CurrentFolder    nodes.Node         `json:"currentFolder"`
	Breadcrumbs      []nodes.Breadcrumb `json:"breadcrumbs"`
	Items            []nodes.Node       `json:"items"`
}

func (s *Service) ListFamilyMembers(ctx context.Context, excludeUserID string) ([]FamilyMemberOption, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, username, display_name
		FROM users
		WHERE is_active = 1 AND id != ?
		ORDER BY display_name COLLATE NOCASE ASC
	`, excludeUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]FamilyMemberOption, 0)
	for rows.Next() {
		var m FamilyMemberOption
		if err := rows.Scan(&m.ID, &m.Username, &m.DisplayName); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Service) ListOwnerInternalShares(ctx context.Context, ownerID, nodeID string) ([]InternalShareRecord, error) {
	query := `
		SELECT us.id, us.node_id, n.name, n.type, us.owner_id,
		       us.recipient_id, u.username, u.display_name,
		       us.is_family_wide, us.permission, us.created_at, us.updated_at
		FROM user_shares us
		INNER JOIN nodes n ON n.id = us.node_id
		LEFT JOIN users u ON u.id = us.recipient_id
		WHERE us.owner_id = ? AND n.is_trashed = 0
	`
	args := []any{ownerID}
	if strings.TrimSpace(nodeID) != "" {
		query += " AND us.node_id = ?"
		args = append(args, strings.TrimSpace(nodeID))
	}
	query += " ORDER BY us.created_at DESC"

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]InternalShareRecord, 0)
	for rows.Next() {
		var r InternalShareRecord
		var fwInt int
		if err := rows.Scan(
			&r.ID, &r.NodeID, &r.NodeName, &r.NodeType, &r.OwnerID,
			&r.RecipientID, &r.RecipientUsername, &r.RecipientDisplayName,
			&fwInt, &r.Permission, &r.CreatedAt, &r.UpdatedAt,
		); err != nil {
			return nil, err
		}
		r.IsFamilyWide = fwInt == 1
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Service) CreateInternalShare(ctx context.Context, ownerID string, in CreateInternalShareInput) (*InternalShareRecord, error) {
	node, err := s.nodesSvc.GetActiveNode(ctx, ownerID, strings.TrimSpace(in.NodeID))
	if err != nil {
		return nil, err
	}

	perm := strings.ToUpper(strings.TrimSpace(in.Permission))
	if perm == "" {
		perm = "VIEWER"
	}
	if perm != "VIEWER" && perm != "EDITOR" {
		return nil, errors.New("permission harus VIEWER atau EDITOR")
	}

	now := time.Now().UTC().Format(time.RFC3339)

	var recipientID *string
	var recipientUsername, recipientDisplay *string
	fwInt := 0

	if in.IsFamilyWide {
		fwInt = 1
	} else {
		ident := strings.TrimSpace(in.RecipientUsername)
		if ident == "" {
			return nil, ErrRecipientNotFound
		}
		var rid, uname, dname string
		var activeInt int
		err := s.db.QueryRowContext(ctx, `
			SELECT id, username, display_name, is_active
			FROM users WHERE username = ? OR email = ? LIMIT 1
		`, ident, ident).Scan(&rid, &uname, &dname, &activeInt)
		if errors.Is(err, sql.ErrNoRows) || activeInt != 1 {
			return nil, ErrRecipientNotFound
		}
		if err != nil {
			return nil, err
		}
		if rid == ownerID {
			return nil, ErrCannotShareToSelf
		}
		recipientID = &rid
		recipientUsername = &uname
		recipientDisplay = &dname
	}

	// Upsert if the exact recipient/family-wide share for this node already exists
	var existingID string
	if in.IsFamilyWide {
		_ = s.db.QueryRowContext(ctx, `
			SELECT id FROM user_shares WHERE node_id = ? AND owner_id = ? AND is_family_wide = 1 LIMIT 1
		`, node.ID, ownerID).Scan(&existingID)
	} else {
		_ = s.db.QueryRowContext(ctx, `
			SELECT id FROM user_shares WHERE node_id = ? AND owner_id = ? AND recipient_id = ? LIMIT 1
		`, node.ID, ownerID, *recipientID).Scan(&existingID)
	}

	if existingID != "" {
		if _, err := s.db.ExecContext(ctx, `
			UPDATE user_shares SET permission = ?, updated_at = ? WHERE id = ?
		`, perm, now, existingID); err != nil {
			return nil, err
		}
		list, err := s.ListOwnerInternalShares(ctx, ownerID, node.ID)
		if err == nil {
			for _, item := range list {
				if item.ID == existingID {
					return &item, nil
				}
			}
		}
	}

	shareID := id.NewUUID()
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO user_shares (id, node_id, owner_id, recipient_id, is_family_wide, permission, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, shareID, node.ID, ownerID, recipientID, fwInt, perm, now, now)
	if err != nil {
		return nil, err
	}

	return &InternalShareRecord{
		ID:                   shareID,
		NodeID:               node.ID,
		NodeName:             node.Name,
		NodeType:             node.Type,
		OwnerID:              ownerID,
		RecipientID:          recipientID,
		RecipientUsername:    recipientUsername,
		RecipientDisplayName: recipientDisplay,
		IsFamilyWide:         in.IsFamilyWide,
		Permission:           perm,
		CreatedAt:            now,
		UpdatedAt:            now,
	}, nil
}

func (s *Service) DeleteInternalShare(ctx context.Context, actorUserID, shareID string) (*InternalShareRecord, error) {
	var rec InternalShareRecord
	err := s.db.QueryRowContext(ctx, `
		DELETE FROM user_shares
		WHERE id = ? AND (owner_id = ? OR recipient_id = ?)
		RETURNING id, owner_id, node_id, (SELECT name FROM nodes WHERE nodes.id = user_shares.node_id)
	`, shareID, actorUserID, actorUserID).Scan(&rec.ID, &rec.OwnerID, &rec.NodeID, &rec.NodeName)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

func (s *Service) ListSharedWithMe(ctx context.Context, userID string) ([]SharedWithMeItem, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT us.id, us.permission, us.is_family_wide, us.owner_id, u.username, u.display_name, us.created_at,
		       n.id, n.user_id, n.parent_id, n.name, n.type, n.rel_path, n.size_bytes,
		       n.mime_type, n.extension, n.sha256, n.is_starred, n.thumb_status, n.created_at, n.updated_at,
		       `+nodes.FolderCoverSelectSQL+`
		FROM user_shares us
		INNER JOIN users u ON u.id = us.owner_id
		INNER JOIN nodes n ON n.id = us.node_id
		`+nodes.FolderCoverJoinSQL("n", 0)+`
		WHERE us.owner_id != ? AND (us.recipient_id = ? OR us.is_family_wide = 1)
		  AND u.is_active = 1 AND n.is_trashed = 0
		ORDER BY us.updated_at DESC
	`, userID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]SharedWithMeItem, 0)
	for rows.Next() {
		var item SharedWithMeItem
		var fwInt, isStarredInt int
		var cover nodes.FolderCover
		var coverType, coverExt string
		if err := rows.Scan(
			&item.ShareID, &item.Permission, &fwInt, &item.OwnerID, &item.OwnerUsername, &item.OwnerDisplayName, &item.SharedAt,
			&item.Node.ID, &item.Node.UserID, &item.Node.ParentID, &item.Node.Name, &item.Node.Type, &item.Node.RelPath,
			&item.Node.SizeBytes, &item.Node.MimeType, &item.Node.Extension, &item.Node.SHA256, &isStarredInt,
			&item.Node.ThumbStatus, &item.Node.CreatedAt, &item.Node.UpdatedAt,
			&cover.ID, &cover.Name, &cover.UpdatedAt, &coverType, &cover.MimeType, &coverExt, &cover.Ready,
		); err != nil {
			return nil, err
		}
		item.Node.FolderCover = nodes.FinalizeFolderCover(cover, coverType, coverExt)
		item.IsFamilyWide = fwInt == 1
		item.Node.HasThumbnail = item.Node.ThumbStatus == "READY"
		item.Node.IsShared = true
		if item.Node.Type == "FILE" {
			item.Node.IsSafeStream = storage.IsSafeInlineStreamMime(item.Node.MimeType, item.Node.Extension)
			item.Node.IsTextPreviewable = storage.IsTextPreviewable(item.Node.MimeType, item.Node.Extension)
		}
		item.Node = sanitizeSharedNode(item.Node, item.Node.ID, item.Node.Name, item.Node.RelPath)
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Service) ResolveSharedWithMeTarget(ctx context.Context, actorUserID, shareID, requestedNodeID string) (*InternalShareRecord, string, string, *nodes.Node, *nodes.Node, error) {
	var rec InternalShareRecord
	var fwInt int
	var ownerUsername, ownerDisplayName string
	var rootNode nodes.Node
	var rootStarred int

	err := s.db.QueryRowContext(ctx, `
		SELECT us.id, us.node_id, us.owner_id, us.recipient_id, us.is_family_wide, us.permission, us.created_at, us.updated_at,
		       u.username, u.display_name,
		       n.id, n.user_id, n.parent_id, n.name, n.type, n.rel_path, n.size_bytes,
		       n.mime_type, n.extension, n.sha256, n.is_starred, n.thumb_status, n.created_at, n.updated_at
		FROM user_shares us
		INNER JOIN users u ON u.id = us.owner_id
		INNER JOIN nodes n ON n.id = us.node_id
		WHERE us.id = ? AND us.owner_id != ? AND (us.recipient_id = ? OR us.is_family_wide = 1)
		  AND u.is_active = 1 AND n.is_trashed = 0
		LIMIT 1
	`, strings.TrimSpace(shareID), actorUserID, actorUserID).Scan(
		&rec.ID, &rec.NodeID, &rec.OwnerID, &rec.RecipientID, &fwInt, &rec.Permission, &rec.CreatedAt, &rec.UpdatedAt,
		&ownerUsername, &ownerDisplayName,
		&rootNode.ID, &rootNode.UserID, &rootNode.ParentID, &rootNode.Name, &rootNode.Type, &rootNode.RelPath,
		&rootNode.SizeBytes, &rootNode.MimeType, &rootNode.Extension, &rootNode.SHA256, &rootStarred,
		&rootNode.ThumbStatus, &rootNode.CreatedAt, &rootNode.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", "", nil, nil, nodes.ErrNodeNotFound
	}
	if err != nil {
		return nil, "", "", nil, nil, err
	}
	rec.IsFamilyWide = fwInt == 1
	rec.NodeName = rootNode.Name
	rec.NodeType = rootNode.Type
	enrichSharedNode(&rootNode, rootStarred)

	reqID := strings.TrimSpace(requestedNodeID)
	if reqID == "" || reqID == rootNode.ID {
		return &rec, ownerUsername, ownerDisplayName, &rootNode, &rootNode, nil
	}
	if rootNode.Type != "FOLDER" {
		return nil, "", "", nil, nil, nodes.ErrNodeNotFound
	}
	target, err := s.nodesSvc.GetActiveNode(ctx, rec.OwnerID, reqID)
	if err != nil {
		return nil, "", "", nil, nil, nodes.ErrNodeNotFound
	}
	if !strings.HasPrefix(target.RelPath, rootNode.RelPath+"/") {
		return nil, "", "", nil, nil, nodes.ErrNodeNotFound
	}
	return &rec, ownerUsername, ownerDisplayName, &rootNode, target, nil
}

func (s *Service) BrowseSharedWithMe(ctx context.Context, actorUserID, shareID, subFolderID string) (*SharedWithMeBrowseResult, error) {
	rec, ownerUname, ownerDisplay, rootNode, currFolder, err := s.ResolveSharedWithMeTarget(ctx, actorUserID, shareID, subFolderID)
	if err != nil {
		return nil, err
	}
	if currFolder.Type != "FOLDER" {
		return nil, nodes.ErrNotAFolder
	}

	crumbs := make([]nodes.Breadcrumb, 0)
	walk := currFolder
	for guard := 0; walk != nil && guard < 64; guard++ {
		crumbs = append(crumbs, nodes.Breadcrumb{ID: walk.ID, Name: walk.Name})
		if walk.ID == rootNode.ID || walk.ParentID == nil {
			break
		}
		_, _, _, _, parent, pErr := s.ResolveSharedWithMeTarget(ctx, actorUserID, shareID, *walk.ParentID)
		if pErr != nil {
			break
		}
		walk = parent
	}
	for i, j := 0, len(crumbs)-1; i < j; i, j = i+1, j-1 {
		crumbs[i], crumbs[j] = crumbs[j], crumbs[i]
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT n.id, n.user_id, n.parent_id, n.name, n.type, n.rel_path, n.size_bytes, n.mime_type, n.extension, n.sha256, n.is_starred, n.thumb_status, n.created_at, n.updated_at,
		       `+nodes.FolderCoverSelectSQL+`
		FROM nodes n
		`+nodes.FolderCoverJoinSQL("n", 0)+`
		WHERE n.user_id = ? AND n.parent_id = ? AND n.is_trashed = 0
		ORDER BY CASE WHEN n.type = 'FOLDER' THEN 0 ELSE 1 END ASC, n.name COLLATE NOCASE ASC
	`, rec.OwnerID, currFolder.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]nodes.Node, 0)
	for rows.Next() {
		var n nodes.Node
		var starredInt int
		var cover nodes.FolderCover
		var coverType, coverExt string
		if err := rows.Scan(
			&n.ID, &n.UserID, &n.ParentID, &n.Name, &n.Type, &n.RelPath,
			&n.SizeBytes, &n.MimeType, &n.Extension, &n.SHA256, &starredInt, &n.ThumbStatus, &n.CreatedAt, &n.UpdatedAt,
			&cover.ID, &cover.Name, &cover.UpdatedAt, &coverType, &cover.MimeType, &coverExt, &cover.Ready,
		); err != nil {
			return nil, err
		}
		n.FolderCover = nodes.FinalizeFolderCover(cover, coverType, coverExt)
		enrichSharedNode(&n, starredInt)
		items = append(items, sanitizeSharedNode(n, rootNode.ID, rootNode.Name, rootNode.RelPath))
	}

	safeRoot := sanitizeSharedNode(*rootNode, rootNode.ID, rootNode.Name, rootNode.RelPath)
	safeCurr := sanitizeSharedNode(*currFolder, rootNode.ID, rootNode.Name, rootNode.RelPath)
	return &SharedWithMeBrowseResult{
		ShareID:          rec.ID,
		Permission:       rec.Permission,
		OwnerUsername:    ownerUname,
		OwnerDisplayName: ownerDisplay,
		RootNode:         safeRoot,
		CurrentFolder:    safeCurr,
		Breadcrumbs:      crumbs,
		Items:            items,
	}, nil
}

// currentEditorPath runs under the same writer lock as the change it authorizes.
func currentEditorPath(ctx context.Context, tx *sql.Tx, actor string, grant *InternalShareRecord, targetID string) (string, error) {
	var rel string
	err := tx.QueryRowContext(ctx, `
		WITH RECURSIVE ancestors(id, parent_id) AS (
			SELECT id, parent_id FROM nodes WHERE id = ? AND user_id = ? AND is_trashed = 0
			UNION ALL
			SELECT n.id, n.parent_id FROM nodes n JOIN ancestors a ON n.id = a.parent_id
			WHERE n.user_id = ? AND n.is_trashed = 0
		)
		SELECT target.rel_path FROM nodes target, user_shares us
		JOIN users owner ON owner.id = us.owner_id AND owner.is_active = 1
		JOIN users actor ON actor.id = ? AND actor.is_active = 1
		WHERE target.id = ? AND us.id = ? AND us.owner_id = ? AND us.permission = 'EDITOR'
		  AND (us.recipient_id = actor.id OR us.is_family_wide = 1) AND us.node_id IN (SELECT id FROM ancestors)
	`, targetID, grant.OwnerID, grant.OwnerID, actor, targetID, grant.ID, grant.OwnerID).Scan(&rel)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrInternalShareDenied
	}
	return rel, err
}

func editorWriteGuard(ctx context.Context, actor string, grant *InternalShareRecord, targetID string) nodes.WriteGuard {
	return func(tx *sql.Tx) error {
		_, err := currentEditorPath(ctx, tx, actor, grant, targetID)
		return err
	}
}

func (s *Service) CreateSharedSubfolder(ctx context.Context, actorUserID, shareID, parentFolderID, name string) (*nodes.Node, string, error) {
	rec, _, _, rootNode, targetFolder, err := s.ResolveSharedWithMeTarget(ctx, actorUserID, shareID, parentFolderID)
	if err != nil {
		return nil, "", err
	}
	if rec.Permission != "EDITOR" {
		return nil, "", ErrEditorRequired
	}
	if targetFolder.Type != "FOLDER" {
		return nil, "", nodes.ErrNotAFolder
	}
	created, err := s.nodesSvc.CreateFolderChecked(ctx, rec.OwnerID, &targetFolder.ID, name, editorWriteGuard(ctx, actorUserID, rec, targetFolder.ID))
	if err != nil || created == nil {
		return nil, "", err
	}
	safe := sanitizeSharedNode(*created, rootNode.ID, rootNode.Name, rootNode.RelPath)
	return &safe, rec.OwnerID, nil
}

func (s *Service) CreateSharedTextFile(ctx context.Context, actorUserID, shareID, parentFolderID, name, content string) (*nodes.Node, string, error) {
	rec, _, _, rootNode, targetFolder, err := s.ResolveSharedWithMeTarget(ctx, actorUserID, shareID, parentFolderID)
	if err != nil {
		return nil, "", err
	}
	if rec.Permission != "EDITOR" {
		return nil, "", ErrEditorRequired
	}
	if targetFolder.Type != "FOLDER" {
		return nil, "", nodes.ErrNotAFolder
	}
	created, err := s.nodesSvc.CreateTextFileChecked(ctx, rec.OwnerID, &targetFolder.ID, name, content, editorWriteGuard(ctx, actorUserID, rec, targetFolder.ID))
	if err != nil || created == nil {
		return nil, "", err
	}
	safe := sanitizeSharedNode(*created, rootNode.ID, rootNode.Name, rootNode.RelPath)
	return &safe, rec.OwnerID, nil
}

func (s *Service) UpdateSharedTextContent(ctx context.Context, actorUserID, shareID, targetNodeID, content string, expectedSHA256 *string) (*nodes.Node, string, error) {
	rec, _, _, rootNode, targetNode, err := s.ResolveSharedWithMeTarget(ctx, actorUserID, shareID, targetNodeID)
	if err != nil {
		return nil, "", err
	}
	if rec.Permission != "EDITOR" {
		return nil, "", ErrEditorRequired
	}
	if targetNode.Type != "FILE" {
		return nil, "", errors.New("hanya file yang dapat diedit")
	}
	updated, err := s.nodesSvc.UpdateTextContentChecked(ctx, rec.OwnerID, targetNode.ID, content, expectedSHA256, editorWriteGuard(ctx, actorUserID, rec, targetNode.ID))
	if err != nil || updated == nil {
		return nil, "", err
	}
	safe := sanitizeSharedNode(*updated, rootNode.ID, rootNode.Name, rootNode.RelPath)
	return &safe, rec.OwnerID, nil
}

func (s *Service) UploadSharedFile(ctx context.Context, actorUserID, shareID, parentFolderID, rawFileName string, body io.Reader, declaredSize int64) (*nodes.Node, string, string, error) {
	rec, _, _, rootNode, targetFolder, err := s.ResolveSharedWithMeTarget(ctx, actorUserID, shareID, parentFolderID)
	if err != nil {
		return nil, "", "", err
	}
	if rec.Permission != "EDITOR" {
		return nil, "", "", ErrEditorRequired
	}
	if targetFolder.Type != "FOLDER" {
		return nil, "", "", nodes.ErrNotAFolder
	}

	cleanName, err := storage.SanitizeUploadSegment(rawFileName)
	if err != nil {
		return nil, "", "", err
	}
	if declaredSize > 0 {
		if err := s.nodesSvc.CheckQuotaAvailable(ctx, rec.OwnerID, declaredSize); err != nil {
			return nil, "", "", err
		}
	}

	tmpPath, written, err := s.stageSharedUpload(body, declaredSize)
	if err != nil {
		return nil, "", "", err
	}
	defer os.Remove(tmpPath)
	return s.publishSharedUpload(ctx, actorUserID, rec, rootNode, targetFolder, cleanName, tmpPath, written)
}

func (s *Service) stageSharedUpload(body io.Reader, limit int64) (string, int64, error) {
	tmpPath := filepath.Join(s.cfg.UploadsDir(), "shared-"+id.NewUUID()+".part")
	out, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
	if err != nil {
		return "", 0, fmt.Errorf("create temp upload: %w", err)
	}

	buf := make([]byte, 128*1024)
	written, copyErr := io.CopyBuffer(out, io.LimitReader(body, limit+1), buf)
	if copyErr == nil && written > limit {
		copyErr = nodes.ErrQuotaExceeded
	}
	if copyErr == nil {
		copyErr = out.Sync()
	}
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(tmpPath)
		return "", 0, copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return "", 0, closeErr
	}

	return tmpPath, written, nil
}

func (s *Service) publishSharedUpload(ctx context.Context, actorUserID string, rec *InternalShareRecord, rootNode, targetFolder *nodes.Node, cleanName, tmpPath string, written int64) (*nodes.Node, string, string, error) {
	realMime, ext := storage.DetectMimeAndExt(tmpPath, cleanName)
	shaHex, err := storage.ComputeFileSHA256(tmpPath)
	if err != nil {
		return nil, "", "", err
	}
	var prepared *storage.PreparedDedup
	if s.cfg.SmartDedupEnabled {
		prepared, err = storage.PrepareDedup(ctx, s.db, s.cfg.DataDir, shaHex, written)
		if err != nil {
			return nil, "", "", err
		}
		defer prepared.Close()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, "", "", err
	}
	defer tx.Rollback()
	if err := nodes.ChargeQuota(ctx, tx, rec.OwnerID, written); err != nil {
		return nil, "", "", err
	}
	parentRel, err := currentEditorPath(ctx, tx, actorUserID, rec, targetFolder.ID)
	if err != nil {
		return nil, "", "", err
	}
	finalName, err := nodes.FindUniqueSiblingName(ctx, tx, rec.OwnerID, &targetFolder.ID, cleanName, "")
	if err != nil {
		return nil, "", "", err
	}
	finalRelPath := parentRel + "/" + finalName
	dstDisk, err := storage.ResolveUserFile(s.cfg.DataDir, rec.OwnerID, finalRelPath)
	if err != nil {
		return nil, "", "", err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	nodeID := id.NewUUID()
	_, err = tx.ExecContext(ctx, `
		INSERT INTO nodes (id, user_id, parent_id, name, type, rel_path, size_bytes, mime_type, extension, sha256, thumb_status, is_trashed, created_at, updated_at)
		VALUES (?, ?, ?, ?, 'FILE', ?, ?, ?, ?, ?, 'NONE', 0, ?, ?)
	`, nodeID, rec.OwnerID, targetFolder.ID, finalName, finalRelPath, written, realMime, ext, shaHex, now, now)
	if err != nil {
		return nil, "", "", err
	}
	linked := false
	if s.cfg.SmartDedupEnabled {
		linked, err = storage.LinkVerifiedUpload(ctx, tx, s.cfg.DataDir, rec.OwnerID, finalRelPath, dstDisk, shaHex, written, prepared)
		if err != nil {
			return nil, "", "", err
		}
	}
	if !linked {
		if err := storage.AtomicMove(tmpPath, dstDisk); err != nil {
			return nil, "", "", err
		}
	}
	if err := tx.Commit(); err != nil {
		_ = os.Remove(dstDisk)
		return nil, "", "", err
	}

	created, err := s.nodesSvc.GetActiveNode(ctx, rec.OwnerID, nodeID)
	if err != nil || created == nil {
		return created, "", rec.OwnerID, err
	}
	diskRelPath := created.RelPath
	safe := sanitizeSharedNode(*created, rootNode.ID, rootNode.Name, rootNode.RelPath)
	return &safe, diskRelPath, rec.OwnerID, nil
}

// sanitizeSharedNode strips the owner's private ancestor paths, private parent folder IDs, and personal star state.
func sanitizeSharedNode(n nodes.Node, rootID, rootName, rootRelPath string) nodes.Node {
	n.IsStarred = false
	n.UserID = ""
	if n.ID == rootID {
		n.ParentID = nil
		n.RelPath = rootName
		return n
	}
	if rel, ok := strings.CutPrefix(n.RelPath, rootRelPath+"/"); ok {
		n.RelPath = rootName + "/" + rel
	} else {
		n.RelPath = n.Name
	}
	return n
}

func enrichSharedNode(n *nodes.Node, _ int) {
	n.IsStarred = false
	n.HasThumbnail = n.ThumbStatus == "READY"
	n.IsShared = true
	if n.Type == "FILE" {
		n.IsSafeStream = storage.IsSafeInlineStreamMime(n.MimeType, n.Extension)
		n.IsTextPreviewable = storage.IsTextPreviewable(n.MimeType, n.Extension)
	}
}
