package domain

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
)

const encPrefix = "v1:gcm:"

// SecretBox provides authenticated AES-256-GCM encryption for API keys and credentials
// stored as admin UI overrides in PostgreSQL.
type SecretBox struct {
	aead cipher.AEAD
}

// NewSecretBox constructs a SecretBox from MEDIA_TOKEN_ENCRYPTION_KEY (64-char hex,
// 32-byte base64, or >=32-byte string). If primary is empty, falls back to a
// domain-separated SHA-256 derivation of fallbackKey (APP_SESSION_KEY).
func NewSecretBox(primary string, fallbackKey []byte) (*SecretBox, error) {
	key, err := deriveAES256Key(primary, fallbackKey)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create aes cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create gcm: %w", err)
	}
	return &SecretBox{aead: aead}, nil
}

func deriveAES256Key(primary string, fallbackKey []byte) ([]byte, error) {
	raw := strings.TrimSpace(primary)
	if raw != "" {
		if len(raw) == 64 {
			if decoded, err := hex.DecodeString(raw); err == nil && len(decoded) == 32 {
				return decoded, nil
			}
		}
		for _, enc := range []*base64.Encoding{
			base64.StdEncoding,
			base64.RawStdEncoding,
			base64.URLEncoding,
			base64.RawURLEncoding,
		} {
			if decoded, err := enc.DecodeString(raw); err == nil && len(decoded) == 32 {
				return decoded, nil
			}
		}
		if len(raw) >= 32 {
			sum := sha256.Sum256([]byte("media-token-key:" + raw))
			return sum[:], nil
		}
		return nil, errors.New("MEDIA_TOKEN_ENCRYPTION_KEY must be 32 bytes (64 hex chars, 32-byte base64, or >=32 chars)")
	}
	if len(fallbackKey) < 16 {
		return nil, errors.New("encryption key unavailable")
	}
	h := sha256.New()
	h.Write([]byte("media-aes256-gcm-v1:"))
	h.Write(fallbackKey)
	return h.Sum(nil), nil
}

// Encrypt encrypts plaintext into a versioned base64 AES-256-GCM string.
func (b *SecretBox) Encrypt(plaintext string) (string, error) {
	if b == nil || b.aead == nil {
		return "", errors.New("secret box not initialized")
	}
	if plaintext == "" {
		return "", nil
	}
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("generate nonce: %w", err)
	}
	sealed := b.aead.Seal(nonce, nonce, []byte(plaintext), nil)
	return encPrefix + base64.RawStdEncoding.EncodeToString(sealed), nil
}

// Decrypt decrypts a versioned base64 AES-256-GCM string back to plaintext.
func (b *SecretBox) Decrypt(ciphertext string) (string, error) {
	if b == nil || b.aead == nil {
		return "", errors.New("secret box not initialized")
	}
	if ciphertext == "" {
		return "", nil
	}
	if !strings.HasPrefix(ciphertext, encPrefix) {
		return "", errors.New("invalid ciphertext format")
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(ciphertext, encPrefix))
	if err != nil {
		return "", fmt.Errorf("decode ciphertext: %w", err)
	}
	ns := b.aead.NonceSize()
	if len(raw) < ns+b.aead.Overhead() {
		return "", errors.New("ciphertext too short")
	}
	plain, err := b.aead.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return "", fmt.Errorf("decrypt ciphertext: %w", err)
	}
	return string(plain), nil
}
