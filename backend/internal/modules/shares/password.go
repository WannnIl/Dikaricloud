package shares

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"errors"

	"dikaricloud/backend/internal/modules/auth"
)

var ErrSharePasswordUnavailable = errors.New("Kata sandi tidak dapat ditampilkan. Tetapkan kata sandi baru untuk tautan ini.")

func (s *Service) passwordCipher() (cipher.AEAD, error) {
	mac := hmac.New(sha256.New, []byte(s.cfg.AppSecret))
	mac.Write([]byte("dikaricloud/share-password/v1"))
	block, err := aes.NewCipher(mac.Sum(nil))
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (s *Service) protectSharePassword(ctx context.Context, shareID, password string) (string, []byte, error) {
	hash, err := auth.HashPassword(ctx, password)
	if err != nil {
		return "", nil, err
	}
	aead, err := s.passwordCipher()
	if err != nil {
		return "", nil, err
	}
	return hash, aead.Seal(nil, nil, []byte(password), []byte(shareID)), nil
}

func (s *Service) RevealSharePassword(ctx context.Context, userID, shareID string) (string, error) {
	var encrypted []byte
	err := s.db.QueryRowContext(ctx, `
		SELECT sh.password_ciphertext FROM shares sh
		JOIN nodes n ON n.id = sh.node_id
		WHERE sh.id = ? AND sh.creator_id = ? AND n.is_trashed = 0
	`, shareID, userID).Scan(&encrypted)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrShareNotFound
	}
	if err != nil {
		return "", err
	}
	if len(encrypted) == 0 {
		return "", ErrSharePasswordUnavailable
	}
	aead, err := s.passwordCipher()
	if err != nil {
		return "", err
	}
	password, err := aead.Open(nil, nil, encrypted, []byte(shareID))
	if err != nil {
		return "", ErrSharePasswordUnavailable
	}
	return string(password), nil
}
