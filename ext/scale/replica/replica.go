package replica

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Init opens the configured read-replica pool (PostgreSQL with PgBouncer
// PreferSimpleProtocol=true, or MySQL) and attaches it to model.ReadDB.
// Returns a shutdown closer.
func Init(dsns []string) (func(context.Context) error, error) {
	if len(dsns) == 0 {
		return nil, nil
	}
	dsn := strings.TrimSpace(dsns[0])
	if dsn == "" {
		return nil, nil
	}

	var (
		db  *gorm.DB
		err error
	)
	gormCfg := &gorm.Config{
		PrepareStmt: false,
		Logger:      logger.Default.LogMode(logger.Silent),
	}

	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		db, err = gorm.Open(postgres.New(postgres.Config{
			DSN:                  dsn,
			PreferSimpleProtocol: true,
		}), gormCfg)
	} else {
		if !strings.Contains(dsn, "parseTime") {
			if strings.Contains(dsn, "?") {
				dsn += "&parseTime=true"
			} else {
				dsn += "?parseTime=true"
			}
		}
		db, err = gorm.Open(mysql.Open(dsn), gormCfg)
	}
	if err != nil {
		return nil, fmt.Errorf("open read replica: %w", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("unwrap read replica sql.DB: %w", err)
	}
	sqlDB.SetMaxIdleConns(common.GetEnvOrDefault("SQL_REPLICA_MAX_IDLE_CONNS", 20))
	sqlDB.SetMaxOpenConns(common.GetEnvOrDefault("SQL_REPLICA_MAX_OPEN_CONNS", 50))
	sqlDB.SetConnMaxLifetime(time.Second * time.Duration(common.GetEnvOrDefault("SQL_MAX_LIFETIME", 60)))

	pingCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(pingCtx); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("ping read replica: %w", err)
	}

	model.ReadDB = db
	common.SysLog(common.LogText("read replica pool initialized"))

	return func(context.Context) error {
		model.ReadDB = nil
		return sqlDB.Close()
	}, nil
}
