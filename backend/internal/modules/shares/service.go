package shares

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"dikaricloud/backend/internal/config"
	"dikaricloud/backend/internal/modules/auth"
	"dikaricloud/backend/internal/modules/nodes"
	"dikaricloud/backend/internal/pkg/id"
	"dikaricloud/backend/internal/storage"
)

var (
	ErrShareNotFound      = errors.New("tautan berbagi tidak ditemukan atau telah dicabut")
	ErrShareExpired       = errors.New("tautan berbagi ini telah melewati batas waktu kedaluwarsa")
	ErrShareDownloadLimit = errors.New("batas maksimum unduhan pada tautan berbagi ini telah tercapai")
	ErrShareAuthRequired  = errors.New("tautan ini dilindungi password")
	ErrShareWrongPass     = errors.New("password tautan berbagi salah")
	ErrShareViewOnly      = errors.New("pemilik menonaktifkan fitur unduh pada tautan ini (View Only)")
)

type ShareRecord struct {
	ID                string             `json:"id"`
	Token             string             `json:"token"`
	NodeID            string             `json:"nodeId"`
	NodeName          string             `json:"nodeName"`
	NodeType          string             `json:"nodeType"`
	SizeBytes         int64              `json:"sizeBytes"`
	MimeType          string             `json:"mimeType"`
	Extension         string             `json:"extension"`
	HasThumbnail      bool               `json:"hasThumbnail"`
	IsSafeStream      bool               `json:"isSafeStream"`
	IsTextPreviewable bool               `json:"isTextPreviewable"`
	NodeUpdatedAt     string             `json:"nodeUpdatedAt"`
	FolderCover       *nodes.FolderCover `json:"folderCover,omitempty"`
	HasPassword       bool               `json:"hasPassword"`
	Permission        string             `json:"permission"`
	ExpiresAt         *string            `json:"expiresAt"`
	IsExpired         bool               `json:"isExpired"`
	MaxDownloads      int                `json:"maxDownloads"`
	DownloadCount     int                `json:"downloadCount"`
	AccessCount       int64              `json:"accessCount"`
	IsActive          bool               `json:"isActive"`
	CreatedAt         string             `json:"createdAt"`
	UpdatedAt         string             `json:"updatedAt"`
}

type CreateShareInput struct {
	NodeID       string  `json:"nodeId"`
	Password     string  `json:"password"`
	ExpiresAt    *string `json:"expiresAt"`
	Permission   string  `json:"permission"` // "VIEW_ONLY" | "ALLOW_DOWNLOAD"
	MaxDownloads int     `json:"maxDownloads"`
}

type UpdateShareInput struct {
	Password      *string `json:"password"`
	ClearPassword bool    `json:"clearPassword"`
	ExpiresAt     *string `json:"expiresAt"`
	ClearExpiry   bool    `json:"clearExpiry"`
	Permission    *string `json:"permission"`
	MaxDownloads  *int    `json:"maxDownloads"`
	IsActive      *bool   `json:"isActive"`
}

type PublicShareInfo struct {
	Token         string  `json:"token"`
	Name          string  `json:"name"`
	Type          string  `json:"type"`
	Permission    string  `json:"permission"`
	HasPassword   bool    `json:"hasPassword"`
	ExpiresAt     *string `json:"expiresAt"`
	MaxDownloads  int     `json:"maxDownloads"`
	DownloadCount int     `json:"downloadCount"`
}

type PublicNodeItem struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	Type              string `json:"type"`
	SizeBytes         int64  `json:"sizeBytes"`
	MimeType          string `json:"mimeType"`
	Extension         string `json:"extension"`
	HasThumbnail      bool   `json:"hasThumbnail"`
	IsSafeStream      bool   `json:"isSafeStream"`
	IsTextPreviewable bool   `json:"isTextPreviewable"`
	UpdatedAt         string `json:"updatedAt"`
}

