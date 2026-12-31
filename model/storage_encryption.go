package model

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"slices"
	"strconv"
	"sync"

	"github.com/QuantumNous/new-api/common"

	josecipher "github.com/go-jose/go-jose/v4/cipher"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

const (
	StorageEncryptionVersion = 1
	storagePrepared          = "prepared"
	storageDatabase          = "database"
	storageKeyFile           = "aes-kw"
)

var (
	errStorageMetadata = errors.New("incomplete or unsupported storage encryption metadata")
	errStorageKey      = errors.New("storage key verification failed, check database backup and DATA_ENCRYPTION_KEY_FILE")
	errStorageChanged  = errors.New("storage encryption state changed, reload before retrying")
)

// Only the prepared phase is understood. It never authorizes a change to
// business data. The generation is both the active key number and the count
// of keys that a complete backup must contain.
type encryptionState struct {
	ID         int    `gorm:"primaryKey;autoIncrement:false"`
	StoreID    string `gorm:"size:32;not null"`
	Version    int    `gorm:"not null"`
	Phase      string `gorm:"size:32;not null"`
	Protection string `gorm:"size:32;not null"`
	Generation int64  `gorm:"not null"`
}

func (encryptionState) TableName() string { return "encryption_state" }

type encryptionKey struct {
	Generation int64  `gorm:"primaryKey;autoIncrement:false"`
	KeyID      string `gorm:"size:32;not null;uniqueIndex"`
	Material   string `gorm:"size:128;not null" json:"-"`
	CheckValue string `gorm:"size:128;not null" json:"-"`
	CreatedAt  int64
}

// StorageEncryption keeps an immutable snapshot per node. No registry
// heartbeat, environment variable or key rotation turns on encrypted writes.
type StorageEncryption struct {
	db   *gorm.DB
	kek  cipher.Block
	mu   sync.RWMutex
	ring *storageKeyring
}

type storageKeyring struct {
	state  encryptionState
	active string
	keys   map[string]cipher.AEAD
}

// OpenStorageEncryption runs after the startup sync watermark is read.
// A new follower can join a pre-upgrade master without creating tables or keys.
func OpenStorageEncryption(db *gorm.DB, master bool, keyFile string) (*StorageEncryption, error) {
	// Even debug SQL traces must never contain key material.
	s := &StorageEncryption{db: db.Session(&gorm.Session{Logger: logger.Discard})}
	if keyFile != "" {
		data, err := os.ReadFile(keyFile)
		if err != nil {
			return nil, errors.New("cannot read DATA_ENCRYPTION_KEY_FILE")
		}
		defer clear(data)
		var key [32]byte
		defer clear(key[:])
		data = bytes.TrimSpace(data)
		if len(data) != hex.EncodedLen(len(key)) {
			return nil, errors.New("DATA_ENCRYPTION_KEY_FILE must contain a 32-byte hex key")
		}
		if _, err := hex.Decode(key[:], data); err != nil {
			return nil, errors.New("DATA_ENCRYPTION_KEY_FILE must contain a 32-byte hex key")
		}
		s.kek, err = aes.NewCipher(key[:])
		if err != nil {
			return nil, err
		}
	}
	ready, err := s.prepare(master)
	if err != nil {
		return nil, err
	}
	if !ready {
		return s, nil
	}
	if err := s.Reload(context.Background()); err != nil {
		return nil, err
	}
	return s, nil
}

