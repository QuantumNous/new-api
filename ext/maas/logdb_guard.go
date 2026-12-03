package maas

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"strings"

	mysqldriver "github.com/go-sql-driver/mysql"
)

// ErrLogDBSameTarget is returned when LOG_SQL_DSN explicitly points to the same database target as SQL_DSN.
var ErrLogDBSameTarget = errors.New("LOG_SQL_DSN points to the same database target as SQL_DSN; clear LOG_SQL_DSN to share the primary database")

type normalizedDBTarget struct {
	Engine   string // "sqlite", "postgres", "mysql", "clickhouse"
	Host     string
	Port     string
	Database string
	Schema   string
}

func (t normalizedDBTarget) String() string {
	if t.Engine == "sqlite" {
		return t.Database
	}
	if t.Schema != "" {
		return fmt.Sprintf("%s:%s/%s?schema=%s", t.Host, t.Port, t.Database, t.Schema)
	}
	return fmt.Sprintf("%s:%s/%s", t.Host, t.Port, t.Database)
}

// ValidateLogDBTarget verifies before any LogDB DDL that an explicit LOG_SQL_DSN does not point
// to the same target database/schema as SQL_DSN. Compatible with PostgreSQL >= 9.6, MySQL >= 5.7.8,
// and SQLite without relying on PG 10+ pg_control_system().
//
// When logDSN is empty, the host uses its shared primary DB path and nil is returned.
func ValidateLogDBTarget(mainDSN, logDSN, sqlitePath string) error {
	trimmedLog := strings.TrimSpace(logDSN)
	if trimmedLog == "" {
		return nil
	}

	mainTarget, err := parseDBTarget(strings.TrimSpace(mainDSN), sqlitePath, true)
	if err != nil {
		return fmt.Errorf("parse primary SQL_DSN target: %w", err)
	}
	logTarget, err := parseDBTarget(trimmedLog, sqlitePath, false)
	if err != nil {
		return fmt.Errorf("parse LOG_SQL_DSN target: %w", err)
	}

	if mainTarget.Engine != logTarget.Engine {
		return nil
	}
	if mainTarget == logTarget {
		return fmt.Errorf("%w (engine=%s, target=%s)", ErrLogDBSameTarget, mainTarget.Engine, mainTarget.String())
	}
	return nil
}

func parseDBTarget(dsn, sqlitePath string, isMain bool) (normalizedDBTarget, error) {
	if dsn == "" {
		if isMain {
			return normalizeSQLiteTarget(sqlitePath)
		}
		return normalizedDBTarget{}, errors.New("empty DSN")
	}

	if isClickHouseTargetDSN(dsn) {
		return normalizedDBTarget{Engine: "clickhouse", Database: dsn}, nil
	}

	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		return parsePostgresURLTarget(dsn)
	}
	if isPostgresKeywordDSN(dsn) {
		return parsePostgresKeywordTarget(dsn)
	}

	if isSQLiteTargetDSN(dsn) {
		path := extractSQLitePath(dsn, sqlitePath)
		return normalizeSQLiteTarget(path)
	}

	if strings.HasPrefix(dsn, "mysql://") {
		return parseMySQLURLTarget(dsn)
	}

	return parseMySQLDriverTarget(dsn)
}

func isClickHouseTargetDSN(dsn string) bool {
	return strings.HasPrefix(dsn, "clickhouse://") ||
		strings.HasPrefix(dsn, "tcp://") ||
		strings.HasPrefix(dsn, "http://") ||
		strings.HasPrefix(dsn, "https://")
}

func isSQLiteTargetDSN(dsn string) bool {
	if strings.HasPrefix(dsn, "local") ||
		strings.HasPrefix(dsn, "sqlite://") ||
		strings.HasPrefix(dsn, "file:") ||
		dsn == ":memory:" {
		return true
	}
	if !strings.Contains(dsn, "@") && !strings.Contains(dsn, "://") {
		if strings.HasPrefix(dsn, "/") ||
			strings.HasPrefix(dsn, "./") ||
			strings.HasPrefix(dsn, "../") ||
			strings.HasSuffix(dsn, ".db") ||
			strings.HasSuffix(dsn, ".sqlite") ||
			strings.HasSuffix(dsn, ".sqlite3") {
			return true
		}
	}
	return false
}

func extractSQLitePath(dsn, defaultSQLitePath string) string {
	if strings.HasPrefix(dsn, "local") {
		return defaultSQLitePath
	}
	if rest, ok := strings.CutPrefix(dsn, "sqlite://"); ok {
		path, _, _ := strings.Cut(rest, "?")
		return path
	}
	if rest, ok := strings.CutPrefix(dsn, "file:"); ok {
		path, _, _ := strings.Cut(rest, "?")
		return path
	}
	path, _, _ := strings.Cut(dsn, "?")
	return path
}

func normalizeSQLiteTarget(path string) (normalizedDBTarget, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		trimmed = "one-api.db"
	}
	if trimmed == ":memory:" {
		return normalizedDBTarget{Engine: "sqlite", Database: ":memory:"}, nil
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return normalizedDBTarget{}, fmt.Errorf("resolve sqlite path %q: %w", trimmed, err)
	}
	cleaned := filepath.Clean(abs)
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		cleaned = resolved
	}
	return normalizedDBTarget{
		Engine:   "sqlite",
		Database: cleaned,
	}, nil
}