type PublicShareContent struct {
	RequiresPassword bool               `json:"requiresPassword"`
	Share            PublicShareInfo    `json:"share"`
	RootNode         *PublicNodeItem    `json:"rootNode,omitempty"`
	CurrentFolder    *PublicNodeItem    `json:"currentFolder,omitempty"`
	Breadcrumbs      []nodes.Breadcrumb `json:"breadcrumbs,omitempty"`
	Items            []PublicNodeItem   `json:"items,omitempty"`
}

type ResolvedShare struct {
	ID            string
	Token         string
	CreatorID     string
	PasswordHash  *string
	Permission    string
	ExpiresAt     *string
	MaxDownloads  int
	DownloadCount int
	RootNode      nodes.Node
}

type Service struct {
	db       *sql.DB
	cfg      *config.Config
	nodesSvc *nodes.Service
}

func NewService(db *sql.DB, cfg *config.Config, nodesSvc *nodes.Service) *Service {
	return &Service{db: db, cfg: cfg, nodesSvc: nodesSvc}
}

func parseFlexibleRFC3339(raw string) (time.Time, error) {
	s := strings.TrimSpace(raw)
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, nil
	}
	return time.Parse(time.RFC3339, s)
}

func (s *Service) ListUserShares(ctx context.Context, userID string) ([]ShareRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT sh.id, sh.token, sh.node_id, n.name, n.type, n.size_bytes,
		       n.mime_type, n.extension, n.thumb_status, n.updated_at,
		       `+nodes.FolderCoverSelectSQL+`,
		       sh.password_hash, sh.permission, sh.expires_at, sh.max_downloads, sh.download_count, sh.access_count, sh.is_active, sh.created_at, sh.updated_at
		FROM shares sh
		INNER JOIN nodes n ON n.id = sh.node_id
		`+nodes.FolderCoverJoinSQL("n", 0)+`
		WHERE sh.creator_id = ? AND n.is_trashed = 0
		ORDER BY sh.created_at DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	now := time.Now().UTC()
	out := make([]ShareRecord, 0)
	for rows.Next() {
		var r ShareRecord
		var pwdHash *string
		var activeInt int
		var thumbStatus, coverType, coverExt string
		var cover nodes.FolderCover
		if err := rows.Scan(
			&r.ID, &r.Token, &r.NodeID, &r.NodeName, &r.NodeType, &r.SizeBytes,
			&r.MimeType, &r.Extension, &thumbStatus, &r.NodeUpdatedAt,
			&cover.ID, &cover.Name, &cover.UpdatedAt, &coverType, &cover.MimeType, &coverExt, &cover.Ready,
			&pwdHash, &r.Permission, &r.ExpiresAt, &r.MaxDownloads, &r.DownloadCount, &r.AccessCount, &activeInt, &r.CreatedAt, &r.UpdatedAt,
		); err != nil {
			return nil, err
		}
		r.HasThumbnail = thumbStatus == "READY"
		if r.NodeType == "FILE" {
			r.IsSafeStream = storage.IsSafeInlineStreamMime(r.MimeType, r.Extension)
			r.IsTextPreviewable = storage.IsTextPreviewable(r.MimeType, r.Extension)
		}
		r.FolderCover = nodes.FinalizeFolderCover(cover, coverType, coverExt)
		r.HasPassword = pwdHash != nil && *pwdHash != ""
		r.IsActive = activeInt == 1
		if r.ExpiresAt != nil && *r.ExpiresAt != "" {
			if exp, err := parseFlexibleRFC3339(*r.ExpiresAt); err == nil && !exp.After(now) {
				r.IsExpired = true
			}
		}
		if r.MaxDownloads > 0 && r.DownloadCount >= r.MaxDownloads {
			r.IsExpired = true
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Service) CreateShare(ctx context.Context, userID string, in CreateShareInput) (*ShareRecord, error) {
	node, err := s.nodesSvc.GetActiveNode(ctx, userID, strings.TrimSpace(in.NodeID))
	if err != nil {
		return nil, err
	}

	perm := strings.ToUpper(strings.TrimSpace(in.Permission))
	if perm == "" {
		perm = "ALLOW_DOWNLOAD"
	}
	if perm != "VIEW_ONLY" && perm != "ALLOW_DOWNLOAD" {
		return nil, errors.New("permission harus VIEW_ONLY atau ALLOW_DOWNLOAD")
	}

	var pwdHash *string
	if strings.TrimSpace(in.Password) != "" {
		h, err := auth.HashPassword(in.Password)
		if err != nil {
			return nil, err
		}
		pwdHash = &h
	}

	var expiresStr *string
	if in.ExpiresAt != nil && strings.TrimSpace(*in.ExpiresAt) != "" {
		expTime, err := parseFlexibleRFC3339(*in.ExpiresAt)
		if err != nil {
			return nil, errors.New("format tanggal kedaluwarsa harus RFC3339 (ISO-8601)")
		}
		if !expTime.After(time.Now().UTC()) {
			return nil, errors.New("tanggal kedaluwarsa harus berada di masa depan")
		}
		formatted := expTime.UTC().Format(time.RFC3339)
		expiresStr = &formatted
	}

	maxDL := in.MaxDownloads
	if maxDL < 0 {
		maxDL = 0
	}

	token, err := id.NewToken(18)
	if err != nil {
		return nil, err
	}
	shareID := id.NewUUID()
	now := time.Now().UTC().Format(time.RFC3339)

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO shares (id, token, node_id, creator_id, password_hash, permission, expires_at, max_downloads, download_count, access_count, is_active, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0, 0, 1, ?, ?)
	`, shareID, token, node.ID, userID, pwdHash, perm, expiresStr, maxDL, now, now)
	if err != nil {
		return nil, err
	}

	return &ShareRecord{
		ID:                shareID,
		Token:             token,
		NodeID:            node.ID,
		NodeName:          node.Name,
		NodeType:          node.Type,
		SizeBytes:         node.SizeBytes,
		MimeType:          node.MimeType,
		Extension:         node.Extension,
		HasThumbnail:      node.HasThumbnail,
		IsSafeStream:      node.IsSafeStream,
		IsTextPreviewable: node.IsTextPreviewable,
		NodeUpdatedAt:     node.UpdatedAt,
		HasPassword:       pwdHash != nil,
		Permission:    perm,
		ExpiresAt:     expiresStr,
		IsExpired:     false,
		MaxDownloads:  maxDL,
		DownloadCount: 0,
		AccessCount:   0,
		IsActive:      true,
		CreatedAt:     now,
		UpdatedAt:     now,
	}, nil
}

func (s *Service) UpdateShare(ctx context.Context, userID, shareID string, in UpdateShareInput) (*ShareRecord, error) {
	var pwdHash *string
	var perm string
	var expiresAt *string
	var activeInt, maxDL int

	err := s.db.QueryRowContext(ctx, `
		SELECT password_hash, permission, expires_at, max_downloads, is_active
		FROM shares WHERE id = ? AND creator_id = ?
	`, shareID, userID).Scan(&pwdHash, &perm, &expiresAt, &maxDL, &activeInt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrShareNotFound
	}
	if err != nil {
		return nil, err
	}

	if in.ClearPassword {
		pwdHash = nil
	} else if in.Password != nil && strings.TrimSpace(*in.Password) != "" {
		h, err := auth.HashPassword(*in.Password)
		if err != nil {
			return nil, err
		}
		pwdHash = &h
	}

	if in.ClearExpiry {
		expiresAt = nil
	} else if in.ExpiresAt != nil && strings.TrimSpace(*in.ExpiresAt) != "" {
		expTime, err := parseFlexibleRFC3339(*in.ExpiresAt)
		if err != nil {
			return nil, errors.New("format tanggal kedaluwarsa harus RFC3339 (ISO-8601)")
		}
		formatted := expTime.UTC().Format(time.RFC3339)
		expiresAt = &formatted
	}

	if in.Permission != nil {
		p := strings.ToUpper(strings.TrimSpace(*in.Permission))
		if p != "VIEW_ONLY" && p != "ALLOW_DOWNLOAD" {
			return nil, errors.New("permission harus VIEW_ONLY atau ALLOW_DOWNLOAD")
		}
		perm = p
	}

	if in.MaxDownloads != nil {
		if *in.MaxDownloads < 0 {
			maxDL = 0
		} else {
			maxDL = *in.MaxDownloads
		}
	}

	if in.IsActive != nil {
		if *in.IsActive {
			activeInt = 1
		} else {
			activeInt = 0
		}
	}

	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := s.db.ExecContext(ctx, `
		UPDATE shares
		SET password_hash = ?, permission = ?, expires_at = ?, max_downloads = ?, is_active = ?, updated_at = ?
		WHERE id = ? AND creator_id = ?
	`, pwdHash, perm, expiresAt, maxDL, activeInt, now, shareID, userID); err != nil {
		return nil, err
	}

	list, err := s.ListUserShares(ctx, userID)
	if err != nil {
		return nil, err
	}
	for _, item := range list {
		if item.ID == shareID {
			return &item, nil
		}
	}
	return nil, ErrShareNotFound
}

func (s *Service) DeleteShare(ctx context.Context, userID, shareID string) (bool, error) {
	res, err := s.db.ExecContext(ctx, "DELETE FROM shares WHERE id = ? AND creator_id = ?", shareID, userID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ResolvePublicShare validates active status, owner status, non-trashed node, and expiration.
func (s *Service) ResolvePublicShare(ctx context.Context, token string) (*ResolvedShare, error) {
	var rs ResolvedShare
	var shareActive, ownerActive, nodeTrashed int

	err := s.db.QueryRowContext(ctx, `
		SELECT sh.id, sh.token, sh.creator_id, sh.password_hash, sh.permission, sh.expires_at, sh.max_downloads, sh.download_count, sh.is_active,
		       u.is_active,
		       n.id, n.user_id, n.parent_id, n.name, n.type, n.rel_path, n.size_bytes,
		       n.mime_type, n.extension, n.thumb_status, n.is_trashed, n.created_at, n.updated_at
		FROM shares sh
		INNER JOIN users u ON u.id = sh.creator_id
		INNER JOIN nodes n ON n.id = sh.node_id
		WHERE sh.token = ?
		LIMIT 1
	`, strings.TrimSpace(token)).Scan(
		&rs.ID, &rs.Token, &rs.CreatorID, &rs.PasswordHash, &rs.Permission, &rs.ExpiresAt, &rs.MaxDownloads, &rs.DownloadCount, &shareActive,
		&ownerActive,
		&rs.RootNode.ID, &rs.RootNode.UserID, &rs.RootNode.ParentID, &rs.RootNode.Name, &rs.RootNode.Type,
		&rs.RootNode.RelPath, &rs.RootNode.SizeBytes, &rs.RootNode.MimeType, &rs.RootNode.Extension,
		&rs.RootNode.ThumbStatus, &nodeTrashed, &rs.RootNode.CreatedAt, &rs.RootNode.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrShareNotFound
	}
	if err != nil {
		return nil, err
	}

	if shareActive != 1 || ownerActive != 1 || nodeTrashed != 0 {
		return nil, ErrShareNotFound
	}

	if rs.ExpiresAt != nil && *rs.ExpiresAt != "" {
		exp, err := parseFlexibleRFC3339(*rs.ExpiresAt)
		if err == nil && !exp.After(time.Now().UTC()) {
			return nil, ErrShareExpired
		}
	}

	rs.RootNode.HasThumbnail = rs.RootNode.ThumbStatus == "READY"
	if rs.RootNode.Type == "FILE" {
		rs.RootNode.IsSafeStream = storage.IsSafeInlineStreamMime(rs.RootNode.MimeType, rs.RootNode.Extension)
		rs.RootNode.IsTextPreviewable = storage.IsTextPreviewable(rs.RootNode.MimeType, rs.RootNode.Extension)
	}
	return &rs, nil
}

func (s *Service) VerifySharePasswordAndSign(rs *ResolvedShare, plainPassword string, ttl time.Duration) (string, time.Time, error) {
	if rs.PasswordHash == nil || *rs.PasswordHash == "" {
		exp := time.Now().UTC().Add(ttl)
		return s.signGuestGrant(rs.ID, "", exp), exp, nil
	}
	ok, err := auth.VerifyPassword(plainPassword, *rs.PasswordHash)
	if err != nil || !ok {
		return "", time.Time{}, ErrShareWrongPass
	}
	exp := time.Now().UTC().Add(ttl)
	fp := id.SHA256Hex(*rs.PasswordHash)[:16]
	return s.signGuestGrant(rs.ID, fp, exp), exp, nil
}

func (s *Service) IsShareUnlocked(rs *ResolvedShare, cookieVal string) bool {
	if rs.PasswordHash == nil || *rs.PasswordHash == "" {
		return true
	}
	parts := strings.Split(cookieVal, ".")
	if len(parts) != 4 {
		return false
	}
	shareID, expStr, fp, sigHex := parts[0], parts[1], parts[2], parts[3]
	if shareID != rs.ID {
		return false
	}
	expUnix, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().UTC().Unix() >= expUnix {
		return false
	}
	expectedFP := id.SHA256Hex(*rs.PasswordHash)[:16]
	if fp != expectedFP {
		return false
	}
	expectedToken := s.signGuestGrant(shareID, fp, time.Unix(expUnix, 0).UTC())
	expectedParts := strings.Split(expectedToken, ".")
	if len(expectedParts) != 4 {
		return false
	}
	return hmac.Equal([]byte(sigHex), []byte(expectedParts[3]))
}

func (s *Service) signGuestGrant(shareID, pwdFingerprint string, exp time.Time) string {
	payload := fmt.Sprintf("%s.%d.%s", shareID, exp.Unix(), pwdFingerprint)
	mac := hmac.New(sha256.New, []byte(s.cfg.AppSecret))
	_, _ = mac.Write([]byte(payload))
	sig := hex.EncodeToString(mac.Sum(nil))
	return payload + "." + sig
}

// ResolveTargetWithinShare strictly guarantees that requestedNodeID is either the shared root node
// itself or an active descendant inside the shared root folder.
func (s *Service) ResolveTargetWithinShare(ctx context.Context, rs *ResolvedShare, requestedNodeID string) (*nodes.Node, error) {
	reqID := strings.TrimSpace(requestedNodeID)
	if reqID == "" || reqID == rs.RootNode.ID {
		return &rs.RootNode, nil
	}
	if rs.RootNode.Type != "FOLDER" {
		return nil, ErrShareNotFound
	}
	target, err := s.nodesSvc.GetActiveNode(ctx, rs.CreatorID, reqID)
	if err != nil {
		return nil, ErrShareNotFound
	}
	if !strings.HasPrefix(target.RelPath, rs.RootNode.RelPath+"/") {
		return nil, ErrShareNotFound
	}
	return target, nil
}

func (s *Service) GetUnlockedShareContent(ctx context.Context, rs *ResolvedShare, subFolderID string, incrementAccess bool) (*PublicShareContent, error) {
	if incrementAccess {
		_, _ = s.db.ExecContext(ctx, "UPDATE shares SET access_count = access_count + 1 WHERE id = ?", rs.ID)
	}

	info := PublicShareInfo{
		Token:         rs.Token,
		Name:          rs.RootNode.Name,
		Type:          rs.RootNode.Type,
		Permission:    rs.Permission,
		HasPassword:   rs.PasswordHash != nil && *rs.PasswordHash != "",
		ExpiresAt:     rs.ExpiresAt,
		MaxDownloads:  rs.MaxDownloads,
		DownloadCount: rs.DownloadCount,
	}
	rootItem := toPublicItem(&rs.RootNode)

	if rs.RootNode.Type == "FILE" {
		return &PublicShareContent{
			RequiresPassword: false,
			Share:            info,
			RootNode:         &rootItem,
		}, nil
	}

	currFolder, err := s.ResolveTargetWithinShare(ctx, rs, subFolderID)
	if err != nil {
		return nil, err
	}
	if currFolder.Type != "FOLDER" {
		return nil, nodes.ErrNotAFolder
	}

	// Build breadcrumbs scoped strictly from shared root down to currFolder (never exposing owner's ancestor folders!)
	crumbs := make([]nodes.Breadcrumb, 0)
	walk := currFolder
	for guard := 0; walk != nil && guard < 64; guard++ {
		crumbs = append(crumbs, nodes.Breadcrumb{ID: walk.ID, Name: walk.Name})
		if walk.ID == rs.RootNode.ID || walk.ParentID == nil {
			break
		}
		parent, pErr := s.ResolveTargetWithinShare(ctx, rs, *walk.ParentID)
		if pErr != nil {
			break
		}
		walk = parent
	}
	for i, j := 0, len(crumbs)-1; i < j; i, j = i+1, j-1 {
		crumbs[i], crumbs[j] = crumbs[j], crumbs[i]
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT id, user_id, parent_id, name, type, rel_path, size_bytes, mime_type, extension, thumb_status, created_at, updated_at
		FROM nodes
		WHERE user_id = ? AND parent_id = ? AND is_trashed = 0
		ORDER BY CASE WHEN type = 'FOLDER' THEN 0 ELSE 1 END ASC, name COLLATE NOCASE ASC
	`, rs.CreatorID, currFolder.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]PublicNodeItem, 0)
	for rows.Next() {
		var n nodes.Node
		if err := rows.Scan(
			&n.ID, &n.UserID, &n.ParentID, &n.Name, &n.Type, &n.RelPath,
			&n.SizeBytes, &n.MimeType, &n.Extension, &n.ThumbStatus, &n.CreatedAt, &n.UpdatedAt,
		); err != nil {
			return nil, err
		}
		n.HasThumbnail = n.ThumbStatus == "READY"
		if n.Type == "FILE" {
			n.IsSafeStream = storage.IsSafeInlineStreamMime(n.MimeType, n.Extension)
			n.IsTextPreviewable = storage.IsTextPreviewable(n.MimeType, n.Extension)
		}
		items = append(items, toPublicItem(&n))
	}

	currPub := toPublicItem(currFolder)
	return &PublicShareContent{
		RequiresPassword: false,
		Share:            info,
		RootNode:         &rootItem,
		CurrentFolder:    &currPub,
		Breadcrumbs:      crumbs,
		Items:            items,
	}, nil
}

