package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"math"
	"regexp"
	"strings"
	"time"

	"dikaricloud/backend/internal/config"
	"dikaricloud/backend/internal/pkg/id"
	"dikaricloud/backend/internal/storage"
)

var (
	ErrInvalidCredentials = errors.New("username/email atau password salah")
	ErrUserDisabled       = errors.New("akun pengguna dinonaktifkan oleh administrator")
	ErrSessionExpired     = errors.New("sesi tidak valid atau telah berakhir")
	ErrAccountLocked      = errors.New("akun dikunci sementara karena terlalu banyak percobaan login gagal. Coba lagi nanti atau hubungi Admin")
	ErrTOTPRequired       = errors.New("kode autentikasi 2 langkah (2FA) diperlukan")
	ErrInvalidTOTP        = errors.New("kode 2FA atau kode pemulihan tidak valid")
	ErrTOTPAlreadyEnabled = errors.New("2FA sudah aktif untuk akun ini")
	ErrInviteInvalid      = errors.New("kode undangan tidak valid, sudah kedaluwarsa, atau kuota undangan sudah habis")
	ErrDuplicateUser      = errors.New("username atau email sudah terdaftar")

	inviteUsernameRegex = regexp.MustCompile(`^[a-zA-Z0-9._-]{3,40}$`)
)

type StoragePoolInfo struct {
	DiskTotalBytes       uint64 `json:"diskTotalBytes"`
	DiskFreeBytes        uint64 `json:"diskFreeBytes"`
	UserUsedBytes        int64  `json:"userUsedBytes"`
	OtherMembersBytes    int64  `json:"otherMembersBytes"`
	TotalFamilyUsedBytes int64  `json:"totalFamilyUsedBytes"`
	UserQuotaCapBytes    int64  `json:"userQuotaCapBytes"`
	EffectiveLimitBytes  int64  `json:"effectiveLimitBytes"`
	EffectiveFreeBytes   int64  `json:"effectiveFreeBytes"`
}

type accountLockError struct {
	until time.Time
}

func (e *accountLockError) Error() string { return ErrAccountLocked.Error() }
func (e *accountLockError) Unwrap() error { return ErrAccountLocked }

type InvitePublicInfo struct {
	Code       string `json:"code"`
	Note       string `json:"note"`
	QuotaBytes int64  `json:"quotaBytes"`
	ExpiresAt  string `json:"expiresAt"`
}

type RegisterInviteInput struct {
	InviteCode  string `json:"inviteCode"`
	Username    string `json:"username"`
	Email       string `json:"email"`
	DisplayName string `json:"displayName"`
	Password    string `json:"password"`
}

const (
	maxFailedAttempts = 5
	lockoutDuration   = 15 * time.Minute
)

type User struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	Email       string `json:"email"`
	DisplayName string `json:"displayName"`
	Role        string `json:"role"`
	QuotaBytes  int64  `json:"quotaBytes"`
	UsedBytes   int64  `json:"usedBytes"`
	IsActive    bool   `json:"isActive"`
	TOTPEnabled bool   `json:"totpEnabled"`
	CreatedAt   string `json:"createdAt"`
	UpdatedAt   string `json:"updatedAt"`
}

type SessionInfo struct {
	ID        string `json:"id"`
	IPAddress string `json:"ipAddress"`
	UserAgent string `json:"userAgent"`
	ExpiresAt string `json:"expiresAt"`
	CreatedAt string `json:"createdAt"`
	IsCurrent bool   `json:"isCurrent"`
}

type Service struct {
	db  *sql.DB
	cfg *config.Config
}

func NewService(db *sql.DB, cfg *config.Config) *Service {
	return &Service{db: db, cfg: cfg}
}

