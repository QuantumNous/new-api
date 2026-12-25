package model

import (
	"context"
	"database/sql"
	"os"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"gorm.io/driver/clickhouse"
	"gorm.io/gorm"
)

var databaseErrorMessage = common.NewMessage("Database error, please contact the administrator")

// A database error can reach clients through a JSON message, a formatted
// error, or a persisted task failure. Keep its printable text safe at source.
type databaseError struct {
	cause error
}

func (e *databaseError) Error() string { return databaseErrorMessage.Error() }

func (e *databaseError) Unwrap() []error {
	return []error{databaseErrorMessage, e.cause}
}

func protectDatabaseError(err error) error {
	switch err {
	case nil, gorm.ErrRecordNotFound, gorm.ErrInvalidTransaction, sql.ErrNoRows, context.Canceled, context.DeadlineExceeded:
		// These fixed sentinels also control lookups and GORM transactions.
		return err
	}
	if _, ok := err.(*databaseError); ok {
		return err
	}
	return &databaseError{cause: err}
}

// Errors returned directly by database/sql bypass both GORM translation and
// its query logger (for example, a connection lost while iterating rows).
func reportDirectDatabaseError(db *gorm.DB, err error) error {
	db.Logger.Error(db.Statement.Context, "%v", err)
	return protectDatabaseError(err)
}

// Embed the concrete dialects so GORM retains their optional interfaces,
// including savepoints, initialization options and the custom migrators.
type sqliteDialector struct{ sqlite.Dialector }
type clickHouseDialector struct{ *clickhouse.Dialector }

func (sqliteDialector) Translate(err error) error            { return protectDatabaseError(err) }
func (clickHouseDialector) Translate(err error) error        { return protectDatabaseError(err) }
func (mysqlMigrationDialector) Translate(err error) error    { return protectDatabaseError(err) }
func (postgresMigrationDialector) Translate(err error) error { return protectDatabaseError(err) }

func openDatabase(dialect gorm.Dialector, prepareStmt bool) (*gorm.DB, error) {
	db, err := gorm.Open(dialect, &gorm.Config{
		PrepareStmt:    prepareStmt,
		TranslateError: true,
		Logger:         newGormLogger(os.Stdout),
	})
	if err != nil {
		return db, err
	}
	// GORM's Rows (also used by Scan) assigns the query error directly,
	// bypassing the dialect's error translator.
	err = db.Callback().Row().After("gorm:row").Register("new-api:protect_row_error", func(tx *gorm.DB) {
		tx.Error = protectDatabaseError(tx.Error)
	})
	return db, err
}