func toPublicItem(n *nodes.Node) PublicNodeItem {
	return PublicNodeItem{
		ID:                n.ID,
		Name:              n.Name,
		Type:              n.Type,
		SizeBytes:         n.SizeBytes,
		MimeType:          n.MimeType,
		Extension:         n.Extension,
		HasThumbnail:      n.HasThumbnail,
		IsSafeStream:      n.IsSafeStream,
		IsTextPreviewable: n.IsTextPreviewable,
		UpdatedAt:         n.UpdatedAt,
	}
}

func (s *Service) reserveDownload(ctx context.Context, rs *ResolvedShare, startsDownload bool) error {
	result, err := s.db.ExecContext(ctx, `
		UPDATE shares SET download_count = download_count + CASE WHEN max_downloads > 0 OR ? THEN 1 ELSE 0 END
		WHERE id = ? AND is_active = 1 AND permission = 'ALLOW_DOWNLOAD' AND password_hash IS ?
		  AND (expires_at IS NULL OR unixepoch(expires_at) > unixepoch())
		  AND (max_downloads = 0 OR download_count < max_downloads)
		  AND EXISTS (SELECT 1 FROM users WHERE id = creator_id AND is_active = 1)
		  AND EXISTS (SELECT 1 FROM nodes WHERE id = node_id AND is_trashed = 0)
	`, startsDownload, rs.ID, rs.PasswordHash)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil || count > 0 {
		return err
	}
	current, err := s.ResolvePublicShare(ctx, rs.Token)
	if err != nil {
		return err
	}
	if current.MaxDownloads > 0 && current.DownloadCount >= current.MaxDownloads {
		return ErrShareDownloadLimit
	}
	return ErrShareNotFound
}
