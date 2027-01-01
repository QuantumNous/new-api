package common

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync"

	"golang.org/x/crypto/bcrypt"
)

func GenerateHMACWithKey(key []byte, data string) string {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(data))
	return hex.EncodeToString(h.Sum(nil))
}

func GenerateHMAC(data string) string {
	h := hmac.New(sha256.New, []byte(CryptoSecret))
	h.Write([]byte(data))
	return hex.EncodeToString(h.Sum(nil))
}

func Password2Hash(password string) (string, error) {
	passwordBytes := []byte(password)
	hashedPassword, err := bcrypt.GenerateFromPassword(passwordBytes, bcrypt.DefaultCost)
	return string(hashedPassword), err
}

func ValidatePasswordAndHash(password string, hash string) bool {
	if strings.HasPrefix(hash, "$argon2id$") {
		return validateArgon2AccountPassword(password, hash)
	}
	err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password))
	return err == nil
}

// dummyPasswordHash is compared against when a login targets an account that does
// not exist, so the response time of a failed login does not reveal whether an
// account exists (OWASP ASVS V2.1.1). The comparison result is discarded.
var (
	dummyPasswordHashOnce sync.Once
	dummyPasswordHash     []byte
)

// ValidatePasswordWithDummyHash performs a password hash comparison against a
// fixed synthetic hash purely to equalize login timing for unknown accounts.
func ValidatePasswordWithDummyHash(password string) {
	dummyPasswordHashOnce.Do(func() {
		hash, err := bcrypt.GenerateFromPassword([]byte("dummy-password-for-timing-equalization"), bcrypt.DefaultCost)
		if err != nil {
			return
		}
		dummyPasswordHash = hash
	})
	if len(dummyPasswordHash) == 0 {
		return
	}
	_ = bcrypt.CompareHashAndPassword(dummyPasswordHash, []byte(password))
}
