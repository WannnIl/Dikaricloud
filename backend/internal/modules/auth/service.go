package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"math"
	"net/mail"
	"unicode/utf8"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
	"os"
	"path/filepath"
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
	ErrInvalidProfile     = errors.New("periksa nama pengguna, alamat email, dan nama tampilan")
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

	pwdHash, err := HashPassword(ctx, rawPwd)
	if err != nil {
		return fmt.Errorf("hash initial admin password: %w", err)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	adminID := id.NewUUID()
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := tx.ExecContext(ctx, `
		INSERT INTO users (id, username, email, display_name, password_hash, role, quota_bytes, used_bytes, is_active, created_at, updated_at)
		SELECT ?, ?, ?, ?, ?, 'ADMIN', 0, 0, 1, ?, ?
		WHERE NOT EXISTS (SELECT 1 FROM users WHERE role = 'ADMIN')
	`, adminID, username, email, "Administrator", pwdHash, now, now)
	if err != nil {
		return fmt.Errorf("insert initial admin: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	if err := storage.EnsureUserDirs(s.cfg.DataDir, adminID); err != nil {
		return err
	}
	passwordPath := filepath.Join(s.cfg.ConfigDir, "initial_admin_password.txt")
	if generated {
		// Publish a complete, owner-only file before committing the account.
		file, err := os.CreateTemp(s.cfg.ConfigDir, ".initial-admin-password-*")
		if err != nil {
			return err
		}
		defer os.Remove(file.Name())
		if _, err = file.WriteString(rawPwd + "\n"); err == nil {
			err = file.Sync()
		}
		closeErr := file.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		if err := os.Rename(file.Name(), passwordPath); err != nil {
			return fmt.Errorf("publish initial admin password: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if generated {
		log.Printf("[BOOTSTRAP] Initial admin password saved to %s", passwordPath)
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
	var totpLastStep int64
	var totpSecret, lockedUntil sql.NullString
	var recoveryHashes string

	err := s.db.QueryRowContext(ctx, `
		SELECT id, username, email, display_name, password_hash, role, quota_bytes, used_bytes,
		       is_active, totp_enabled, totp_secret, totp_recovery_hashes, totp_last_step, locked_until,
		       created_at, updated_at
		FROM users
		WHERE username = ? OR email = ?
		LIMIT 1
	`, ident, ident).Scan(
		&u.ID, &u.Username, &u.Email, &u.DisplayName, &pwdHash,
		&u.Role, &u.QuotaBytes, &u.UsedBytes,
		&isActiveInt, &totpEnabledInt, &totpSecret, &recoveryHashes, &totpLastStep, &lockedUntil,
		&u.CreatedAt, &u.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		if dummyHash != "" {
			if _, verifyErr := VerifyPassword(ctx, password, dummyHash); verifyErr != nil {
				return nil, "", time.Time{}, verifyErr
			}
		}
		return nil, "", time.Time{}, ErrInvalidCredentials
	}
	if err != nil {
		return nil, "", time.Time{}, err
	}

	now := time.Now().UTC()
	var activeLockUntil time.Time
	isLocked := false
	if lockedUntil.Valid && lockedUntil.String != "" {
		if lockTime, tErr := time.Parse(time.RFC3339, lockedUntil.String); tErr == nil && lockTime.After(now) {
			isLocked = true
			activeLockUntil = lockTime
		}
	}

	// Always verify Argon2id before exposing lock/disabled state to prevent pre-auth account enumeration & timing side-channels.
	ok, err := VerifyPassword(ctx, password, pwdHash)
	if err != nil {
		return nil, "", time.Time{}, err
	}
	if !ok {
		if !isLocked {
			s.recordFailedAttempt(ctx, u.ID, now)
		}
		return nil, "", time.Time{}, ErrInvalidCredentials
	}
	if isLocked {
		return nil, "", time.Time{}, &accountLockError{until: activeLockUntil}
	}

	u.IsActive = isActiveInt == 1
	if !u.IsActive {
		return nil, "", time.Time{}, ErrUserDisabled
	}

	u.TOTPEnabled = totpEnabledInt == 1
	var updatedCodes string
	var matchedTOTPStep int64
	if u.TOTPEnabled {
		cleanCode := strings.TrimSpace(totpCode)
		if cleanCode == "" {
			return nil, "", time.Time{}, ErrTOTPRequired
		}
		totpOK := false
		if totpSecret.Valid {
			matchedTOTPStep, totpOK = VerifyTOTPStep(totpSecret.String, cleanCode, now, totpLastStep)
		}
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
	// A credential reset, account lock, TOTP replay, or 2FA change can race verification.
	var res sql.Result
	if matchedTOTPStep > 0 {
		res, err = tx.ExecContext(ctx, `
			UPDATE users SET failed_login_attempts = 0, locked_until = NULL, totp_last_step = ?
			WHERE id = ? AND is_active = 1 AND role = ? AND password_hash = ? AND totp_enabled = ? AND totp_secret IS ?
			AND totp_last_step < ?
			AND (locked_until IS NULL OR locked_until <= ?)
		`, matchedTOTPStep, u.ID, u.Role, pwdHash, totpEnabledInt, totpSecret, matchedTOTPStep, now.Format(time.RFC3339))
	} else {
		res, err = tx.ExecContext(ctx, `
			UPDATE users SET failed_login_attempts = 0, locked_until = NULL
			WHERE id = ? AND is_active = 1 AND role = ? AND password_hash = ? AND totp_enabled = ? AND totp_secret IS ?
			AND (locked_until IS NULL OR locked_until <= ?)
		`, u.ID, u.Role, pwdHash, totpEnabledInt, totpSecret, now.Format(time.RFC3339))
	}
	if err != nil {
		return nil, "", time.Time{}, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		if matchedTOTPStep > 0 {
			return nil, "", time.Time{}, ErrInvalidTOTP
		}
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
		UPDATE users SET totp_secret = ?, totp_last_step = 0, updated_at = ? WHERE id = ? AND totp_enabled = 0
	`, secret, nowStr, userID)
	if err != nil {
		return "", "", err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return "", "", ErrTOTPAlreadyEnabled
	}
	return secret, BuildOTPAuthURL(username, secret), nil
}

func (s *Service) EnableTOTP(ctx context.Context, userID, sessionID, password, code string) ([]string, error) {
	if password == "" {
		return nil, ErrInvalidCredentials
	}
	now := time.Now().UTC()
	var secret, lockedUntil sql.NullString
	var lastStep int64
	var passwordHash string
	if err := s.db.QueryRowContext(ctx, "SELECT totp_secret, totp_last_step, locked_until, password_hash FROM users WHERE id = ?", userID).Scan(&secret, &lastStep, &lockedUntil, &passwordHash); err != nil {
		return nil, err
	}
	if lockedUntil.Valid && lockedUntil.String != "" {
		if lockTime, tErr := time.Parse(time.RFC3339, lockedUntil.String); tErr == nil && lockTime.After(now) {
			return nil, &accountLockError{until: lockTime}
		}
	}
	ok, err := VerifyPassword(ctx, password, passwordHash)
	if err != nil {
		return nil, err
	}
	if !ok {
		s.recordFailedAttempt(ctx, userID, now)
		return nil, ErrInvalidCredentials
	}
	if !secret.Valid || secret.String == "" {
		return nil, errors.New("inisiasi 2FA belum dijalankan")
	}
	matchedStep, ok := VerifyTOTPStep(secret.String, code, now, lastStep)
	if !ok {
		s.recordFailedAttempt(ctx, userID, now)
		return nil, ErrInvalidTOTP
	}
	plainCodes, hashesJSON, err := GenerateRecoveryCodes(8)
	if err != nil {
		return nil, err
	}
	nowStr := now.Format(time.RFC3339)
	res, err := s.db.ExecContext(ctx, `
		UPDATE users SET totp_enabled = 1, totp_recovery_hashes = ?, totp_last_step = ?, failed_login_attempts = 0, locked_until = NULL, updated_at = ?
		WHERE id = ? AND is_active = 1 AND totp_enabled = 0 AND totp_secret = ? AND totp_last_step < ?
		AND (locked_until IS NULL OR locked_until <= ?) AND password_hash = ?
		AND EXISTS (SELECT 1 FROM sessions WHERE id = ? AND user_id = users.id AND expires_at > ?)
	`, hashesJSON, matchedStep, nowStr, userID, secret.String, matchedStep, nowStr, passwordHash, sessionID, nowStr)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return nil, errors.New("konfigurasi 2FA telah berubah, muat ulang pengaturan akun")
	}
	return plainCodes, nil
}

func (s *Service) DisableTOTP(ctx context.Context, userID, currentSessionID, password, code string) error {
	now := time.Now().UTC()
	var pwdHash, recoveryHashes string
	var totpEnabled int
	var lastStep int64
	var secret, lockedUntil sql.NullString
	if err := s.db.QueryRowContext(ctx, `
		SELECT password_hash, totp_enabled, totp_secret, totp_recovery_hashes, totp_last_step, locked_until
		FROM users WHERE id = ?
	`, userID).Scan(&pwdHash, &totpEnabled, &secret, &recoveryHashes, &lastStep, &lockedUntil); err != nil {
		return err
	}
	isLocked := false
	var lockTime time.Time
	if lockedUntil.Valid && lockedUntil.String != "" {
		if lt, tErr := time.Parse(time.RFC3339, lockedUntil.String); tErr == nil && lt.After(now) {
			isLocked = true
			lockTime = lt
		}
	}

	ok, err := VerifyPassword(ctx, password, pwdHash)
	if err != nil {
		return err
	}
	if !ok {
		if !isLocked {
			s.recordFailedAttempt(ctx, userID, now)
		}
		return ErrInvalidCredentials
	}
	if isLocked {
		return &accountLockError{until: lockTime}
	}
	if totpEnabled != 1 {
		return nil
	}

	cleanCode := strings.TrimSpace(code)
	if cleanCode == "" {
		s.recordFailedAttempt(ctx, userID, now)
		return ErrTOTPRequired
	}
	var matchedStep int64
	totpOK := false
	if secret.Valid && secret.String != "" {
		matchedStep, totpOK = VerifyTOTPStep(secret.String, cleanCode, now, lastStep)
	}
	if !totpOK {
		totpOK, _ = ConsumeRecoveryCode(recoveryHashes, cleanCode)
		matchedStep = lastStep
	}
	if !totpOK {
		s.recordFailedAttempt(ctx, userID, now)
		return ErrInvalidTOTP
	}

	nowStr := now.Format(time.RFC3339)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `
		UPDATE users
		SET totp_enabled = 0, totp_secret = NULL, totp_recovery_hashes = '[]', totp_last_step = ?,
		    failed_login_attempts = 0, locked_until = NULL, updated_at = ?
		WHERE id = ? AND is_active = 1 AND password_hash = ? AND totp_enabled = 1 AND totp_secret IS ?
		AND totp_last_step = ? AND totp_recovery_hashes = ? AND (locked_until IS NULL OR locked_until <= ?)
	`, matchedStep, nowStr, userID, pwdHash, secret, lastStep, recoveryHashes, nowStr)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrInvalidTOTP
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ? AND id != ?", userID, currentSessionID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) Logout(ctx context.Context, sessionID string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE id = ?", sessionID)
	return err
}

func (s *Service) verifyCurrentPassword(ctx context.Context, userID, currentPassword string) (string, error) {
	now := time.Now().UTC()
	var pwdHash string
	var lockedUntil sql.NullString
	if err := s.db.QueryRowContext(ctx, "SELECT password_hash, locked_until FROM users WHERE id = ?", userID).Scan(&pwdHash, &lockedUntil); err != nil {
		return "", err
	}
	isLocked := false
	var lockTime time.Time
	if lockedUntil.Valid && lockedUntil.String != "" {
		if lt, tErr := time.Parse(time.RFC3339, lockedUntil.String); tErr == nil && lt.After(now) {
			isLocked = true
			lockTime = lt
		}
	}
	ok, err := VerifyPassword(ctx, currentPassword, pwdHash)
	if err != nil {
		return "", err
	}
	if !ok {
		if !isLocked {
			s.recordFailedAttempt(ctx, userID, now)
		}
		return "", ErrInvalidCredentials
	}
	if isLocked {
		return "", &accountLockError{until: lockTime}
	}
	return pwdHash, nil
}

type Profile struct {
	Username    string `json:"username"`
	Email       string `json:"email"`
	DisplayName string `json:"displayName"`
}

func (s *Service) UpdateProfile(ctx context.Context, userID, currentPassword string, profile Profile) (Profile, error) {
	profile.Username = strings.TrimSpace(profile.Username)
	profile.Email = strings.ToLower(strings.TrimSpace(profile.Email))
	profile.DisplayName = strings.TrimSpace(profile.DisplayName)
	addr, err := mail.ParseAddress(profile.Email)
	if !inviteUsernameRegex.MatchString(profile.Username) || err != nil || addr.Address != profile.Email ||
		len(profile.Email) > 120 || utf8.RuneCountInString(profile.DisplayName) > 120 {
		return Profile{}, ErrInvalidProfile
	}
	if profile.DisplayName == "" {
		profile.DisplayName = profile.Username
	}
	hash, err := s.verifyCurrentPassword(ctx, userID, currentPassword)
	if err != nil {
		return Profile{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.ExecContext(ctx, `UPDATE users SET username = ?, email = ?, display_name = ?, updated_at = ?,
		failed_login_attempts = 0, locked_until = NULL
		WHERE id = ? AND is_active = 1 AND password_hash = ? AND (locked_until IS NULL OR locked_until <= ?)`,
		profile.Username, profile.Email, profile.DisplayName, now, userID, hash, now)
	var dbErr *sqlite.Error
	if errors.As(err, &dbErr) && dbErr.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE {
		return Profile{}, ErrDuplicateUser
	}
	if err != nil {
		return Profile{}, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return Profile{}, err
	} else if n != 1 {
		return Profile{}, ErrInvalidCredentials
	}
	return profile, nil
}

func (s *Service) ChangePassword(ctx context.Context, userID, currentSessionID, currentPassword, newPassword string, revokeOtherSessions bool) error {
	pwdHash, err := s.verifyCurrentPassword(ctx, userID, currentPassword)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	newHash, err := HashPassword(ctx, newPassword)
	if err != nil {
		return err
	}
	nowStr := now.Format(time.RFC3339)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "UPDATE users SET password_hash = ?, failed_login_attempts = 0, locked_until = NULL, updated_at = ? WHERE id = ? AND is_active = 1 AND password_hash = ? AND (locked_until IS NULL OR locked_until <= ?)", newHash, nowStr, userID, pwdHash, nowStr)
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
	if err := tx.Commit(); err != nil {
		return err
	}
	// Remove one-time bootstrap credential file once an admin rotates their password
	var role string
	if err := s.db.QueryRowContext(ctx, "SELECT role FROM users WHERE id = ?", userID).Scan(&role); err == nil && role == "ADMIN" {
		_ = os.Remove(filepath.Join(s.cfg.ConfigDir, "initial_admin_password.txt"))
		_ = os.Remove(filepath.Join(s.cfg.ConfigDir, "initial_admin_credentials.txt"))
	}
	return nil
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
	var otherUsed, totalFamily int64
	if user.Role == "ADMIN" {
		_ = s.db.QueryRowContext(ctx, "SELECT COALESCE(SUM(used_bytes), 0) FROM users WHERE id != ?", user.ID).Scan(&otherUsed)
		totalFamily = user.UsedBytes + otherUsed
	}

	var freeInt64 int64
	if disk.FreeBytes > uint64(math.MaxInt64) {
		freeInt64 = math.MaxInt64
	} else {
		freeInt64 = int64(disk.FreeBytes)
	}

	// The user's reachable capacity is their existing content plus the remaining disk space.
	var physicalCeiling int64
	if freeInt64 > math.MaxInt64-user.UsedBytes {
		physicalCeiling = math.MaxInt64
	} else {
		physicalCeiling = user.UsedBytes + freeInt64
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
	if _, err := s.GetInviteByCode(ctx, cleanCode); err != nil {
		return nil, "", time.Time{}, err
	}
	pwdHash, err := HashPassword(ctx, in.Password)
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
	err = tx.QueryRowContext(ctx, `
		UPDATE family_invites SET used_count = used_count + 1
		WHERE code = ? AND is_active = 1 AND used_count < max_uses
		  AND unixepoch(expires_at) > unixepoch(?)
		RETURNING id, quota_bytes
	`, cleanCode, nowStr).Scan(&inviteID, &quotaBytes)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", time.Time{}, ErrInviteInvalid
	}
	if err != nil {
		return nil, "", time.Time{}, err
	}

	var dup int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(1) FROM users WHERE username = ? OR email = ?", username, email).Scan(&dup); err != nil {
		return nil, "", time.Time{}, err
	}
	if dup > 0 {
		return nil, "", time.Time{}, ErrDuplicateUser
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
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO family_invite_redemptions (invite_id, user_id, username, registered_at)
		VALUES (?, ?, ?, ?)
	`, inviteID, userID, username, nowStr); err != nil {
		return nil, "", time.Time{}, err
	}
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
