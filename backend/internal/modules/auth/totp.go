package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"dikaricloud/backend/internal/pkg/id"
)

var totpBase32 = base32.StdEncoding.WithPadding(base32.NoPadding)

func GenerateTOTPSecret() (string, error) {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return totpBase32.EncodeToString(b), nil
}

func BuildOTPAuthURL(username, secret string) string {
	issuer := "Dikaricloud"
	label := url.PathEscape(fmt.Sprintf("%s:%s", issuer, username))
	q := url.Values{}
	q.Set("secret", secret)
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", "6")
	q.Set("period", "30")
	return fmt.Sprintf("otpauth://totp/%s?%s", label, q.Encode())
}

func VerifyTOTP(secret, code string, now time.Time) bool {
	_, ok := VerifyTOTPStep(secret, code, now, 0)
	return ok
}

// VerifyTOTPStep validates a 6-digit TOTP code and rejects any time-step <= lastUsedStep (RFC 6238 §5.2).
func VerifyTOTPStep(secret, code string, now time.Time, lastUsedStep int64) (int64, bool) {
	cleanCode := strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	if len(cleanCode) != 6 {
		return 0, false
	}
	key, err := totpBase32.DecodeString(strings.ToUpper(strings.TrimSpace(secret)))
	if err != nil {
		return 0, false
	}
	counter := now.UTC().Unix() / 30
	for _, delta := range []int64{-1, 0, 1} {
		step := counter + delta
		if lastUsedStep > 0 && step <= lastUsedStep {
			continue
		}
		expected := computeHOTP(key, uint64(step))
		if hmac.Equal([]byte(cleanCode), []byte(expected)) {
			return step, true
		}
	}
	return 0, false
}

// GenerateTOTPCode is useful for deterministic testing and verification.
func GenerateTOTPCode(secret string, now time.Time) (string, error) {
	key, err := totpBase32.DecodeString(strings.ToUpper(strings.TrimSpace(secret)))
	if err != nil {
		return "", err
	}
	counter := now.UTC().Unix() / 30
	return computeHOTP(key, uint64(counter)), nil
}

func computeHOTP(key []byte, counter uint64) string {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], counter)
	mac := hmac.New(sha1.New, key)
	_, _ = mac.Write(buf[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	binCode := (uint32(sum[offset]&0x7f) << 24) |
		(uint32(sum[offset+1]) << 16) |
		(uint32(sum[offset+2]) << 8) |
		uint32(sum[offset+3])
	otp := binCode % 1000000
	return fmt.Sprintf("%06d", otp)
}

func GenerateRecoveryCodes(count int) ([]string, string, error) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	plain := make([]string, 0, count)
	hashes := make([]string, 0, count)
	raw := make([]byte, 8)
	for i := 0; i < count; i++ {
		if _, err := rand.Read(raw); err != nil {
			return nil, "", err
		}
		var sb strings.Builder
		for j := 0; j < 8; j++ {
			if j == 4 {
				sb.WriteByte('-')
			}
			sb.WriteByte(alphabet[int(raw[j])%len(alphabet)])
		}
		code := sb.String()
		plain = append(plain, code)
		hashes = append(hashes, id.SHA256Hex(normalizeRecoveryCode(code)))
	}
	jsonBytes, err := json.Marshal(hashes)
	if err != nil {
		return nil, "", err
	}
	return plain, string(jsonBytes), nil
}

func ConsumeRecoveryCode(hashesJSON, inputCode string) (bool, string) {
	var hashes []string
	if err := json.Unmarshal([]byte(hashesJSON), &hashes); err != nil || len(hashes) == 0 {
		return false, hashesJSON
	}
	targetHash := id.SHA256Hex(normalizeRecoveryCode(inputCode))
	if targetHash == id.SHA256Hex("") {
		return false, hashesJSON
	}
	for idx, h := range hashes {
		if hmac.Equal([]byte(h), []byte(targetHash)) {
			updated := append(hashes[:idx], hashes[idx+1:]...)
			b, _ := json.Marshal(updated)
			return true, string(b)
		}
	}
	return false, hashesJSON
}

func normalizeRecoveryCode(code string) string {
	s := strings.ToUpper(strings.TrimSpace(code))
	s = strings.ReplaceAll(s, "-", "")
	s = strings.ReplaceAll(s, " ", "")
	return s
}
