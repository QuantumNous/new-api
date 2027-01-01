package common

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql/driver"
	"encoding/base64"
	"errors"
	"strings"
)

// encryptedValuePrefix marks a value that is AES-256-GCM encrypted at rest.
// Values without the prefix are treated as legacy plaintext so existing rows
// keep working and are re-encrypted on their next write.
const encryptedValuePrefix = "enc:v1:"

// channelKeyAESKey derives a stable 32-byte key from CryptoSecret.
func channelKeyAESKey() []byte {
	sum := sha256.Sum256([]byte(CryptoSecret))
	return sum[:]
}

// EncryptChannelKey encrypts a value with AES-256-GCM using a key derived from
// CryptoSecret. The nonce is derived deterministically from the plaintext, so
// equal plaintexts produce equal ciphertext. That makes the encrypted value
// usable in equality comparisons (the channel-key optimistic lock compares the
// stored key column) at the cost of revealing, to a reader who can already see
// the ciphertext, that two rows share the same key. It is idempotent: an
// already-encrypted value is returned as-is.
func EncryptChannelKey(plaintext string) (string, error) {
	if plaintext == "" || strings.HasPrefix(plaintext, encryptedValuePrefix) {
		return plaintext, nil
	}
	key := channelKeyAESKey()
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	// Deterministic nonce: HMAC-SHA256 of the plaintext under the encryption
	// key. Different plaintexts yield different nonces with overwhelming
	// probability; identical plaintexts yield identical nonces, which is what
	// makes the ciphertext deterministic.
	nonce := channelKeyNonce(key, plaintext)
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return encryptedValuePrefix + base64.RawStdEncoding.EncodeToString(sealed), nil
}

// channelKeyNonce derives a 12-byte deterministic nonce from the plaintext.
func channelKeyNonce(key []byte, plaintext string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte("nonce:"))
	h.Write([]byte(plaintext))
	sum := h.Sum(nil)
	return sum[:12]
}

// DecryptChannelKey decrypts a value produced by EncryptChannelKey. Legacy
// plaintext values (no prefix) are returned unchanged.
func DecryptChannelKey(stored string) (string, error) {
	if stored == "" || !strings.HasPrefix(stored, encryptedValuePrefix) {
		return stored, nil
	}
	raw := strings.TrimPrefix(stored, encryptedValuePrefix)
	sealed, err := base64.RawStdEncoding.DecodeString(raw)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(channelKeyAESKey())
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(sealed) < gcm.NonceSize() {
		return "", errors.New("encrypted value is too short")
	}
	nonce, ciphertext := sealed[:gcm.NonceSize()], sealed[gcm.NonceSize():]
	plaintext, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", err
	}
	return string(plaintext), nil
}

// EncryptedString is a string column value that is transparently encrypted at
// rest. GORM calls Value on write and Scan on read, so the in-memory value is
// always plaintext while the stored value is ciphertext. Legacy plaintext rows
// remain readable and are re-encrypted the next time the row is written.
type EncryptedString string

// Value implements driver.Valuer, encrypting the value before it is stored.
func (s EncryptedString) Value() (driver.Value, error) {
	return EncryptChannelKey(string(s))
}

// Scan implements sql.Scanner, decrypting the stored value into the field.
func (s *EncryptedString) Scan(value any) error {
	if value == nil {
		*s = ""
		return nil
	}
	var raw string
	switch v := value.(type) {
	case string:
		raw = v
	case []byte:
		raw = string(v)
	default:
		return errors.New("unsupported type for EncryptedString")
	}
	plain, err := DecryptChannelKey(raw)
	if err != nil {
		return err
	}
	*s = EncryptedString(plain)
	return nil
}
