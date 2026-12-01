package common

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"os"
	"strings"
)

// Supplier channel keys are stored encrypted. The format, shared with the
// gateway that decrypts them (docs/vendor-pool-pg-contract.md), is
//
//	enc:v1:<standard base64 with padding of nonce(12 bytes) || AES-256-GCM ciphertext and tag>
//
// with no additional authenticated data. The 32-byte key is the standard
// base64 value of POOL_KEY_ENCRYPTION_KEY. Errors never carry a key or a
// plaintext.

const (
	PoolKeyEncryptionKeyEnv = "POOL_KEY_ENCRYPTION_KEY"
	PoolKeyPrefix           = "enc:v1:"
	poolKeyNonceSize        = 12
)

var (
	ErrPoolKeyEncryptionKeyMissing = errors.New("POOL_KEY_ENCRYPTION_KEY is not set: supplier keys cannot be stored")
	ErrPoolKeyEncryptionKeyInvalid = errors.New("POOL_KEY_ENCRYPTION_KEY must be the base64 encoding of 32 bytes")
	ErrPoolKeyCiphertextInvalid    = errors.New("invalid encrypted supplier key")
)

// PoolKeyEncryptionKey reads and validates POOL_KEY_ENCRYPTION_KEY.
func PoolKeyEncryptionKey() ([]byte, error) {
	raw := strings.TrimSpace(os.Getenv(PoolKeyEncryptionKeyEnv))
	if raw == "" {
		return nil, ErrPoolKeyEncryptionKeyMissing
	}
	key, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(key) != 32 {
		return nil, ErrPoolKeyEncryptionKeyInvalid
	}
	return key, nil
}

// EncryptPoolKey encrypts a supplier key with a random nonce.
func EncryptPoolKey(plaintext string) (string, error) {
	key, err := PoolKeyEncryptionKey()
	if err != nil {
		return "", err
	}
	nonce := make([]byte, poolKeyNonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return EncryptPoolKeyWithNonce(key, nonce, plaintext)
}

// EncryptPoolKeyWithNonce is EncryptPoolKey with a given key and nonce; it
// exists for test vectors. A nonce must never be reused with the same key.
func EncryptPoolKeyWithNonce(key, nonce []byte, plaintext string) (string, error) {
	aead, err := newPoolKeyAEAD(key)
	if err != nil {
		return "", err
	}
	if len(nonce) != poolKeyNonceSize {
		return "", errors.New("supplier key nonce must be 12 bytes")
	}
	sealed := aead.Seal(append([]byte{}, nonce...), nonce, []byte(plaintext), nil)
	return PoolKeyPrefix + base64.StdEncoding.EncodeToString(sealed), nil
}

// DecryptPoolKey decrypts a value written by EncryptPoolKey.
func DecryptPoolKey(value string) (string, error) {
	key, err := PoolKeyEncryptionKey()
	if err != nil {
		return "", err
	}
	return DecryptPoolKeyWith(key, value)
}

func DecryptPoolKeyWith(key []byte, value string) (string, error) {
	aead, err := newPoolKeyAEAD(key)
	if err != nil {
		return "", err
	}
	if !IsEncryptedPoolKey(value) {
		return "", ErrPoolKeyCiphertextInvalid
	}
	sealed, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(value, PoolKeyPrefix))
	if err != nil || len(sealed) < poolKeyNonceSize+aead.Overhead() {
		return "", ErrPoolKeyCiphertextInvalid
	}
	plaintext, err := aead.Open(nil, sealed[:poolKeyNonceSize], sealed[poolKeyNonceSize:], nil)
	if err != nil {
		return "", ErrPoolKeyCiphertextInvalid
	}
	return string(plaintext), nil
}

// IsEncryptedPoolKey reports whether the value has the encrypted key format.
func IsEncryptedPoolKey(value string) bool {
	return strings.HasPrefix(value, PoolKeyPrefix)
}

func newPoolKeyAEAD(key []byte) (cipher.AEAD, error) {
	if len(key) != 32 {
		return nil, ErrPoolKeyEncryptionKeyInvalid
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
