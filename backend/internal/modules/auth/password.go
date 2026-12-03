package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
)

const (
	argonMemory      uint32 = 64 * 1024 // 64 MiB
	argonIterations  uint32 = 3
	argonParallelism uint8  = 2
	argonSaltLen            = 16
	argonKeyLen      uint32 = 32
)

// Precomputed dummy hash used during login when username does not exist to prevent timing enumeration.
var dummyHash string

var ErrPasswordBusy = errors.New("server sedang sibuk memeriksa kata sandi. Coba lagi sebentar")

// Two Argon2 operations use up to 128 MiB of working memory per server process.
var passwordSlots = make(chan struct{}, 2)

func passwordKey(ctx context.Context, plain, salt []byte, iterations, memory uint32, parallelism uint8, length uint32) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	wait := time.NewTimer(2 * time.Second)
	defer wait.Stop()
	select {
	case passwordSlots <- struct{}{}:
		defer func() { <-passwordSlots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-wait.C:
		return nil, ErrPasswordBusy
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return argon2.IDKey(plain, salt, iterations, memory, parallelism, length), nil
}

func init() {
	h, err := HashPassword(context.Background(), "dummy-timing-guard-password-not-valid")
	if err == nil {
		dummyHash = h
	}
}

func HashPassword(ctx context.Context, plain string) (string, error) {
	if len(plain) < 8 {
		return "", errors.New("password minimal harus 8 karakter")
	}
	if len(plain) > 256 {
		return "", errors.New("password terlalu panjang (maksimal 256 karakter)")
	}
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("read salt: %w", err)
	}
	key, err := passwordKey(ctx, []byte(plain), salt, argonIterations, argonMemory, argonParallelism, argonKeyLen)
	if err != nil {
		return "", err
	}
	b64Salt := base64.RawStdEncoding.EncodeToString(salt)
	b64Key := base64.RawStdEncoding.EncodeToString(key)

	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonIterations, argonParallelism, b64Salt, b64Key), nil
}

func VerifyPassword(ctx context.Context, plain, encoded string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errors.New("format hash password tidak dikenali")
	}

	var memory, iterations uint32
	var parallelism uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &iterations, &parallelism); err != nil {
		return false, fmt.Errorf("parse argon2 params: %w", err)
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, fmt.Errorf("decode salt: %w", err)
	}
	expectedKey, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false, fmt.Errorf("decode key: %w", err)
	}

	if memory < 8 || memory > argonMemory || iterations == 0 || iterations > argonIterations ||
		parallelism == 0 || parallelism > argonParallelism || len(expectedKey) != int(argonKeyLen) {
		return false, errors.New("parameter hash password tidak valid")
	}
	computed, err := passwordKey(ctx, []byte(plain), salt, iterations, memory, parallelism, uint32(len(expectedKey)))
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(computed, expectedKey) == 1, nil
}
