package model

import (
	"context"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"

	"gorm.io/gorm"
)

var errStorageField = errors.New("invalid or unauthenticated storage field")

// StorageValue requires an explicit discriminator alongside the value. A
// legacy secret may itself start with "enc:v1:" or be valid ciphertext.
type StorageValue struct {
	Version int
	Value   string `json:"-"`
}

// StorageField binds ciphertext to a logical field and its stable record ID.
// Neither may depend on the container, DSN or database engine.
type StorageField struct {
	Purpose  string
	RecordID string
}

func (f StorageField) aad(storeID, keyID string) ([]byte, error) {
	if f.Purpose == "" || f.RecordID == "" || !utf8.ValidString(f.Purpose) || !utf8.ValidString(f.RecordID) {
		return nil, errStorageField
	}
	return common.Marshal([5]string{"new-api/field/v1", storeID, keyID, f.Purpose, f.RecordID})
}

func (r *storageKeyring) seal(field StorageField, plaintext string) (StorageValue, error) {
	aad, err := field.aad(r.state.StoreID, r.active)
	if err != nil {
		return StorageValue{}, err
	}
	// Go generates and prepends the 96-bit nonce. Rotate before 2^32
	// invocations per DEK across all nodes, including its initial key check.
	body := r.keys[r.active].Seal(nil, nil, []byte(plaintext), aad)
	return StorageValue{
		Version: StorageEncryptionVersion,
		Value:   "enc:v1:" + r.active + ":" + base64.RawStdEncoding.EncodeToString(body),
	}, nil
}

func (r *storageKeyring) open(field StorageField, keyID, payload string) (string, error) {
	aead := r.keys[keyID]
	if aead == nil {
		return "", errStorageField
	}
	aad, err := field.aad(r.state.StoreID, keyID)
	if err != nil {
		return "", err
	}
	body, err := base64.RawStdEncoding.Strict().DecodeString(payload)
	if err != nil || strings.ContainsAny(payload, "\r\n") {
		return "", errStorageField
	}
	plain, err := aead.Open(nil, nil, body, aad)
	if err != nil {
		return "", errStorageField
	}
	return string(plain), nil
}

func (v StorageValue) envelope() (string, string, error) {
	rest, ok := strings.CutPrefix(v.Value, "enc:v1:")
	keyID, payload, found := strings.Cut(rest, ":")
	if v.Version != StorageEncryptionVersion || !ok || !found || len(keyID) != 32 || payload == "" {
		return "", "", errStorageField
	}
	return keyID, payload, nil
}

// Encrypt creates a detached value. P0 never writes it to a business field.
func (s *StorageEncryption) Encrypt(field StorageField, plaintext string) (StorageValue, error) {
	ring := s.snapshot()
	if ring == nil {
		return StorageValue{}, errStorageMetadata
	}
	return ring.seal(field, plaintext)
}

// Decrypt accepts legacy values byte-for-byte. A failed authentication or
// unknown version never falls back to treating the input as plaintext.
func (s *StorageEncryption) Decrypt(ctx context.Context, field StorageField, value StorageValue) (string, error) {
	if value.Version == 0 {
		return value.Value, nil
	}
	keyID, payload, err := value.envelope()
	if err != nil {
		return "", err
	}
	ring := s.snapshot()
	if ring == nil || ring.keys[keyID] == nil {
		// A newer writer may have committed before the next sync tick.
		if err := s.Reload(ctx); err != nil {
			return "", err
		}
		ring = s.snapshot()
	}
	return ring.open(field, keyID, payload)
}

// StorageMigration is an explicit opt-in by a future field owner. P0 has no
// business adapters. Page must use increasing IDs. Replace must compare the
// original version and value before writing and return false on a conflict.
// A rollback export runs against an offline copy, never the live database.
type StorageMigration interface {
	Page(tx *gorm.DB, after int64, limit int) ([]StorageRecord, error)
	Replace(tx *gorm.DB, before StorageRecord, after StorageValue) (bool, error)
}

type StorageRecord struct {
	ID int64
	StorageValue
}

// ConvertBatch returns a resumable cursor only after the entire page commits.
// Replaying a committed page authenticates and skips already converted rows.
func (s *StorageEncryption) ConvertBatch(ctx context.Context, adapter StorageMigration, purpose string, target int, after int64, limit int) (int64, error) {
	if limit <= 0 || purpose == "" || (target != 0 && target != StorageEncryptionVersion) {
		return after, errStorageField
	}
	previous := s.snapshot()
	if previous == nil {
		return after, errStorageMetadata
	}
	cursor := after
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		ring, err := s.readRing(tx)
		if err != nil {
			return err
		}
		if !ring.includes(previous) {
			return errStorageChanged
		}
		records, err := adapter.Page(tx, after, limit)
		if err != nil {
			return err
		}
		if len(records) > limit {
			return errStorageField
		}
		for _, row := range records {
			if row.ID <= cursor {
				return errStorageField
			}
			cursor = row.ID
			field := StorageField{Purpose: purpose, RecordID: strconv.FormatInt(row.ID, 10)}
			out := StorageValue{Value: row.Value}
			if row.Version != 0 {
				keyID, payload, err := row.envelope()
				if err != nil {
					return err
				}
				out.Value, err = ring.open(field, keyID, payload)
				if err != nil {
					return err
				}
			}
			if row.Version == target {
				continue
			}
			if target == StorageEncryptionVersion {
				out, err = ring.seal(field, row.Value)
				if err != nil {
					return err
				}
			}
			updated, err := adapter.Replace(tx, row, out)
			if err != nil {
				return err
			}
			if !updated {
				return errStorageChanged
			}
		}
		return nil
	})
	if err != nil {
		return after, err
	}
	return cursor, nil
}
