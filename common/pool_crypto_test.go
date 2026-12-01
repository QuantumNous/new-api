package common

import (
	"encoding/base64"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The test vector of docs/vendor-pool-pg-contract.md. Its key is a published
// test value, never a deployed one.
const (
	poolKeyVectorKey        = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="
	poolKeyVectorPlaintext  = "test-access-key|test-secret|us-east-1"
	poolKeyVectorCiphertext = "enc:v1:AAECAwQFBgcICQoLM2elb+iEoXjoMuSm2owBEfez9EDdCDofSgKR+WgaLddgY9rRnvr7XtKmRJoF51qGT8FX8c0="
)

func TestPoolKeyVector(t *testing.T) {
	key, err := base64.StdEncoding.DecodeString(poolKeyVectorKey)
	require.NoError(t, err)
	nonce := []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}
	encrypted, err := EncryptPoolKeyWithNonce(key, nonce, poolKeyVectorPlaintext)
	require.NoError(t, err)
	assert.Equal(t, poolKeyVectorCiphertext, encrypted)
	plain, err := DecryptPoolKeyWith(key, poolKeyVectorCiphertext)
	require.NoError(t, err)
	assert.Equal(t, poolKeyVectorPlaintext, plain)
}

func TestPoolKeyRoundTripAndFailures(t *testing.T) {
	t.Setenv(PoolKeyEncryptionKeyEnv, "")
	_, err := EncryptPoolKey("test-key")
	require.ErrorIs(t, err, ErrPoolKeyEncryptionKeyMissing)
	t.Setenv(PoolKeyEncryptionKeyEnv, base64.StdEncoding.EncodeToString([]byte("too-short")))
	_, err = EncryptPoolKey("test-key")
	require.ErrorIs(t, err, ErrPoolKeyEncryptionKeyInvalid)

	t.Setenv(PoolKeyEncryptionKeyEnv, poolKeyVectorKey)
	first, err := EncryptPoolKey(poolKeyVectorPlaintext)
	require.NoError(t, err)
	second, err := EncryptPoolKey(poolKeyVectorPlaintext)
	require.NoError(t, err)
	assert.NotEqual(t, first, second, "every encryption draws a fresh nonce")
	assert.NotContains(t, first, "test-")
	plain, err := DecryptPoolKey(first)
	require.NoError(t, err)
	assert.Equal(t, poolKeyVectorPlaintext, plain)

	tampered := []byte(first)
	tampered[len(tampered)-3] ^= 1
	for _, value := range []string{string(tampered), "test-key", PoolKeyPrefix + "!!", PoolKeyPrefix + "AAAA"} {
		_, err = DecryptPoolKey(value)
		assert.ErrorIs(t, err, ErrPoolKeyCiphertextInvalid, value)
	}
	otherKey := make([]byte, 32)
	_, err = DecryptPoolKeyWith(otherKey, first)
	assert.ErrorIs(t, err, ErrPoolKeyCiphertextInvalid)
}
