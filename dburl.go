package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
)

const (
	driverMySQL  = "mysql"
	driverPGX    = "pgx"
	driverSQLite = "sqlite"
)

type dbConfig struct {
	Driver string
	DSN    string
}

// resolveDB reads PLANNER_DB (a URL whose scheme selects the backend:
// mysql://, postgres:// or sqlite://) or PLANNER_DSN (driver format).
func resolveDB() (dbConfig, error) {
	if raw := strings.TrimSpace(os.Getenv("PLANNER_DB")); raw != "" {
		return parseDBURL(raw)
	}
	if dsn := strings.TrimSpace(os.Getenv("PLANNER_DSN")); dsn != "" {
		return configFromDSN(dsn), nil
	}
	return dbConfig{}, errors.New("PLANNER_DB is required")
}

func parseDBURL(raw string) (dbConfig, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return dbConfig{}, fmt.Errorf("parse PLANNER_DB: %w", err)
	}
	switch strings.ToLower(u.Scheme) {
	case "mysql", "mariadb":
		dsn, err := mysqlURLToDSN(raw)
		if err != nil {
			return dbConfig{}, err
		}
		return dbConfig{Driver: driverMySQL, DSN: dsn}, nil
	case "postgres", "postgresql":
		if u.Host == "" {
			return dbConfig{}, errors.New("PLANNER_DB: missing host")
		}
		if strings.TrimPrefix(u.Path, "/") == "" {
			return dbConfig{}, errors.New("PLANNER_DB: missing database name")
		}
		return dbConfig{Driver: driverPGX, DSN: raw}, nil
	case "sqlite", "sqlite3", "file":
		dsn, err := sqliteURLToDSN(raw)
		if err != nil {
			return dbConfig{}, err
		}
		return dbConfig{Driver: driverSQLite, DSN: dsn}, nil
	default:
		return dbConfig{}, fmt.Errorf("PLANNER_DB: unsupported scheme %q", u.Scheme)
	}
}

func configFromDSN(dsn string) dbConfig {
	driver := detectDriver(dsn)
	if driver != driverSQLite {
		return dbConfig{Driver: driver, DSN: dsn}
	}
	raw := dsn
	low := strings.ToLower(dsn)
	if !strings.HasPrefix(low, "sqlite:") && !strings.HasPrefix(low, "sqlite3:") && !strings.HasPrefix(low, "file:") {
		raw = "sqlite://" + dsn
	}
	if norm, err := sqliteURLToDSN(raw); err == nil {
		dsn = norm
	}
	return dbConfig{Driver: driver, DSN: dsn}
}

func detectDriver(dsn string) string {
	low := strings.ToLower(dsn)
	switch {
	case strings.HasPrefix(low, "postgres://"), strings.HasPrefix(low, "postgresql://"):
		return driverPGX
	case strings.HasPrefix(low, "sqlite:"), strings.HasPrefix(low, "file:"),
		strings.HasSuffix(low, ".db"), strings.HasSuffix(low, ".sqlite"), strings.HasSuffix(low, ".sqlite3"):
		return driverSQLite
	default:
		return driverMySQL
	}
}

func mysqlURLToDSN(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("parse PLANNER_DB: %w", err)
	}
	if u.Scheme != "mysql" && u.Scheme != "mariadb" {
		return "", fmt.Errorf("PLANNER_DB: unsupported scheme %q", u.Scheme)
	}
	if u.Host == "" {
		return "", errors.New("PLANNER_DB: missing host")
	}
	db := strings.TrimPrefix(u.Path, "/")
	if db == "" || strings.Contains(db, "/") {
		return "", errors.New("PLANNER_DB: missing database name")
	}
	host := u.Host
	if !strings.Contains(host, ":") {
		host += ":3306"
	}
	user := ""
	pass := ""
	if u.User != nil {
		user = u.User.Username()
		pass, _ = u.User.Password()
	}
	q := u.Query()
	if q.Get("parseTime") == "" {
		q.Set("parseTime", "true")
	}
	if q.Get("charset") == "" {
		q.Set("charset", "utf8mb4")
	}
	if q.Get("loc") == "" {
		q.Set("loc", "UTC")
	}
	auth := user
	if pass != "" {
		auth += ":" + pass
	}
	return fmt.Sprintf("%s@tcp(%s)/%s?%s", auth, host, db, q.Encode()), nil
}

func sqliteURLToDSN(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("parse PLANNER_DB: %w", err)
	}
	switch strings.ToLower(u.Scheme) {
	case "sqlite", "sqlite3", "file":
	default:
		return "", fmt.Errorf("PLANNER_DB: unsupported scheme %q", u.Scheme)
	}
	path := u.Path
	switch {
	case u.Opaque != "":
		path = u.Opaque
	case u.Host != "":
		path = u.Host + u.Path
	}
	if path == "" {
		return "", errors.New("PLANNER_DB: missing database path")
	}
	q := u.Query()
	if path == ":memory:" {
		if q.Get("mode") == "" {
			q.Set("mode", "memory")
		}
		if q.Get("cache") == "" {
			q.Set("cache", "shared")
		}
		return "file::memory:?" + q.Encode(), nil
	}
	if q.Get("_txlock") == "" {
		q.Set("_txlock", "immediate")
	}
	if len(q["_pragma"]) == 0 {
		q["_pragma"] = []string{"busy_timeout(5000)", "journal_mode(WAL)", "foreign_keys(1)"}
	}
	prefix := "file:"
	if strings.HasPrefix(path, "/") {
		prefix = "file://"
	}
	return prefix + path + "?" + q.Encode(), nil
}