func (s *Service) BootstrapInitialAdmin(ctx context.Context) error {
	var count int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(1) FROM users WHERE role = 'ADMIN'").Scan(&count); err != nil {
		return fmt.Errorf("count admin users: %w", err)
	}
	if count > 0 {
		return nil
	}

	username := strings.TrimSpace(s.cfg.InitialAdminUser)
	if username == "" {
		username = "admin"
	}
	email := strings.TrimSpace(s.cfg.InitialAdminEmail)
	if email == "" {
		email = "admin@dikaricloud.local"
	}
	rawPwd := strings.TrimSpace(s.cfg.InitialAdminPassword)
	generated := false
	if rawPwd == "" {
		tok, err := id.NewToken(15)
		if err != nil {
			return err
		}
		rawPwd = tok
		generated = true
	}

	pwdHash, err := HashPassword(rawPwd)
	if err != nil {
		return fmt.Errorf("hash initial admin password: %w", err)
	}

	adminID := id.NewUUID()
	if err := storage.EnsureUserDirs(s.cfg.DataDir, adminID); err != nil {
		return err
	}

	now := time.Now().UTC().Format(time.RFC3339)
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO users (id, username, email, display_name, password_hash, role, quota_bytes, used_bytes, is_active, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, 'ADMIN', 0, 0, 1, ?, ?)
	`, adminID, username, email, "Administrator", pwdHash, now, now)
	if err != nil {
		return fmt.Errorf("insert initial admin: %w", err)
	}

	if generated {
		log.Printf("[BOOTSTRAP] Initial Admin created -> username=%q email=%q password=%q (harus segera diganti setelah login!)", username, email, rawPwd)
	} else {
		log.Printf("[BOOTSTRAP] Initial Admin created -> username=%q email=%q", username, email)
	}
	return nil
}

func (s *Service) Login(ctx context.Context, identifier, password, totpCode, ip, userAgent string) (*User, string, time.Time, error) {
	ident := strings.TrimSpace(identifier)
	if ident == "" || password == "" {
		return nil, "", time.Time{}, ErrInvalidCredentials
	}

	var u User
	var pwdHash string
	var isActiveInt, totpEnabledInt int
	var totpSecret, lockedUntil sql.NullString
	var recoveryHashes string

	err := s.db.QueryRowContext(ctx, `
		SELECT id, username, email, display_name, password_hash, role, quota_bytes, used_bytes,
		       is_active, totp_enabled, totp_secret, totp_recovery_hashes, locked_until,
		       created_at, updated_at
		FROM users
		WHERE username = ? OR email = ?
		LIMIT 1
	`, ident, ident).Scan(
		&u.ID, &u.Username, &u.Email, &u.DisplayName, &pwdHash,
		&u.Role, &u.QuotaBytes, &u.UsedBytes,
		&isActiveInt, &totpEnabledInt, &totpSecret, &recoveryHashes, &lockedUntil,
		&u.CreatedAt, &u.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		if dummyHash != "" {
			_, _ = VerifyPassword(password, dummyHash)
		}
		return nil, "", time.Time{}, ErrInvalidCredentials
	}
	if err != nil {
		return nil, "", time.Time{}, err
	}

	now := time.Now().UTC()
	if lockedUntil.Valid && lockedUntil.String != "" {
		if lockTime, tErr := time.Parse(time.RFC3339, lockedUntil.String); tErr == nil && lockTime.After(now) {
			return nil, "", time.Time{}, &accountLockError{until: lockTime}
		}
	}

	ok, err := VerifyPassword(password, pwdHash)
	if err != nil || !ok {
		s.recordFailedAttempt(ctx, u.ID, now)
		return nil, "", time.Time{}, ErrInvalidCredentials
	}

	u.IsActive = isActiveInt == 1
	if !u.IsActive {
		return nil, "", time.Time{}, ErrUserDisabled
	}

	u.TOTPEnabled = totpEnabledInt == 1
	var updatedCodes string
	if u.TOTPEnabled {
		cleanCode := strings.TrimSpace(totpCode)
		if cleanCode == "" {
			return nil, "", time.Time{}, ErrTOTPRequired
		}
		totpOK := totpSecret.Valid && VerifyTOTP(totpSecret.String, cleanCode, now)
		if !totpOK {
			totpOK, updatedCodes = ConsumeRecoveryCode(recoveryHashes, cleanCode)
		}
		if !totpOK {
			s.recordFailedAttempt(ctx, u.ID, now)
			return nil, "", time.Time{}, ErrInvalidTOTP
		}
	}

	rawToken, err := id.NewToken(32)
	if err != nil {
		return nil, "", time.Time{}, err
	}
	tokenHash := id.SHA256Hex(rawToken)
	expiresAt := now.Add(s.cfg.SessionTTL)
	if len(userAgent) > 512 {
		userAgent = userAgent[:512]
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, "", time.Time{}, err
	}
	defer tx.Rollback()
	// A credential reset, account lock, or 2FA change can race password verification.
	res, err := tx.ExecContext(ctx, `
		UPDATE users SET failed_login_attempts = 0, locked_until = NULL
		WHERE id = ? AND is_active = 1 AND password_hash = ? AND totp_enabled = ? AND totp_secret IS ?
		AND (locked_until IS NULL OR locked_until <= ?)
	`, u.ID, pwdHash, totpEnabledInt, totpSecret, now.Format(time.RFC3339))
	if err != nil {
		return nil, "", time.Time{}, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return nil, "", time.Time{}, ErrInvalidCredentials
	}
	if updatedCodes != "" {
		res, err := tx.ExecContext(ctx, "UPDATE users SET totp_recovery_hashes = ? WHERE id = ? AND totp_recovery_hashes = ?", updatedCodes, u.ID, recoveryHashes)
		if err != nil {
			return nil, "", time.Time{}, err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return nil, "", time.Time{}, ErrInvalidTOTP
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at <= ?", now.Format(time.RFC3339)); err != nil {
		return nil, "", time.Time{}, err
	}

	sessID := id.NewUUID()
	_, err = tx.ExecContext(ctx, `
		INSERT INTO sessions (id, user_id, token_hash, ip_address, user_agent, expires_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, sessID, u.ID, tokenHash, ip, userAgent, expiresAt.Format(time.RFC3339), now.Format(time.RFC3339))
	if err != nil {
		return nil, "", time.Time{}, err
	}

	if err := tx.Commit(); err != nil {
		return nil, "", time.Time{}, err
	}
	return &u, rawToken, expiresAt, nil
}

