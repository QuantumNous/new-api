package maas

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"slices"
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
			path := extractSQLitePath(strings.TrimSpace(sqlitePath), "one-api.db")
			return normalizeSQLiteTarget(path)
		}
		return normalizedDBTarget{}, errors.New("empty DSN")
	}

	if isClickHouseTargetDSN(dsn) {
		return normalizedDBTarget{Engine: "clickhouse", Database: dsn}, nil
	}

	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		return parsePostgresURLTarget(dsn)
	}

	if strings.HasPrefix(dsn, "mysql://") {
		return parseMySQLURLTarget(dsn)
	}

	if strings.HasPrefix(dsn, "sqlite://") || strings.HasPrefix(dsn, "file://") {
		path := extractSQLitePath(dsn, sqlitePath)
		return normalizeSQLiteTarget(path)
	}

	if isExplicitMySQLDSN(dsn) {
		return parseMySQLDriverTarget(dsn)
	}

	if isPostgresKeywordDSN(dsn) {
		return parsePostgresKeywordTarget(dsn)
	}

	if isSQLiteTargetDSN(dsn) {
		path := extractSQLitePath(dsn, sqlitePath)
		return normalizeSQLiteTarget(path)
	}

	return parseMySQLDriverTarget(dsn)
}

func isExplicitMySQLDSN(dsn string) bool {
	if strings.Contains(dsn, "://") {
		return false
	}
	if strings.Contains(dsn, "@tcp(") || strings.Contains(dsn, "@unix(") {
		return true
	}
	if !strings.Contains(dsn, "@") {
		return false
	}
	if isPostgresKeywordDSN(dsn) {
		return false
	}
	_, err := mysqldriver.ParseDSN(dsn)
	return err == nil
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
		dsn = strings.TrimSpace(defaultSQLitePath)
		if dsn == "" || strings.HasPrefix(dsn, "local") {
			return "one-api.db"
		}
	}
	if strings.HasPrefix(dsn, "file://") || strings.HasPrefix(dsn, "sqlite://") {
		if parsed, err := url.Parse(dsn); err == nil {
			if parsed.Host == "" || strings.EqualFold(parsed.Host, "localhost") {
				if parsed.Path != "" {
					return parsed.Path
				}
			} else if parsed.Path != "" {
				return parsed.Host + parsed.Path
			}
		}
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
	cleaned := resolveSymlinksWithFallback(filepath.Clean(abs))
	return normalizedDBTarget{
		Engine:   "sqlite",
		Database: cleaned,
	}, nil
}

func resolveSymlinksWithFallback(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	var tail []string
	cur := path
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return path
		}
		tail = append(tail, filepath.Base(cur))
		if resolvedParent, err := filepath.EvalSymlinks(parent); err == nil {
			slices.Reverse(tail)
			parts := append([]string{resolvedParent}, tail...)
			return filepath.Join(parts...)
		}
		cur = parent
	}
}

func parsePostgresURLTarget(dsn string) (normalizedDBTarget, error) {
	parsed, err := url.Parse(dsn)
	if err != nil {
		return normalizedDBTarget{}, err
	}
	query := parsed.Query()
	rawHost := parsed.Hostname()
	if qHost := strings.TrimSpace(query.Get("host")); qHost != "" {
		rawHost = qHost
	}
	host := normalizePostgresHost(rawHost)
	port := parsed.Port()
	if qPort := strings.TrimSpace(query.Get("port")); qPort != "" {
		port = qPort
	}
	if port == "" {
		port = "5432"
	}
	dbName := strings.TrimPrefix(parsed.Path, "/")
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
	kv := parseLibpqKeyValues(dsn)
	_, hasHost := kv["host"]
	_, hasDBName := kv["dbname"]
	_, hasDatabase := kv["database"]
	return hasHost || hasDBName || hasDatabase
}

func parsePostgresKeywordTarget(dsn string) (normalizedDBTarget, error) {
	kv := parseLibpqKeyValues(dsn)
	host := normalizePostgresHost(kv["host"])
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

func normalizePostgresHost(host string) string {
	trimmed := strings.TrimSpace(host)
	if strings.HasPrefix(trimmed, "/") {
		return filepath.Clean(trimmed)
	}
	return normalizeHost(trimmed)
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
		// Handle options like "-c search_path=logs", "-csearch_path=logs", or "--search_path=logs".
		for field := range strings.FieldsSeq(options) {
			lower := strings.ToLower(field)
			for _, prefix := range []string{"-csearch_path=", "--search_path=", "search_path="} {
				if strings.HasPrefix(lower, prefix) {
					raw = field[len(prefix):]
					break
				}
			}
			if raw != "" {
				break
			}
		}
	}
	if raw == "" {
		return "public"
	}
	for item := range strings.SplitSeq(raw, ",") {
		part := strings.TrimSpace(item)
		if part == "" {
			continue
		}
		if len(part) >= 2 && part[0] == '"' && part[len(part)-1] == '"' {
			part = part[1 : len(part)-1]
		} else {
			part = strings.ToLower(strings.Trim(part, `'`))
		}
		part = strings.TrimSpace(part)
		if part == "" || strings.EqualFold(part, "$user") {
			continue
		}
		return part
	}
	return "public"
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