// prepare creates missing tables only. AutoMigrate could otherwise alter a
// newer format before this binary has had a chance to reject it.
func (s *StorageEncryption) prepare(master bool) (bool, error) {
	m := s.db.Migrator()
	tables, err := m.GetTables()
	if err != nil {
		return false, err
	}
	hasState := slices.Contains(tables, "encryption_state")
	hasKeys := slices.Contains(tables, "encryption_keys")
	if master {
		// Another master can create either table between inspection and DDL.
		if !hasState {
			if err := m.CreateTable(&encryptionState{}); err != nil && !m.HasTable(&encryptionState{}) {
				return false, err
			}
		}
		if !hasKeys {
			if err := m.CreateTable(&encryptionKey{}); err != nil && !m.HasTable(&encryptionKey{}) {
				return false, err
			}
		}
	}
	var count int64
	if master || hasState {
		if err := s.db.Model(&encryptionState{}).Count(&count).Error; err != nil {
			return false, err
		}
		if count != 0 {
			return true, nil
		}
	}
	if master {
		return true, s.initialize()
	}
	// A follower may arrive between the master's DDL statements and
	// its first commit. Wait for sync only if no prior key is evident.
	return storageKeyHistory(s.db, hasKeys)
}

// The latest sync task survives ordinary task cleanup, so a restore that
// omitted both internal tables can still be distinguished from a new install.
func storageKeyHistory(db *gorm.DB, hasKeys bool) (bool, error) {
	var count int64
	if hasKeys {
		if err := db.Model(&encryptionKey{}).Count(&count).Error; err != nil {
			return false, err
		}
		if count != 0 {
			return true, nil
		}
	}
	err := db.Model(&SystemTask{}).Where("type = ?", SyncTaskType(SyncTopicStorageEncryption)).Count(&count).Error
	return count != 0, err
}

func (s *StorageEncryption) protection() string {
	if s.kek != nil {
		return storageKeyFile
	}
	return storageDatabase
}

func (s *StorageEncryption) initialize() error {
	initial := encryptionState{
		ID: 1, StoreID: common.GetUUID(), Version: StorageEncryptionVersion,
		Phase: storagePrepared, Protection: s.protection(), Generation: 1,
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		// Make the first statement a write so SQLite never has to upgrade
		// a read transaction. MySQL's affected row count depends on the DSN.
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&initial).Error; err != nil {
			return err
		}
		var winner encryptionState
		if err := tx.Take(&winner, 1).Error; err != nil {
			return err
		}
		if winner.StoreID != initial.StoreID {
			return nil
		}
		exists, err := storageKeyHistory(tx, true)
		if err != nil {
			return err
		}
		if exists {
			return errStorageMetadata
		}
		return s.insertKey(tx, initial)
	})
}

// The authenticated empty message detects a wrong database, swapped keys
// and damaged material even before there is any encrypted business data.
func (k encryptionKey) checkAAD(state encryptionState) []byte {
	return []byte("new-api/key/v1/" + state.StoreID + "/" + state.Protection + "/" +
		strconv.FormatInt(k.Generation, 10) + "/" + k.KeyID)
}

