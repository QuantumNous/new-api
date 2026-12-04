package maas

import (
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// lockForUpdate makes the next query emit SELECT ... FOR UPDATE so matched rows
// stay locked until the surrounding transaction ends.
//
// SQLite does not support FOR UPDATE syntax, so it is skipped when the active
// dialector is sqlite (or when tx/dialector is nil).
func lockForUpdate(tx *gorm.DB) *gorm.DB {
	if tx == nil || tx.Dialector == nil || tx.Dialector.Name() == "sqlite" {
		return tx
	}
	return tx.Clauses(clause.Locking{Strength: "UPDATE"})
}
