package admin

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"dikaricloud/backend/internal/config"
	"dikaricloud/backend/internal/database"
	"dikaricloud/backend/internal/modules/auth"
	"dikaricloud/backend/internal/pkg/id"
	"dikaricloud/backend/internal/storage"
)

var (
	ErrDuplicateUser  = errors.New("username atau email sudah terdaftar")
	ErrCannotSelfHarm = errors.New("anda tidak dapat menonaktifkan, menurunkan role, atau menghapus akun Anda sendiri")
	ErrLastAdmin      = errors.New("sistem wajib memiliki minimal satu akun Administrator aktif")
	ErrUserNotFound   = errors.New("pengguna tidak ditemukan")
	ErrInviteNotFound = errors.New("undangan tidak ditemukan")
	ErrInviteUsesLow  = errors.New("batas pemakaian tidak boleh lebih rendah dari jumlah akun yang sudah terdaftar")
	ErrInviteSettings = errors.New("pengaturan undangan tidak valid")

	usernameRegex = regexp.MustCompile(`^[a-zA-Z0-9._-]{3,40}$`)
)

type UserSummary struct {
	auth.User
	IsLocked    bool `json:"isLocked"`
	FileCount   int  `json:"fileCount"`
	FolderCount int  `json:"folderCount"`
	ShareCount  int  `json:"shareCount"`
}

type RecentSystemFile struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	SizeBytes     int64  `json:"sizeBytes"`
	MimeType      string `json:"mimeType"`
	OwnerID       string `json:"ownerId"`
	OwnerUsername string `json:"ownerUsername"`
	UpdatedAt     string `json:"updatedAt"`
}

type ServerStats struct {
	Disk                     storage.DiskUsage     `json:"disk"`
	TotalUsers               int                   `json:"totalUsers"`
	ActiveUsers              int                   `json:"activeUsers"`
	TotalFiles               int                   `json:"totalFiles"`
	TotalFolders             int                   `json:"totalFolders"`
	TrashedItems             int                   `json:"trashedItems"`
	ActiveShares             int                   `json:"activeShares"`
	TotalDriveUsedBytes      int64                 `json:"totalDriveUsedBytes"`
	TotalTrashBytes          int64                 `json:"totalTrashBytes"`
	TotalAllocatedQuotaBytes int64                 `json:"totalAllocatedQuotaBytes"`
	SmartDedupEnabled        bool                  `json:"smartDedupEnabled"`
	DuplicateSavingsBytes    int64                 `json:"duplicateSavingsBytes"`
	Backups                  []database.BackupInfo `json:"backups"`
	Users                    []UserSummary         `json:"users"`
	RecentFiles              []RecentSystemFile    `json:"recentFiles"`
}

type CreateUserInput struct {
	Username    string `json:"username"`
	Email       string `json:"email"`
	DisplayName string `json:"displayName"`
	Password    string `json:"password"`
	Role        string `json:"role"`
	QuotaBytes  *int64 `json:"quotaBytes"`
}

type UpdateUserInput struct {
	Email         *string `json:"email"`
	DisplayName   *string `json:"displayName"`
	Password      *string `json:"password"`
	Role          *string `json:"role"`
	QuotaBytes    *int64  `json:"quotaBytes"`
	IsActive      *bool   `json:"isActive"`
	UnlockAccount bool    `json:"unlockAccount"`
}

type Service struct {
	db  *sql.DB
	cfg *config.Config
}

func NewService(db *sql.DB, cfg *config.Config) *Service {
	return &Service{db: db, cfg: cfg}
}