func (s *Service) recordFailedAttempt(ctx context.Context, userID string, now time.Time) {
	_, _ = s.db.ExecContext(ctx, `
		UPDATE users SET
			locked_until = CASE WHEN failed_login_attempts + 1 >= ? THEN ? ELSE NULL END,
			failed_login_attempts = CASE WHEN failed_login_attempts + 1 >= ? THEN 0 ELSE failed_login_attempts + 1 END,
			updated_at = ?
		WHERE id = ? AND (locked_until IS NULL OR locked_until <= ?)
	`, maxFailedAttempts, now.Add(lockoutDuration).Format(time.RFC3339), maxFailedAttempts, now.Format(time.RFC3339), userID, now.Format(time.RFC3339))
}

func (s *Service) AuthenticateToken(ctx context.Context, rawToken string) (*User, string, error) {
	if strings.TrimSpace(rawToken) == "" {
		return nil, "", ErrSessionExpired
	}
	tokenHash := id.SHA256Hex(rawToken)
	nowStr := time.Now().UTC().Format(time.RFC3339)

	var u User
	var sessID string
	var isActiveInt, totpEnabledInt int
	err := s.db.QueryRowContext(ctx, `
		SELECT s.id, u.id, u.username, u.email, u.display_name, u.role, u.quota_bytes, u.used_bytes, u.is_active, u.totp_enabled, u.created_at, u.updated_at
		FROM sessions s
		INNER JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ? AND s.expires_at > ?
		LIMIT 1
	`, tokenHash, nowStr).Scan(
		&sessID, &u.ID, &u.Username, &u.Email, &u.DisplayName,
		&u.Role, &u.QuotaBytes, &u.UsedBytes, &isActiveInt, &totpEnabledInt, &u.CreatedAt, &u.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrSessionExpired
	}
	if err != nil {
		return nil, "", err
	}
	u.IsActive = isActiveInt == 1
	u.TOTPEnabled = totpEnabledInt == 1
	if !u.IsActive {
		return nil, "", ErrUserDisabled
	}
	return &u, sessID, nil
}

