package model

import (
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// The supplier pool tables. New API owns suppliers, pool_model_map and the
// supplier columns of channels; the gateway reads them straight from the
// database and writes key_stats. docs/vendor-pool-pg-contract.md is the
// contract between the two.

// InternalSupplierCode is the built-in supplier our own accounts belong to.
// Startup migration makes sure it exists and is marked internal. It is only
// the default owner of an admin upload; what a supplier may do is decided by
// Supplier.IsInternal, never by this code.
const InternalSupplierCode = "internal"

const (
	SupplierStatusEnabled  = 1
	SupplierStatusDisabled = 2
)

// Supplier is one key supplier (a 号商, or internal for our own accounts).
type Supplier struct {
	Id        int    `json:"id"`
	Code      string `json:"code" gorm:"type:varchar(64);not null;uniqueIndex"`
	Name      string `json:"name" gorm:"type:varchar(128);not null;default:''"`
	TargetTPM int64  `json:"target_tpm" gorm:"type:bigint;not null;default:0"`
	Status    int    `json:"status" gorm:"type:int;not null;default:1"`
	// IsInternal marks a supplier of our own accounts. Only its keys may
	// carry an egress proxy (channels.pool_egress), which the gateway then
	// requires; no vendor account can act for it. It is set when the
	// supplier is created and never changes.
	IsInternal bool `json:"is_internal" gorm:"not null;default:false"`
	// PoolEgress is the egress proxy list of an external supplier, set by
	// root only: the encrypted (enc:v1:) JSON array of at most
	// MaxSupplierEgress proxy URLs. The gateway pins each key of the supplier
	// to one of them by consistent hashing; empty means the keys leave
	// through the egress of the gateway's pool. It never leaves the server:
	// EgressCount and EgressHosts are all an admin sees.
	PoolEgress string `json:"-" gorm:"column:pool_egress;type:text;not null;default:''"`
	// EgressCount and EgressHosts describe PoolEgress in a response: how
	// many proxies, and the scheme, host and port of each. Not columns.
	EgressCount int      `json:"egress_count" gorm:"-"`
	EgressHosts []string `json:"egress_hosts" gorm:"-"`
	CreatedAt   int64    `json:"created_at" gorm:"type:bigint;autoCreateTime"`
	UpdatedAt   int64    `json:"updated_at" gorm:"type:bigint;autoUpdateTime"`
}

// MaxSupplierEgress is the most egress proxies one supplier may have.
const MaxSupplierEgress = 50

// PoolModelMap maps one of our model names to the upstream model of a cloud
// type in a region; region "*" is the fallback for every region the map does
// not name. A supplier key may only serve models that have an enabled row
// for its cloud type, in any region.
type PoolModelMap struct {
	Id            int    `json:"id"`
	Model         string `json:"model" gorm:"type:varchar(255);not null;uniqueIndex:idx_pool_model_map_model_cloud_region,priority:1"`
	CloudType     string `json:"cloud_type" gorm:"type:varchar(16);not null;uniqueIndex:idx_pool_model_map_model_cloud_region,priority:2"`
	Region        string `json:"region" gorm:"type:varchar(64);not null;default:'*';uniqueIndex:idx_pool_model_map_model_cloud_region,priority:3"`
	UpstreamModel string `json:"upstream_model" gorm:"type:varchar(255);not null"`
	Enabled       bool   `json:"enabled" gorm:"not null;default:true"`
	// OutputBurndown is how many tokens of a quota one output token uses up
	// (Bedrock counts output tokens of some models several times); the
	// gateway weighs output tokens by it. Default 1.
	OutputBurndown float64 `json:"output_burndown" gorm:"type:numeric(6,2);not null;default:1"`
}

// PoolModelMapAnyRegion is the region of a fallback mapping.
const PoolModelMapAnyRegion = "*"

// poolModelMapLegacyIndex is the (model, cloud_type) unique index the table
// had before the region column; migrateSupplierPool drops it.
const poolModelMapLegacyIndex = "idx_pool_model_map_model_cloud"

func (PoolModelMap) TableName() string {
	return "pool_model_map"
}

// ErrPoolRevUnsupported refuses supplier channels on a database without the
// pool_rev trigger (MySQL): the gateway could not see their changes.
var ErrPoolRevUnsupported = errors.New("supplier channels need PostgreSQL or SQLite")

// PoolRevSupported reports whether the main database maintains pool_rev.
func PoolRevSupported() bool {
	return common.UsingMainDatabase(common.DatabaseTypePostgreSQL) || common.UsingMainDatabase(common.DatabaseTypeSQLite)
}

// migrateSupplierPool runs after AutoMigrate: it installs the pool_rev
// trigger and the key fingerprint indexes, and makes sure the internal
// supplier exists.
func migrateSupplierPool(db *gorm.DB) error {
	if db.Migrator().HasIndex(&PoolModelMap{}, poolModelMapLegacyIndex) {
		if err := db.Migrator().DropIndex(&PoolModelMap{}, poolModelMapLegacyIndex); err != nil {
			return fmt.Errorf("drop %s: %w", poolModelMapLegacyIndex, err)
		}
	}
	if err := installPoolRevTrigger(db); err != nil {
		return fmt.Errorf("install pool_rev trigger: %w", err)
	}
	if err := installKeyFingerprintIndexes(db); err != nil {
		return fmt.Errorf("install key fingerprint indexes: %w", err)
	}
	return EnsureInternalSupplier(db)
}

// Partial unique indexes behind the first-come rule of supplier keys
// (model/channel_vendor.go): among listed keys (pool_removed_at = 0), one
// fingerprint has at most one holder (pool_standby = false), and at most one
// key per supplier. They settle concurrent uploads the application checks
// cannot see.
const (
	keyFingerprintHolderIndex   = "uidx_channels_key_fingerprint_holder"
	keyFingerprintSupplierIndex = "uidx_channels_key_fingerprint_supplier"
)

func installKeyFingerprintIndexes(db *gorm.DB) error {
	if !PoolRevSupported() {
		return nil
	}
	for _, statement := range []string{
		`CREATE UNIQUE INDEX IF NOT EXISTS ` + keyFingerprintHolderIndex + ` ON channels (key_fingerprint)
			WHERE key_fingerprint <> '' AND pool_removed_at = 0 AND pool_standby = false`,
		`CREATE UNIQUE INDEX IF NOT EXISTS ` + keyFingerprintSupplierIndex + ` ON channels (supplier_id, key_fingerprint)
			WHERE key_fingerprint <> '' AND pool_removed_at = 0`,
	} {
		if err := db.Exec(statement).Error; err != nil {
			return err
		}
	}
	return nil
}

// supplierLimitColumnRenames are the declared limit columns renamed to the
// gateway's names on 12-01 (old name, new name).
var supplierLimitColumnRenames = [][2]string{
	{"rpm_limit", "declared_rpm"},
	{"tpm_start", "declared_tpm_start"},
}

// renameSupplierLimitColumns renames the old limit columns of channels before
// AutoMigrate runs, so the values carry over and a column grant follows the
// column. It is idempotent: nothing to do once the old column is gone. If
// both columns exist (a build without this step ran AutoMigrate), values of
// the old one fill the new one where it is still 0 and the old one is left
// in place.
func renameSupplierLimitColumns(db *gorm.DB) error {
	migrator := db.Migrator()
	if !migrator.HasTable(&Channel{}) {
		return nil
	}
	for _, rename := range supplierLimitColumnRenames {
		from, to := rename[0], rename[1]
		if !migrator.HasColumn(&Channel{}, from) {
			continue
		}
		if !migrator.HasColumn(&Channel{}, to) {
			if err := migrator.RenameColumn(&Channel{}, from, to); err != nil {
				return fmt.Errorf("rename channels.%s to %s: %w", from, to, err)
			}
			continue
		}
		if err := db.Exec(fmt.Sprintf("UPDATE channels SET %s = %s WHERE %s = 0 AND %s <> 0", to, from, to, from)).Error; err != nil {
			return fmt.Errorf("copy channels.%s into %s: %w", from, to, err)
		}
		common.SysLog(common.LogText("channels.%s is left beside %s; drop it once nothing reads it", from, to))
	}
	return nil
}

// installPoolRevTrigger makes the database stamp every insert and update of
// a supplier channel with the next pool_rev, whatever code path writes it,
// and keep a removed key disabled. On PostgreSQL the value comes from the
// pool_rev_seq sequence, so it increases across replicas.
func installPoolRevTrigger(db *gorm.DB) error {
	disabled := common.ChannelStatusManuallyDisabled
	switch {
	case common.UsingMainDatabase(common.DatabaseTypePostgreSQL):
		return db.Transaction(func(tx *gorm.DB) error {
			for _, statement := range []string{
				`CREATE SEQUENCE IF NOT EXISTS pool_rev_seq`,
				fmt.Sprintf(`CREATE OR REPLACE FUNCTION channels_pool_rev() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	IF NEW.supplier_id > 0 THEN
		NEW.pool_rev := nextval('pool_rev_seq');
		IF NEW.pool_removed_at > 0 THEN
			NEW.status := %d;
		END IF;
	END IF;
	RETURN NEW;
END
$$`, disabled),
				`DROP TRIGGER IF EXISTS channels_pool_rev ON channels`,
				`CREATE TRIGGER channels_pool_rev BEFORE INSERT OR UPDATE ON channels FOR EACH ROW EXECUTE FUNCTION channels_pool_rev()`,
			} {
				if err := tx.Exec(statement).Error; err != nil {
					return err
				}
			}
			return nil
		})
	case common.UsingMainDatabase(common.DatabaseTypeSQLite):
		// SQLite cannot assign NEW, so an AFTER trigger rewrites the row; with
		// recursive triggers off (the default) that update does not fire again.
		body := fmt.Sprintf(`FOR EACH ROW WHEN NEW.supplier_id > 0
BEGIN
	UPDATE channels SET pool_rev = (SELECT COALESCE(MAX(pool_rev), 0) + 1 FROM channels),
		status = CASE WHEN NEW.pool_removed_at > 0 THEN %d ELSE status END
	WHERE id = NEW.id;
END`, disabled)
		for _, statement := range []string{
			`DROP TRIGGER IF EXISTS channels_pool_rev_insert`,
			`CREATE TRIGGER channels_pool_rev_insert AFTER INSERT ON channels ` + body,
			`DROP TRIGGER IF EXISTS channels_pool_rev_update`,
			`CREATE TRIGGER channels_pool_rev_update AFTER UPDATE ON channels ` + body,
		} {
			if err := db.Exec(statement).Error; err != nil {
				return err
			}
		}
		return nil
	default:
		common.SysLog(common.LogText("supplier channels are disabled: pool_rev needs PostgreSQL or SQLite"))
		return nil
	}
}

// EnsureInternalSupplier creates the internal supplier if it is missing, and
// marks the one of a database older than suppliers.is_internal.
func EnsureInternalSupplier(db *gorm.DB) error {
	if err := db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "code"}}, DoNothing: true}).
		Create(&Supplier{Code: InternalSupplierCode, Name: "Internal", Status: SupplierStatusEnabled, IsInternal: true}).Error; err != nil {
		return err
	}
	return db.Model(&Supplier{}).Where("code = ? AND is_internal = ?", InternalSupplierCode, false).
		UpdateColumn("is_internal", true).Error
}