func (s *Service) GetStats(ctx context.Context) (*ServerStats, error) {
	disk, err := storage.GetDiskUsage(s.cfg.DataDir)
	if err != nil {
		disk = storage.DiskUsage{}
	}

	users, err := s.ListUsers(ctx)
	if err != nil {
		return nil, err
	}

	stats := &ServerStats{
		SmartDedupEnabled: s.cfg.SmartDedupEnabled,
		Disk:              disk,
		TotalUsers:        len(users),
		Users:             users,
		RecentFiles:       make([]RecentSystemFile, 0),
	}

	for _, u := range users {
		if u.IsActive {
			stats.ActiveUsers++
		}
		stats.TotalDriveUsedBytes += u.UsedBytes
		if u.QuotaBytes > 0 {
			stats.TotalAllocatedQuotaBytes += u.QuotaBytes
		}
	}

	_ = s.db.QueryRowContext(ctx, "SELECT COUNT(1) FROM nodes WHERE type = 'FILE' AND is_trashed = 0").Scan(&stats.TotalFiles)
	_ = s.db.QueryRowContext(ctx, "SELECT COUNT(1) FROM nodes WHERE type = 'FOLDER' AND is_trashed = 0").Scan(&stats.TotalFolders)
	_ = s.db.QueryRowContext(ctx, "SELECT COUNT(1) FROM nodes WHERE is_trashed = 1 AND trash_root_item = 1").Scan(&stats.TrashedItems)
	_ = s.db.QueryRowContext(ctx, "SELECT COALESCE(SUM(size_bytes), 0) FROM nodes WHERE type = 'FILE' AND is_trashed = 1").Scan(&stats.TotalTrashBytes)
	_ = s.db.QueryRowContext(ctx, "SELECT COUNT(1) FROM shares WHERE is_active = 1").Scan(&stats.ActiveShares)
	_ = s.db.QueryRowContext(ctx, `
		SELECT COALESCE(SUM((cnt - 1) * sz), 0)
		FROM (
			SELECT COUNT(1) AS cnt, MAX(size_bytes) AS sz
			FROM nodes
			WHERE is_trashed = 0 AND type = 'FILE' AND size_bytes > 0 AND sha256 != ''
			GROUP BY user_id, sha256
			HAVING COUNT(1) > 1
		)
	`).Scan(&stats.DuplicateSavingsBytes)

	if backups, bErr := database.ListBackups(s.cfg.DataDir); bErr == nil {
		stats.Backups = backups
	} else {
		stats.Backups = []database.BackupInfo{}
	}

	// Zero-Peek Privacy Shield: Admin dashboard never exposes other users' private filenames.
	stats.RecentFiles = []RecentSystemFile{}

	return stats, nil
}

func (s *Service) ListUsers(ctx context.Context) ([]UserSummary, error) {
	return s.listUsers(ctx, "")
}