func storageAEAD(raw []byte) (cipher.AEAD, error) {
	if len(raw) != 32 {
		return nil, errStorageKey
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (s *StorageEncryption) insertKey(tx *gorm.DB, state encryptionState) error {
	raw := make([]byte, 32)
	defer clear(raw)
	rand.Read(raw)
	aead, err := storageAEAD(raw)
	if err != nil {
		return err
	}
	if s.kek != nil {
		raw, err = josecipher.KeyWrap(s.kek, raw)
		if err != nil {
			return errStorageKey
		}
	}
	k := encryptionKey{Generation: state.Generation, KeyID: common.GetUUID(), Material: base64.StdEncoding.EncodeToString(raw)}
	k.CheckValue = base64.StdEncoding.EncodeToString(aead.Seal(nil, nil, nil, k.checkAAD(state)))
	if err := tx.Create(&k).Error; err != nil {
		return errors.New("failed to persist storage encryption key")
	}
	return bumpSyncTopic(tx, SyncTopicStorageEncryption)
}

func (s *StorageEncryption) openKey(k encryptionKey, state encryptionState) (cipher.AEAD, error) {
	raw, err := base64.StdEncoding.DecodeString(k.Material)
	if err != nil {
		return nil, errStorageKey
	}
	if s.kek != nil {
		raw, err = josecipher.KeyUnwrap(s.kek, raw)
		if err != nil {
			return nil, errStorageKey
		}
	}
	defer clear(raw)
	aead, err := storageAEAD(raw)
	if err != nil {
		return nil, err
	}
	check, err := base64.StdEncoding.DecodeString(k.CheckValue)
	if err != nil || len(check) != aead.Overhead() {
		return nil, errStorageKey
	}
	if _, err := aead.Open(nil, nil, check, k.checkAAD(state)); err != nil {
		return nil, errStorageKey
	}
	return aead, nil
}

func (s *StorageEncryption) readRing(db *gorm.DB) (*storageKeyring, error) {
	// Read the generation and the actual key count in one statement so
	// an incomplete backup cannot select an older key as the active one.
	var states []struct {
		State    encryptionState `gorm:"embedded"`
		KeyCount int64
	}
	count := db.Model(&encryptionKey{}).Select("COUNT(*)")
	if err := db.Model(&encryptionState{}).Select("*, (?) AS key_count", count).Limit(2).Find(&states).Error; err != nil {
		return nil, err
	}
	if len(states) != 1 || states[0].State.Generation != states[0].KeyCount {
		return nil, errStorageMetadata
	}
	state := states[0].State
	if state.ID != 1 || len(state.StoreID) != 32 || state.Version != StorageEncryptionVersion ||
		state.Phase != storagePrepared || state.Generation < 1 {
		return nil, errStorageMetadata
	}
	if state.Protection != s.protection() {
		return nil, errStorageKey
	}
	// Keys are append-only. A rotation committed between the two reads
	// belongs to the next snapshot.
	var keys []encryptionKey
	if err := db.Where("generation <= ?", state.Generation).Order("generation").Find(&keys).Error; err != nil {
		return nil, errStorageMetadata
	}
	if int64(len(keys)) != state.Generation {
		return nil, errStorageMetadata
	}
	ring := &storageKeyring{state: state, keys: make(map[string]cipher.AEAD, len(keys))}
	for i, k := range keys {
		if k.Generation != int64(i+1) || len(k.KeyID) != 32 || ring.keys[k.KeyID] != nil {
			return nil, errStorageMetadata
		}
		aead, err := s.openKey(k, state)
		if err != nil {
			return nil, err
		}
		ring.keys[k.KeyID] = aead
		ring.active = k.KeyID
	}
	return ring, nil
}

func (r *storageKeyring) includes(previous *storageKeyring) bool {
	return previous == nil || (r.state.StoreID == previous.state.StoreID &&
		r.state.Generation >= previous.state.Generation && r.keys[previous.active] != nil)
}

func (s *StorageEncryption) Reload(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ring, err := s.readRing(s.db.WithContext(ctx))
	if err != nil {
		return err
	}
	if !ring.includes(s.ring) {
		return errStorageChanged
	}
	s.ring = ring
	return nil
}

func (s *StorageEncryption) snapshot() *storageKeyring {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ring
}

// Generation returns zero while waiting for a legacy master to upgrade.
func (s *StorageEncryption) Generation() int64 {
	if ring := s.snapshot(); ring != nil {
		return ring.state.Generation
	}
	return 0
}

// Rotate appends a DEK and publishes its sync task in one transaction.
// Callers must supply the generation they observed, even when retrying.
func (s *StorageEncryption) Rotate(ctx context.Context, generation int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ring := s.ring
	if ring == nil || ring.state.Generation != generation {
		return errStorageChanged
	}
	var rotated *storageKeyring
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		next := ring.state
		next.Generation++
		result := tx.Model(&encryptionState{}).Where(&ring.state).UpdateColumn("generation", next.Generation)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errStorageChanged
		}
		if err := s.insertKey(tx, next); err != nil {
			return err
		}
		// Verify all retained keys before committing. A failed rotation
		// must not advance either the generation or its sync watermark.
		var err error
		rotated, err = s.readRing(tx)
		if err != nil {
			return err
		}
		if !rotated.includes(ring) {
			return errStorageChanged
		}
		return nil
	})
	if err == nil {
		s.ring = rotated
	}
	return err
}
