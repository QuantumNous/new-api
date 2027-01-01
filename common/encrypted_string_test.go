package common

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEncryptDecryptChannelKeyRoundTrip(t *testing.T) {
	original := "sk-test-key-12345"
	encrypted, err := EncryptChannelKey(original)
	require.NoError(t, err)
	require.NotEqual(t, original, encrypted, "ciphertext must differ from plaintext")
	require.True(t, strings.HasPrefix(encrypted, "enc:v1:"), "ciphertext must carry the version prefix")

	decrypted, err := DecryptChannelKey(encrypted)
	require.NoError(t, err)
	assert.Equal(t, original, decrypted)
}

func TestDecryptChannelKeyLegacyPlaintextPassthrough(t *testing.T) {
	legacy := "sk-legacy-plaintext"
	decrypted, err := DecryptChannelKey(legacy)
	require.NoError(t, err)
	assert.Equal(t, legacy, decrypted, "legacy plaintext must be returned unchanged")
}

func TestEncryptChannelKeyIdempotent(t *testing.T) {
	encrypted, err := EncryptChannelKey("sk-idempotent")
	require.NoError(t, err)

	again, err := EncryptChannelKey(encrypted)
	require.NoError(t, err)
	assert.Equal(t, encrypted, again, "already-encrypted values must not be double-encrypted")
}

func TestEncryptChannelKeyDeterministic(t *testing.T) {
	first, err := EncryptChannelKey("sk-deterministic")
	require.NoError(t, err)
	second, err := EncryptChannelKey("sk-deterministic")
	require.NoError(t, err)
	assert.Equal(t, first, second, "equal plaintexts must produce equal ciphertext for equality comparisons")

	different, err := EncryptChannelKey("sk-other")
	require.NoError(t, err)
	assert.NotEqual(t, first, different, "different plaintexts must produce different ciphertext")
}

func TestEncryptChannelKeyEmpty(t *testing.T) {
	encrypted, err := EncryptChannelKey("")
	require.NoError(t, err)
	assert.Empty(t, encrypted)

	decrypted, err := DecryptChannelKey("")
	require.NoError(t, err)
	assert.Empty(t, decrypted)
}

func TestDecryptChannelKeyRejectsTampered(t *testing.T) {
	encrypted, err := EncryptChannelKey("sk-tamper")
	require.NoError(t, err)

	raw := strings.TrimPrefix(encrypted, "enc:v1:")
	// Corrupt a byte in the middle of the payload (the trailing base64 chars
	// can encode padding bits that don't affect the decoded bytes).
	mid := len(raw) / 2
	replacement := byte('A')
	if raw[mid] == 'A' {
		replacement = 'B'
	}
	corrupted := raw[:mid] + string(replacement) + raw[mid+1:]
	_, err = DecryptChannelKey("enc:v1:" + corrupted)
	assert.Error(t, err, "tampered ciphertext must fail authentication")
}