func (s *Service) listUsers(ctx context.Context, userID string) ([]UserSummary, error) {
	query := `
		SELECT u.id, u.username, u.email, u.display_name, u.role, u.quota_bytes, u.used_bytes, u.is_active, u.totp_enabled, u.locked_until, u.created_at, u.updated_at,
		       (SELECT COUNT(1) FROM nodes n WHERE n.user_id = u.id AND n.type = 'FILE' AND n.is_trashed = 0) AS file_count,
		       (SELECT COUNT(1) FROM nodes n WHERE n.user_id = u.id AND n.type = 'FOLDER' AND n.is_trashed = 0) AS folder_count,
		       (SELECT COUNT(1) FROM shares sh WHERE sh.creator_id = u.id AND sh.is_active = 1) AS share_count
		FROM users u`
	var args []any
	if userID != "" {
		query += " WHERE u.id = ?"
		args = append(args, userID)
	}
	rows, err := s.db.QueryContext(ctx, query+" ORDER BY u.created_at ASC", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	now := time.Now().UTC()
	out := make([]UserSummary, 0)
	for rows.Next() {
		var item UserSummary
		var activeInt, totpInt int
		var lockedUntil sql.NullString
		if err := rows.Scan(
			&item.ID, &item.Username, &item.Email, &item.DisplayName,
			&item.Role, &item.QuotaBytes, &item.UsedBytes, &activeInt, &totpInt, &lockedUntil,
			&item.CreatedAt, &item.UpdatedAt,
			&item.FileCount, &item.FolderCount, &item.ShareCount,
		); err != nil {
			return nil, err
		}
		item.IsActive = activeInt == 1
		item.TOTPEnabled = totpInt == 1
		if lockedUntil.Valid && lockedUntil.String != "" {
			if t, tErr := time.Parse(time.RFC3339, lockedUntil.String); tErr == nil && t.After(now) {
				item.IsLocked = true
			}
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Service) CreateUser(ctx context.Context, in CreateUserInput) (*UserSummary, error) {
	username := strings.TrimSpace(in.Username)
	email := strings.ToLower(strings.TrimSpace(in.Email))
	displayName := strings.TrimSpace(in.DisplayName)
	role := strings.ToUpper(strings.TrimSpace(in.Role))
	if role == "" {
		role = "USER"
	}

	if !usernameRegex.MatchString(username) {
		return nil, errors.New("username harus 3-40 karakter (huruf, angka, titik, garis bawah, atau strip)")
	}
	if !strings.Contains(email, "@") || len(email) > 120 {
		return nil, errors.New("alamat email tidak valid")
	}
	if displayName == "" {
		displayName = username
	}
	if role != "ADMIN" && role != "USER" {
		return nil, errors.New("role harus ADMIN atau USER")
	}

	quota := s.cfg.DefaultUserQuotaBytes
	if in.QuotaBytes != nil {
		if *in.QuotaBytes < 0 {
			return nil, errors.New("kuota tidak boleh bernilai negatif")
		}
		quota = *in.QuotaBytes
	}

	pwdHash, err := auth.HashPassword(ctx, in.Password)
	if err != nil {
		return nil, err
	}

	var dup int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(1) FROM users WHERE username = ? OR email = ?", username, email).Scan(&dup); err != nil {
		return nil, err
	}
	if dup > 0 {
		return nil, ErrDuplicateUser
	}

	userID := id.NewUUID()
	if err := storage.EnsureUserDirs(s.cfg.DataDir, userID); err != nil {
		return nil, err
	}

	now := time.Now().UTC().Format(time.RFC3339)
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO users (id, username, email, display_name, password_hash, role, quota_bytes, used_bytes, is_active, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, 0, 1, ?, ?)
	`, userID, username, email, displayName, pwdHash, role, quota, now, now)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return nil, ErrDuplicateUser
		}
		return nil, err
	}

	return &UserSummary{
		User: auth.User{
			ID:          userID,
			Username:    username,
			Email:       email,
			DisplayName: displayName,
			Role:        role,
			QuotaBytes:  quota,
			UsedBytes:   0,
			IsActive:    true,
			CreatedAt:   now,
			UpdatedAt:   now,
		},
	}, nil
}

func (s *Service) UpdateUser(ctx context.Context, actorAdminID, targetUserID string, in UpdateUserInput) (*UserSummary, error) {
	var passwordHash *string
	if in.Password != nil && strings.TrimSpace(*in.Password) != "" {
		hash, err := auth.HashPassword(ctx, *in.Password)
		if err != nil {
			return nil, err
		}
		passwordHash = &hash
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var curr UserSummary
	var activeInt int
	err = tx.QueryRowContext(ctx, `
		SELECT id, username, email, display_name, role, quota_bytes, used_bytes, is_active, created_at, updated_at
		FROM users WHERE id = ?
	`, targetUserID).Scan(
		&curr.ID, &curr.Username, &curr.Email, &curr.DisplayName,
		&curr.Role, &curr.QuotaBytes, &curr.UsedBytes, &activeInt,
		&curr.CreatedAt, &curr.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}
	curr.IsActive = activeInt == 1

	newEmail := curr.Email
	if in.Email != nil {
		e := strings.ToLower(strings.TrimSpace(*in.Email))
		if !strings.Contains(e, "@") || len(e) > 120 {
			return nil, errors.New("alamat email tidak valid")
		}
		newEmail = e
	}

	newDisplayName := curr.DisplayName
	if in.DisplayName != nil && strings.TrimSpace(*in.DisplayName) != "" {
		newDisplayName = strings.TrimSpace(*in.DisplayName)
	}

	newRole := curr.Role
	if in.Role != nil {
		r := strings.ToUpper(strings.TrimSpace(*in.Role))
		if r != "ADMIN" && r != "USER" {
			return nil, errors.New("role harus ADMIN atau USER")
		}
		newRole = r
	}

	newQuota := curr.QuotaBytes
	if in.QuotaBytes != nil {
		if *in.QuotaBytes < 0 {
			return nil, errors.New("kuota tidak boleh bernilai negatif")
		}
		newQuota = *in.QuotaBytes
	}

	newActive := curr.IsActive
	if in.IsActive != nil {
		newActive = *in.IsActive
	}

	if actorAdminID == targetUserID && (!newActive || newRole != "ADMIN") {
		return nil, ErrCannotSelfHarm
	}

	if curr.Role == "ADMIN" && (!newActive || newRole != "ADMIN") {
		var otherAdmins int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(1) FROM users WHERE role = 'ADMIN' AND is_active = 1 AND id != ?", targetUserID).Scan(&otherAdmins); err != nil {
			return nil, err
		}
		if otherAdmins == 0 {
			return nil, ErrLastAdmin
		}
	}

	now := time.Now().UTC().Format(time.RFC3339)
	newActiveInt := 0
	if newActive {
		newActiveInt = 1
	}

	_, err = tx.ExecContext(ctx, `
		UPDATE users
		SET email = ?, display_name = ?, role = ?, quota_bytes = ?, is_active = ?, updated_at = ?,
		    password_hash = COALESCE(?, password_hash)
		WHERE id = ?
	`, newEmail, newDisplayName, newRole, newQuota, newActiveInt, now, passwordHash, targetUserID)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return nil, ErrDuplicateUser
		}
		return nil, err
	}

	if !newActive || passwordHash != nil || (curr.Role == "ADMIN" && newRole == "USER") {
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ?", targetUserID); err != nil {
			return nil, err
		}
	}
	if in.UnlockAccount {
		if _, err := tx.ExecContext(ctx, "UPDATE users SET failed_login_attempts = 0, locked_until = NULL, updated_at = ? WHERE id = ?", now, targetUserID); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	users, err := s.listUsers(ctx, targetUserID)
	if err != nil {
		return nil, err
	}
	if len(users) > 0 {
		return &users[0], nil
	}
	return nil, ErrUserNotFound
}

func (s *Service) DeleteUser(ctx context.Context, actorAdminID, targetUserID string) error {
	if actorAdminID == targetUserID {
		return ErrCannotSelfHarm
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var role string
	err = tx.QueryRowContext(ctx, "SELECT role FROM users WHERE id = ?", targetUserID).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrUserNotFound
	}
	if err != nil {
		return err
	}

	if role == "ADMIN" {
		var otherAdmins int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(1) FROM users WHERE role = 'ADMIN' AND is_active = 1 AND id != ?", targetUserID).Scan(&otherAdmins); err != nil {
			return err
		}
		if otherAdmins == 0 {
			return ErrLastAdmin
		}
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO pending_account_cleanup (user_id, kind, entry_id)
		SELECT ?1, 'user', ?1
		UNION ALL SELECT ?1, 'thumb', id FROM nodes WHERE user_id=?1 AND type='FILE'
		UNION ALL SELECT ?1, 'upload', id FROM upload_sessions WHERE user_id=?1
	`, targetUserID); err != nil {
		return fmt.Errorf("queue account cleanup: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM users WHERE id = ?", targetUserID); err != nil {
		return fmt.Errorf("delete user row: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return err
	}

	if err := s.cleanupPendingAccounts(ctx, targetUserID); err != nil {
		log.Printf("[ACCOUNT-GC] %v", err)
	}
	return nil
}

// RetryAccountCleanup removes data left after account deletion, including after a restart.
func (s *Service) RetryAccountCleanup(ctx context.Context) error {
	return s.cleanupPendingAccounts(ctx, "")
}

func (s *Service) cleanupPendingAccounts(ctx context.Context, userID string) error {
	var after int64
	var cleanupErr error
	for {
		rows, err := s.db.QueryContext(ctx, `SELECT seq, kind, entry_id FROM pending_account_cleanup
			WHERE seq > ? AND (? = '' OR user_id = ?) ORDER BY seq LIMIT 256`, after, userID, userID)
		if err != nil {
			return errors.Join(cleanupErr, err)
		}
		type entry struct {
			seq      int64
			kind, id string
		}
		var pending []entry
		for rows.Next() {
			var item entry
			if err := rows.Scan(&item.seq, &item.kind, &item.id); err != nil {
				rows.Close()
				return errors.Join(cleanupErr, err)
			}
			pending = append(pending, item)
		}
		err = rows.Err()
		rows.Close()
		if err != nil || len(pending) == 0 {
			return errors.Join(cleanupErr, err)
		}
		for _, item := range pending {
			if err := ctx.Err(); err != nil {
				return errors.Join(cleanupErr, err)
			}
			err := s.removeAccountEntry(ctx, item.kind, item.id)
			if err == nil {
				_, err = s.db.ExecContext(ctx, "DELETE FROM pending_account_cleanup WHERE seq=?", item.seq)
			}
			if err != nil && cleanupErr == nil {
				cleanupErr = fmt.Errorf("cleanup account data (%s %s): %w", item.kind, item.id, err)
			}
			after = item.seq
		}
	}
}

func (s *Service) removeAccountEntry(ctx context.Context, kind, entryID string) error {
	if !filepath.IsLocal(entryID) || entryID == "." || strings.ContainsAny(entryID, "/\\") {
		return storage.ErrPathTraversal
	}
	if kind == "upload" {
		if err := database.RemoveUploadStaging(ctx, s.db, s.cfg.UploadsDir(), entryID); err != nil {
			return err
		}
		return storage.SyncDirectory(s.cfg.UploadsDir())
	}
	root, err := os.OpenRoot(s.cfg.DataDir)
	if err != nil {
		return err
	}
	defer root.Close()
	switch kind {
	case "user":
		if err := root.RemoveAll(filepath.Join("users", entryID)); err != nil {
			return err
		}
		return storage.SyncDirectory(s.cfg.UsersDir())
	case "thumb":
		if err := errors.Join(root.RemoveAll(filepath.Join("thumbs", entryID)), root.RemoveAll(filepath.Join("thumbs", entryID+".jpg"))); err != nil {
			return err
		}
		return storage.SyncDirectory(s.cfg.ThumbsDir())
	default:
		return errors.New("unknown account cleanup entry")
	}
}

func (s *Service) Optimize(ctx context.Context) (map[string]any, error) {
	result, err := database.OptimizeAndReconcile(ctx, s.db, s.cfg.UploadsDir())
	if err != nil {
		return nil, err
	}
	return result, s.RetryAccountCleanup(ctx)
}

func (s *Service) CreateBackup(ctx context.Context) (*database.BackupInfo, error) {
	return database.CreateOnlineBackup(ctx, s.db, s.cfg.DataDir, 7)
}

type FamilyInviteRecord struct {
	ID         string `json:"id"`
	Code       string `json:"code"`
	QuotaBytes int64  `json:"quotaBytes"`
	MaxUses    int    `json:"maxUses"`
	UsedCount  int    `json:"usedCount"`
	ExpiresAt  string `json:"expiresAt"`
	IsExpired  bool   `json:"isExpired"`
	IsActive   bool   `json:"isActive"`
	Note       string `json:"note"`
	CreatedAt  string `json:"createdAt"`
}

type CreateInviteInput struct {
	QuotaBytes    int64  `json:"quotaBytes"`
	MaxUses       int    `json:"maxUses"`
	ExpiresInDays int    `json:"expiresInDays"`
	Note          string `json:"note"`
}

type UpdateInviteInput struct {
	QuotaBytes *int64  `json:"quotaBytes"`
	MaxUses    *int    `json:"maxUses"`
	ExpiresAt  *string `json:"expiresAt"`
	Note       *string `json:"note"`
	IsActive   *bool   `json:"isActive"`
}

type InviteRedemption struct {
	UserID        string `json:"userId"`
	Username      string `json:"username"`
	DisplayName   string `json:"displayName"`
	RegisteredAt  string `json:"registeredAt"`
	AccountExists bool   `json:"accountExists"`
}

func scanInvite(row interface{ Scan(...any) error }) (FamilyInviteRecord, error) {
	var invite FamilyInviteRecord
	err := row.Scan(&invite.ID, &invite.Code, &invite.QuotaBytes, &invite.MaxUses,
		&invite.UsedCount, &invite.ExpiresAt, &invite.IsActive, &invite.Note, &invite.CreatedAt)
	if err == nil {
		exp, parseErr := time.Parse(time.RFC3339, invite.ExpiresAt)
		invite.IsExpired = parseErr != nil || !exp.After(time.Now()) || invite.UsedCount >= invite.MaxUses
	}
	return invite, err
}

func (s *Service) ListInvites(ctx context.Context) ([]FamilyInviteRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, code, quota_bytes, max_uses, used_count, expires_at, is_active, note, created_at
		FROM family_invites
		ORDER BY created_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]FamilyInviteRecord, 0)
	for rows.Next() {
		invite, err := scanInvite(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, invite)
	}
	return out, rows.Err()
}

func (s *Service) CreateInvite(ctx context.Context, adminID string, in CreateInviteInput) (*FamilyInviteRecord, error) {
	if in.QuotaBytes < 0 {
		return nil, errors.New("kuota tidak boleh negatif")
	}
	maxUses := in.MaxUses
	if maxUses <= 0 {
		maxUses = 1
	}
	days := in.ExpiresInDays
	if days <= 0 {
		days = 7
	}
	code, err := generateInviteCode()
	if err != nil {
		return nil, err
	}
	inviteID := id.NewUUID()
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)
	expStr := now.Add(time.Duration(days) * 24 * time.Hour).Format(time.RFC3339)
	note := strings.TrimSpace(in.Note)

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO family_invites (id, code, creator_id, quota_bytes, max_uses, used_count, expires_at, is_active, note, created_at)
		VALUES (?, ?, ?, ?, ?, 0, ?, 1, ?, ?)
	`, inviteID, code, adminID, in.QuotaBytes, maxUses, expStr, note, nowStr)
	if err != nil {
		return nil, err
	}

	return &FamilyInviteRecord{
		ID:         inviteID,
		Code:       code,
		QuotaBytes: in.QuotaBytes,
		MaxUses:    maxUses,
		UsedCount:  0,
		ExpiresAt:  expStr,
		IsExpired:  false,
		IsActive:   true,
		Note:       note,
		CreatedAt:  nowStr,
	}, nil
}

func (s *Service) UpdateInvite(ctx context.Context, inviteID string, in UpdateInviteInput) (*FamilyInviteRecord, error) {
	if in.QuotaBytes != nil && *in.QuotaBytes < 0 {
		return nil, fmt.Errorf("%w: kuota tidak boleh negatif", ErrInviteSettings)
	}
	if in.MaxUses != nil && *in.MaxUses < 1 {
		return nil, fmt.Errorf("%w: batas pemakaian minimal satu akun", ErrInviteSettings)
	}
	var expiresAt *string
	if in.ExpiresAt != nil {
		exp, err := time.Parse(time.RFC3339, *in.ExpiresAt)
		if err != nil {
			return nil, fmt.Errorf("%w: waktu kedaluwarsa tidak valid", ErrInviteSettings)
		}
		value := exp.UTC().Format(time.RFC3339)
		expiresAt = &value
	}
	var note *string
	if in.Note != nil {
		value := strings.TrimSpace(*in.Note)
		note = &value
	}
	invite, err := scanInvite(s.db.QueryRowContext(ctx, `
		UPDATE family_invites SET quota_bytes = COALESCE(?, quota_bytes),
		    max_uses = COALESCE(?, max_uses), expires_at = COALESCE(?, expires_at),
		    is_active = COALESCE(?, is_active), note = COALESCE(?, note)
		WHERE id = ? AND (COALESCE(?, max_uses) >= used_count)
		RETURNING id, code, quota_bytes, max_uses, used_count, expires_at, is_active, note, created_at
	`, in.QuotaBytes, in.MaxUses, expiresAt, in.IsActive, note, inviteID, in.MaxUses))
	if errors.Is(err, sql.ErrNoRows) {
		var exists bool
		if lookupErr := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM family_invites WHERE id = ?)", inviteID).Scan(&exists); lookupErr != nil {
			return nil, lookupErr
		}
		if exists {
			return nil, ErrInviteUsesLow
		}
		return nil, ErrInviteNotFound
	}
	if err != nil {
		return nil, err
	}
	return &invite, nil
}

func (s *Service) ListInviteRedemptions(ctx context.Context, inviteID string) ([]InviteRedemption, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT r.user_id, COALESCE(u.username, r.username), COALESCE(u.display_name, ''),
		       r.registered_at, u.id IS NOT NULL
		FROM family_invite_redemptions r
		LEFT JOIN users u ON u.id = r.user_id
		WHERE r.invite_id = ?
		ORDER BY r.registered_at DESC, r.user_id
	`, inviteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]InviteRedemption, 0)
	for rows.Next() {
		var r InviteRedemption
		if err := rows.Scan(&r.UserID, &r.Username, &r.DisplayName, &r.RegisteredAt, &r.AccountExists); err != nil {
			return nil, err
		}
		result = append(result, r)
	}
	return result, rows.Err()
}

func (s *Service) DeleteInvite(ctx context.Context, inviteID string) (bool, error) {
	res, err := s.db.ExecContext(ctx, "DELETE FROM family_invites WHERE id = ?", inviteID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func generateInviteCode() (string, error) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	var sb strings.Builder
	sb.WriteString("FAM-")
	for i := 0; i < 8; i++ {
		if i == 4 {
			sb.WriteByte('-')
		}
		sb.WriteByte(alphabet[int(raw[i])%len(alphabet)])
	}
	return sb.String(), nil
}