func parsePostgresURLTarget(dsn string) (normalizedDBTarget, error) {
	parsed, err := url.Parse(dsn)
	if err != nil {
		return normalizedDBTarget{}, err
	}
	host := normalizeHost(parsed.Hostname())
	port := parsed.Port()
	if port == "" {
		port = "5432"
	}
	dbName := strings.TrimPrefix(parsed.Path, "/")
	query := parsed.Query()
	schema := extractPostgresSchema(query.Get("search_path"), query.Get("options"))
	return normalizedDBTarget{
		Engine:   "postgres",
		Host:     host,
		Port:     port,
		Database: dbName,
		Schema:   schema,
	}, nil
}

func isPostgresKeywordDSN(dsn string) bool {
	if strings.Contains(dsn, "://") {
		return false
	}
	return strings.Contains(dsn, "dbname=") || strings.Contains(dsn, "host=")
}

func parsePostgresKeywordTarget(dsn string) (normalizedDBTarget, error) {
	kv := parseLibpqKeyValues(dsn)
	host := normalizeHost(kv["host"])
	port := kv["port"]
	if port == "" {
		port = "5432"
	}
	dbName := kv["dbname"]
	if dbName == "" {
		dbName = kv["database"]
	}
	schema := extractPostgresSchema(kv["search_path"], kv["options"])
	return normalizedDBTarget{
		Engine:   "postgres",
		Host:     host,
		Port:     port,
		Database: dbName,
		Schema:   schema,
	}, nil
}

func parseLibpqKeyValues(dsn string) map[string]string {
	result := make(map[string]string)
	i := 0
	n := len(dsn)
	for i < n {
		for i < n && (dsn[i] == ' ' || dsn[i] == '\t' || dsn[i] == '\n' || dsn[i] == '\r') {
			i++
		}
		if i >= n {
			break
		}
		keyStart := i
		for i < n && dsn[i] != '=' && dsn[i] != ' ' && dsn[i] != '\t' {
			i++
		}
		key := strings.ToLower(dsn[keyStart:i])
		for i < n && (dsn[i] == ' ' || dsn[i] == '\t') {
			i++
		}
		if i >= n || dsn[i] != '=' {
			break
		}
		i++ // skip '='
		for i < n && (dsn[i] == ' ' || dsn[i] == '\t') {
			i++
		}
		var val string
		if i < n && dsn[i] == '\'' {
			i++ // skip opening quote
			var b strings.Builder
			for i < n {
				if dsn[i] == '\\' && i+1 < n {
					i++
					b.WriteByte(dsn[i])
					i++
					continue
				}
				if dsn[i] == '\'' {
					i++
					break
				}
				b.WriteByte(dsn[i])
				i++
			}
			val = b.String()
		} else {
			valStart := i
			for i < n && dsn[i] != ' ' && dsn[i] != '\t' && dsn[i] != '\n' && dsn[i] != '\r' {
				i++
			}
			val = dsn[valStart:i]
		}
		if key != "" {
			result[key] = val
		}
	}
	return result
}

func extractPostgresSchema(searchPath, options string) string {
	raw := strings.TrimSpace(searchPath)
	if raw == "" && options != "" {
		// Handle options like "-c search_path=logs" or "--search_path=logs".
		for field := range strings.FieldsSeq(options) {
			if after, ok := strings.CutPrefix(field, "search_path="); ok {
				raw = after
				break
			}
			if after, ok := strings.CutPrefix(field, "--search_path="); ok {
				raw = after
				break
			}
		}
	}
	if raw == "" {
		return "public"
	}
	first, _, _ := strings.Cut(raw, ",")
	first = strings.TrimSpace(first)
	first = strings.Trim(first, `"'`)
	if first == "" {
		return "public"
	}
	return first
}

func parseMySQLURLTarget(dsn string) (normalizedDBTarget, error) {
	parsed, err := url.Parse(dsn)
	if err != nil {
		return normalizedDBTarget{}, err
	}
	host := normalizeHost(parsed.Hostname())
	port := parsed.Port()
	if port == "" {
		port = "3306"
	}
	dbName := strings.TrimPrefix(parsed.Path, "/")
	return normalizedDBTarget{
		Engine:   "mysql",
		Host:     host,
		Port:     port,
		Database: dbName,
	}, nil
}

func parseMySQLDriverTarget(dsn string) (normalizedDBTarget, error) {
	cfg, err := mysqldriver.ParseDSN(dsn)
	if err != nil {
		return normalizedDBTarget{}, err
	}
	host := "localhost"
	port := "3306"
	if cfg.Net == "unix" {
		host = cfg.Addr
		port = ""
	} else if cfg.Addr != "" {
		if h, p, splitErr := net.SplitHostPort(cfg.Addr); splitErr == nil {
			host = normalizeHost(h)
			if p != "" {
				port = p
			}
		} else {
			host = normalizeHost(cfg.Addr)
		}
	}
	return normalizedDBTarget{
		Engine:   "mysql",
		Host:     host,
		Port:     port,
		Database: cfg.DBName,
	}, nil
}

func normalizeHost(host string) string {
	h := strings.ToLower(strings.TrimSpace(host))
	h = strings.TrimPrefix(h, "[")
	h = strings.TrimSuffix(h, "]")
	switch h {
	case "", "127.0.0.1", "::1", "localhost":
		return "localhost"
	default:
		return h
	}
}
