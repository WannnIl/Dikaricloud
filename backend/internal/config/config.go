package config

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"dikaricloud/backend/internal/pkg/id"
)

type Config struct {
	AppEnv                     string
	Host                       string
	Port                       int
	ConfigDir                  string
	DataDir                    string
	FrontendDistDir            string
	AppSecret                  string
	TrustedProxies             []string
	CORSAllowedOrigins         []string
	CookieName                 string
	SecureCookieMode           string // "auto", "true", "false"
	SessionTTL                 time.Duration
	ChunkSizeBytes             int64
	MaxChunkSizeBytes          int64
	UploadSessionTTL           time.Duration
	TrashRetentionDays         int
	SmartDedupEnabled          bool
	ThumbnailWorkers           int
	FFmpegEnabled              bool
	FFmpegBin                  string
	LoginRateLimitPerMin       int
	ShareUnlockRateLimitPerMin int
	DefaultUserQuotaBytes      int64
	InitialAdminUser           string
	InitialAdminEmail          string
	InitialAdminPassword       string
}

func Load() (*Config, error) {
	loadDotEnv(".env")
	loadDotEnv("../.env")

	cfg := &Config{
		AppEnv:                     getEnv("APP_ENV", "production"),
		Host:                       getEnv("HOST", "0.0.0.0"),
		Port:                       getEnvInt("PORT", 8080),
		ConfigDir:                  getEnv("CONFIG_DIR", "./var/config"),
		DataDir:                    getEnv("DATA_DIR", "./var/data"),
		FrontendDistDir:            getEnv("FRONTEND_DIST_DIR", "../frontend/dist"),
		AppSecret:                  os.Getenv("APP_SECRET"),
		TrustedProxies:             splitCSV(getEnv("TRUSTED_PROXIES", "127.0.0.1,::1")),
		CORSAllowedOrigins:         splitCSV(os.Getenv("CORS_ALLOWED_ORIGINS")),
		CookieName:                 getEnv("SESSION_COOKIE_NAME", "dikaricloud_session"),
		SecureCookieMode:           strings.ToLower(getEnv("SECURE_COOKIE", "auto")),
		SessionTTL:                 time.Duration(getEnvInt("SESSION_TTL_HOURS", 168)) * time.Hour,
		ChunkSizeBytes:             getEnvInt64("CHUNK_SIZE_BYTES", 10*1024*1024),
		MaxChunkSizeBytes:          getEnvInt64("MAX_CHUNK_SIZE_BYTES", 50*1024*1024),
		UploadSessionTTL:           time.Duration(getEnvInt("UPLOAD_SESSION_TTL_HOURS", 24)) * time.Hour,
		TrashRetentionDays:         getEnvInt("TRASH_RETENTION_DAYS", 30),
		SmartDedupEnabled:          getEnvBool("SMART_DEDUP_ENABLED", false),
		ThumbnailWorkers:           getEnvInt("THUMBNAIL_WORKERS", 2),
		FFmpegEnabled:              getEnvBool("FFMPEG_ENABLED", true),
		FFmpegBin:                  getEnv("FFMPEG_BIN", "ffmpeg"),
		LoginRateLimitPerMin:       getEnvInt("LOGIN_RATE_LIMIT_PER_MIN", 8),
		ShareUnlockRateLimitPerMin: getEnvInt("SHARE_UNLOCK_RATE_LIMIT_PER_MIN", 8),
		DefaultUserQuotaBytes:      getEnvInt64("DEFAULT_USER_QUOTA_BYTES", 10*1024*1024*1024),
		InitialAdminUser:           getEnv("INITIAL_ADMIN_USER", "admin"),
		InitialAdminEmail:          getEnv("INITIAL_ADMIN_EMAIL", "admin@dikaricloud.local"),
		InitialAdminPassword:       os.Getenv("INITIAL_ADMIN_PASSWORD"),
	}

	absConfig, err := filepath.Abs(cfg.ConfigDir)
	if err != nil {
		return nil, fmt.Errorf("resolve CONFIG_DIR: %w", err)
	}
	cfg.ConfigDir = absConfig

	absData, err := filepath.Abs(cfg.DataDir)
	if err != nil {
		return nil, fmt.Errorf("resolve DATA_DIR: %w", err)
	}
	cfg.DataDir = absData

	if cfg.ChunkSizeBytes < 256*1024 {
		cfg.ChunkSizeBytes = 256 * 1024
	}
	if cfg.MaxChunkSizeBytes < cfg.ChunkSizeBytes {
		cfg.MaxChunkSizeBytes = cfg.ChunkSizeBytes
	}
	if cfg.ThumbnailWorkers < 1 {
		cfg.ThumbnailWorkers = 1
	}

	if err := EnsureDirectories(cfg); err != nil {
		return nil, err
	}

	if strings.TrimSpace(cfg.AppSecret) == "" {
		secret, err := loadOrCreateSecret(filepath.Join(cfg.ConfigDir, ".app_secret"))
		if err != nil {
			return nil, err
		}
		cfg.AppSecret = secret
	}

	return cfg, nil
}

func (c *Config) UseSecureCookie(isHTTPS bool) bool {
	switch c.SecureCookieMode {
	case "true", "1":
		return true
	case "false", "0":
		return false
	default:
		return isHTTPS
	}
}

func EnsureDirectories(cfg *Config) error {
	dirs := []string{
		cfg.ConfigDir,
		cfg.DataDir,
		filepath.Join(cfg.DataDir, "users"),
		filepath.Join(cfg.DataDir, "uploads"),
		filepath.Join(cfg.DataDir, "thumbs"),
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o750); err != nil {
			return fmt.Errorf("mkdir %s: %w", d, err)
		}
	}
	return nil
}

func (c *Config) DBPath() string {
	return filepath.Join(c.ConfigDir, "dikaricloud.db")
}

func (c *Config) UploadsDir() string {
	return filepath.Join(c.DataDir, "uploads")
}

func (c *Config) ThumbsDir() string {
	return filepath.Join(c.DataDir, "thumbs")
}

func (c *Config) UsersDir() string {
	return filepath.Join(c.DataDir, "users")
}

func loadOrCreateSecret(path string) (string, error) {
	if raw, err := os.ReadFile(path); err == nil {
		s := strings.TrimSpace(string(raw))
		if len(s) >= 32 {
			return s, nil
		}
	}
	secret, err := id.NewToken(32)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(secret+"\n"), 0o600); err != nil {
		return "", fmt.Errorf("persist app secret: %w", err)
	}
	return secret, nil
}

func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		v = strings.Trim(v, `"'`)
		if k != "" && os.Getenv(k) == "" {
			_ = os.Setenv(k, v)
		}
	}
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}

func getEnvInt64(key string, fallback int64) int64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return fallback
	}
	return n
}

func getEnvBool(key string, fallback bool) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	switch v {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

func splitCSV(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