func GetSupplierByID(id int) (*Supplier, error) {
	var supplier Supplier
	if err := DB.First(&supplier, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return &supplier, nil
}

func GetInternalSupplier() (*Supplier, error) {
	var supplier Supplier
	if err := DB.First(&supplier, "code = ?", InternalSupplierCode).Error; err != nil {
		return nil, err
	}
	return &supplier, nil
}

func ListSuppliers() ([]Supplier, error) {
	suppliers := make([]Supplier, 0)
	err := DB.Order("id").Find(&suppliers).Error
	return suppliers, err
}

// GetUserSupplierID returns the supplier the user acts for; 0 means none.
func GetUserSupplierID(userID int) (int, error) {
	var supplierID int
	err := DB.Model(&User{}).Where("id = ?", userID).Select("supplier_id").Scan(&supplierID).Error
	return supplierID, err
}

// GetUserRole returns the role of the user.
func GetUserRole(userID int) (int, error) {
	var user User
	if err := DB.Select("id", "role").First(&user, "id = ?", userID).Error; err != nil {
		return 0, err
	}
	return user.Role, nil
}

// SetUserSupplierID binds a user to a supplier (0 unbinds).
func SetUserSupplierID(userID int, supplierID int) error {
	result := DB.Model(&User{}).Where("id = ?", userID).UpdateColumn("supplier_id", supplierID)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func ListPoolModelMaps() ([]PoolModelMap, error) {
	maps := make([]PoolModelMap, 0)
	err := DB.Order("model, cloud_type, region").Find(&maps).Error
	return maps, err
}

// EnabledPoolModels returns the model names that have an enabled mapping for
// a cloud type in any region, once each.
func EnabledPoolModels(cloudType string) ([]string, error) {
	models := make([]string, 0)
	err := DB.Model(&PoolModelMap{}).Where("cloud_type = ? AND enabled = ?", cloudType, true).
		Distinct("model").Order("model").Pluck("model", &models).Error
	return models, err
}

// MissingPoolModels returns the models that have no enabled mapping for the
// cloud type, in input order.
func MissingPoolModels(cloudType string, models []string) ([]string, error) {
	enabled, err := EnabledPoolModels(cloudType)
	if err != nil {
		return nil, err
	}
	known := make(map[string]bool, len(enabled))
	for _, name := range enabled {
		known[name] = true
	}
	missing := make([]string, 0)
	for _, name := range models {
		if !known[strings.TrimSpace(name)] {
			missing = append(missing, name)
		}
	}
	return missing, nil
}