func (s *Service) GetUserByID(ctx context.Context, userID string) (*User, error) {
	var u User
	var isActiveInt, totpEnabledInt int
	err := s.db.QueryRowContext(ctx, `
		SELECT id, username, email, display_name, role, quota_bytes, used_bytes, is_active, totp_enabled, created_at, updated_at
		FROM users WHERE id = ?
	`, userID).Scan(
		&u.ID, &u.Username, &u.Email, &u.DisplayName,
		&u.Role, &u.QuotaBytes, &u.UsedBytes, &isActiveInt, &totpEnabledInt, &u.CreatedAt, &u.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	u.IsActive = isActiveInt == 1
	u.TOTPEnabled = totpEnabledInt == 1
	return &u, nil
}

func (s *Service) SetupTOTP(ctx context.Context, userID, username string) (string, string, error) {
	secret, err := GenerateTOTPSecret()
	if err != nil {
		return "", "", err
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.ExecContext(ctx, `
		UPDATE users SET totp_secret = ?, updated_at = ? WHERE id = ? AND totp_enabled = 0
	`, secret, nowStr, userID)
	if err != nil {
		return "", "", err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return "", "", ErrTOTPAlreadyEnabled
	}
	return secret, BuildOTPAuthURL(username, secret), nil
}

func (s *Service) EnableTOTP(ctx context.Context, userID, code string) ([]string, error) {
	var secret sql.NullString
	if err := s.db.QueryRowContext(ctx, "SELECT totp_secret FROM users WHERE id = ?", userID).Scan(&secret); err != nil {
		return nil, err
	}
	if !secret.Valid || secret.String == "" {
		return nil, errors.New("inisiasi 2FA belum dijalankan")
	}
	if !VerifyTOTP(secret.String, code, time.Now().UTC()) {
		return nil, ErrInvalidTOTP
	}
	plainCodes, hashesJSON, err := GenerateRecoveryCodes(8)
	if err != nil {
		return nil, err
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.ExecContext(ctx, `
		UPDATE users SET totp_enabled = 1, totp_recovery_hashes = ?, updated_at = ?
		WHERE id = ? AND totp_enabled = 0 AND totp_secret = ?
	`, hashesJSON, nowStr, userID, secret.String)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return nil, errors.New("konfigurasi 2FA telah berubah, muat ulang pengaturan akun")
	}
	return plainCodes, nil
}

func (s *Service) DisableTOTP(ctx context.Context, userID, password string) error {
	var pwdHash string
	if err := s.db.QueryRowContext(ctx, "SELECT password_hash FROM users WHERE id = ?", userID).Scan(&pwdHash); err != nil {
		return err
	}
	ok, err := VerifyPassword(password, pwdHash)
	if err != nil || !ok {
		return ErrInvalidCredentials
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.ExecContext(ctx, `
		UPDATE users SET totp_enabled = 0, totp_secret = NULL, totp_recovery_hashes = '[]', updated_at = ?
		WHERE id = ? AND password_hash = ?
	`, nowStr, userID, pwdHash)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrInvalidCredentials
	}
	return nil
}

func (s *Service) Logout(ctx context.Context, sessionID string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE id = ?", sessionID)
	return err
}

func (s *Service) ChangePassword(ctx context.Context, userID, currentSessionID, currentPassword, newPassword string, revokeOtherSessions bool) error {
	var pwdHash string
	if err := s.db.QueryRowContext(ctx, "SELECT password_hash FROM users WHERE id = ?", userID).Scan(&pwdHash); err != nil {
		return err
	}
	ok, err := VerifyPassword(currentPassword, pwdHash)
	if err != nil || !ok {
		return ErrInvalidCredentials
	}
	newHash, err := HashPassword(newPassword)
	if err != nil {
		return err
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ? AND password_hash = ?", newHash, nowStr, userID, pwdHash)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrInvalidCredentials
	}
	if revokeOtherSessions {
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ? AND id != ?", userID, currentSessionID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Service) ListSessions(ctx context.Context, userID, currentSessionID string) ([]SessionInfo, error) {
	nowStr := time.Now().UTC().Format(time.RFC3339)
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, ip_address, user_agent, expires_at, created_at
		FROM sessions
		WHERE user_id = ? AND expires_at > ?
		ORDER BY created_at DESC
	`, userID, nowStr)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]SessionInfo, 0)
	for rows.Next() {
		var item SessionInfo
		if err := rows.Scan(&item.ID, &item.IPAddress, &item.UserAgent, &item.ExpiresAt, &item.CreatedAt); err != nil {
			return nil, err
		}
		item.IsCurrent = item.ID == currentSessionID
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Service) RevokeSession(ctx context.Context, userID, targetSessionID string) (bool, error) {
	res, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE id = ? AND user_id = ?", targetSessionID, userID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Service) GetStoragePoolInfo(ctx context.Context, user *User) StoragePoolInfo {
	disk, err := storage.GetDiskUsage(s.cfg.DataDir)
	if err != nil {
		disk = storage.DiskUsage{}
	}
	var otherUsed int64
	_ = s.db.QueryRowContext(ctx, "SELECT COALESCE(SUM(used_bytes), 0) FROM users WHERE id != ?", user.ID).Scan(&otherUsed)

	var freeInt64 int64
	if disk.FreeBytes > uint64(math.MaxInt64) {
		freeInt64 = math.MaxInt64
	} else {
		freeInt64 = int64(disk.FreeBytes)
	}

	totalFamily := user.UsedBytes + otherUsed
	if totalFamily < 0 {
		totalFamily = 0
	}
	var physicalCeiling int64
	if freeInt64 > math.MaxInt64-totalFamily {
		physicalCeiling = math.MaxInt64
	} else {
		physicalCeiling = totalFamily + freeInt64
	}

	effectiveLimit := physicalCeiling
	effectiveFree := freeInt64
	if user.QuotaBytes > 0 && user.QuotaBytes < physicalCeiling {
		effectiveLimit = user.QuotaBytes
		rem := user.QuotaBytes - user.UsedBytes
		if rem < 0 {
			rem = 0
		}
		if rem < effectiveFree {
			effectiveFree = rem
		}
	}

	return StoragePoolInfo{
		DiskTotalBytes:       disk.TotalBytes,
		DiskFreeBytes:        disk.FreeBytes,
		UserUsedBytes:        user.UsedBytes,
		OtherMembersBytes:    otherUsed,
		TotalFamilyUsedBytes: totalFamily,
		UserQuotaCapBytes:    user.QuotaBytes,
		EffectiveLimitBytes:  effectiveLimit,
		EffectiveFreeBytes:   effectiveFree,
	}
}

func (s *Service) GetInviteByCode(ctx context.Context, code string) (*InvitePublicInfo, error) {
	cleanCode := strings.TrimSpace(code)
	if cleanCode == "" {
		return nil, ErrInviteInvalid
	}
	var info InvitePublicInfo
	var maxUses, usedCount, isActive int
	err := s.db.QueryRowContext(ctx, `
		SELECT code, note, quota_bytes, max_uses, used_count, expires_at, is_active
		FROM family_invites
		WHERE code = ?
		LIMIT 1
	`, cleanCode).Scan(&info.Code, &info.Note, &info.QuotaBytes, &maxUses, &usedCount, &info.ExpiresAt, &isActive)
	if err != nil {
		return nil, ErrInviteInvalid
	}
	if isActive != 1 || usedCount >= maxUses {
		return nil, ErrInviteInvalid
	}
	if exp, err := time.Parse(time.RFC3339, info.ExpiresAt); err != nil || !exp.After(time.Now().UTC()) {
		return nil, ErrInviteInvalid
	}
	return &info, nil
}

func (s *Service) RegisterWithInvite(ctx context.Context, in RegisterInviteInput, ip, userAgent string) (*User, string, time.Time, error) {
	cleanCode := strings.TrimSpace(in.InviteCode)
	username := strings.TrimSpace(in.Username)
	email := strings.ToLower(strings.TrimSpace(in.Email))
	displayName := strings.TrimSpace(in.DisplayName)

	if !inviteUsernameRegex.MatchString(username) {
		return nil, "", time.Time{}, errors.New("username harus 3-40 karakter (huruf, angka, titik, garis bawah, atau strip)")
	}
	if !strings.Contains(email, "@") || len(email) > 120 {
		return nil, "", time.Time{}, errors.New("alamat email tidak valid")
	}
	if displayName == "" {
		displayName = username
	}
	pwdHash, err := HashPassword(in.Password)
	if err != nil {
		return nil, "", time.Time{}, err
	}

	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, "", time.Time{}, err
	}
	defer tx.Rollback()

	var inviteID string
	var quotaBytes int64
	var maxUses, usedCount, isActive int
	var expiresAtStr string
	err = tx.QueryRowContext(ctx, `
		SELECT id, quota_bytes, max_uses, used_count, expires_at, is_active
		FROM family_invites WHERE code = ? LIMIT 1
	`, cleanCode).Scan(&inviteID, &quotaBytes, &maxUses, &usedCount, &expiresAtStr, &isActive)
	if err != nil || isActive != 1 || usedCount >= maxUses {
		return nil, "", time.Time{}, ErrInviteInvalid
	}
	if exp, err := time.Parse(time.RFC3339, expiresAtStr); err != nil || !exp.After(now) {
		return nil, "", time.Time{}, ErrInviteInvalid
	}

	var dup int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(1) FROM users WHERE username = ? OR email = ?", username, email).Scan(&dup); err != nil {
		return nil, "", time.Time{}, err
	}
	if dup > 0 {
		return nil, "", time.Time{}, ErrDuplicateUser
	}

	res, err := tx.ExecContext(ctx, `
		UPDATE family_invites SET used_count = used_count + 1
		WHERE id = ? AND is_active = 1 AND used_count < max_uses
	`, inviteID)
	if err != nil {
		return nil, "", time.Time{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, "", time.Time{}, ErrInviteInvalid
	}

	userID := id.NewUUID()
	if err := storage.EnsureUserDirs(s.cfg.DataDir, userID); err != nil {
		return nil, "", time.Time{}, err
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO users (id, username, email, display_name, password_hash, role, quota_bytes, used_bytes, is_active, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, 'USER', ?, 0, 1, ?, ?)
	`, userID, username, email, displayName, pwdHash, quotaBytes, nowStr, nowStr)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return nil, "", time.Time{}, ErrDuplicateUser
		}
		return nil, "", time.Time{}, err
	}

	rawToken, err := id.NewToken(32)
	if err != nil {
		return nil, "", time.Time{}, err
	}
	tokenHash := id.SHA256Hex(rawToken)
	sessExpires := now.Add(s.cfg.SessionTTL)
	if len(userAgent) > 512 {
		userAgent = userAgent[:512]
	}
	sessID := id.NewUUID()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO sessions (id, user_id, token_hash, ip_address, user_agent, expires_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, sessID, userID, tokenHash, ip, userAgent, sessExpires.Format(time.RFC3339), nowStr); err != nil {
		return nil, "", time.Time{}, err
	}

	if err := tx.Commit(); err != nil {
		return nil, "", time.Time{}, err
	}

	u := &User{
		ID:          userID,
		Username:    username,
		Email:       email,
		DisplayName: displayName,
		Role:        "USER",
		QuotaBytes:  quotaBytes,
		UsedBytes:   0,
		IsActive:    true,
		TOTPEnabled: false,
		CreatedAt:   nowStr,
		UpdatedAt:   nowStr,
	}
	return u, rawToken, sessExpires, nil
}
