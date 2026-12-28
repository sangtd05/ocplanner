package store

import (
	"net/url"
	"strings"
	"testing"
)

func TestMySQLURLToDSN(t *testing.T) {
	dsn, err := mysqlURLToDSN("mysql://ocrss:secret@ocrss-mysql-dev:3306/planner")
	if err != nil {
		t.Fatal(err)
	}
	wantPrefix := "ocrss:secret@tcp(ocrss-mysql-dev:3306)/planner?"
	if !strings.HasPrefix(dsn, wantPrefix) {
		t.Fatalf("dsn = %q, want prefix %q", dsn, wantPrefix)
	}
	q, err := url.ParseQuery(strings.SplitN(dsn, "?", 2)[1])
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"parseTime": "true", "charset": "utf8mb4", "loc": "UTC"} {
		if q.Get(k) != v {
			t.Fatalf("param %s = %q, want %q (dsn=%s)", k, q.Get(k), v, dsn)
		}
	}
	if dsn, err := mysqlURLToDSN("mysql://user@db/planner"); err != nil || !strings.HasPrefix(dsn, "user@tcp(db:3306)/planner?") {
		t.Fatalf("default port dsn = %q err=%v", dsn, err)
	}
	if _, err := mysqlURLToDSN("postgres://u:p@db/planner"); err == nil {
		t.Fatal("unsupported scheme must fail")
	}
	if _, err := mysqlURLToDSN("mysql://u:***@db/"); err == nil {
		t.Fatal("missing database must fail")
	}
}

func TestParseDBURLSchemes(t *testing.T) {
	cases := []struct {
		raw        string
		wantDriver string
		wantDSN    string
	}{
		{"mysql://u:p@db:3306/planner", driverMySQL, "u:p@tcp(db:3306)/planner?"},
		{"mariadb://u@db/planner", driverMySQL, "u@tcp(db:3306)/planner?"},
		{"postgres://u:p@db:5432/planner?sslmode=disable", driverPGX, "postgres://u:p@db:5432/planner?sslmode=disable"},
		{"postgresql://u@db/planner", driverPGX, "postgresql://u@db/planner"},
		{"sqlite:///var/lib/planner.db", driverSQLite, "file:///var/lib/planner.db?"},
		{"sqlite://./planner.db", driverSQLite, "file:./planner.db?"},
		{"sqlite:planner.db", driverSQLite, "file:planner.db?"},
		{"file:/var/lib/planner.db", driverSQLite, "file:///var/lib/planner.db?"},
	}
	for _, tc := range cases {
		cfg, err := ParseDBURL(tc.raw)
		if err != nil {
			t.Fatalf("%s: %v", tc.raw, err)
		}
		if cfg.Driver != tc.wantDriver {
			t.Fatalf("%s: driver = %q, want %q", tc.raw, cfg.Driver, tc.wantDriver)
		}
		if !strings.HasPrefix(cfg.DSN, tc.wantDSN) {
			t.Fatalf("%s: dsn = %q, want prefix %q", tc.raw, cfg.DSN, tc.wantDSN)
		}
	}
	if _, err := ParseDBURL("oracle://u@db/x"); err == nil {
		t.Fatal("unsupported scheme must fail")
	}
	if _, err := ParseDBURL("postgres://u@db/"); err == nil {
		t.Fatal("postgres without database must fail")
	}
	if _, err := ParseDBURL("sqlite://"); err == nil {
		t.Fatal("sqlite without path must fail")
	}
}

func TestSQLiteURLToDSN(t *testing.T) {
	dsn, err := sqliteURLToDSN("sqlite:///var/lib/planner.db")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(dsn, "file:///var/lib/planner.db?") {
		t.Fatalf("dsn = %q", dsn)
	}
	q, err := url.ParseQuery(strings.SplitN(dsn, "?", 2)[1])
	if err != nil {
		t.Fatal(err)
	}
	if q.Get("_txlock") != "immediate" {
		t.Fatalf("_txlock = %q", q.Get("_txlock"))
	}
	pragmas := strings.Join(q["_pragma"], ",")
	for _, want := range []string{"busy_timeout(5000)", "journal_mode(WAL)", "foreign_keys(1)"} {
		if !strings.Contains(pragmas, want) {
			t.Fatalf("missing pragma %s in %q", want, pragmas)
		}
	}
	dsn, err = sqliteURLToDSN("sqlite:///tmp/p.db?_pragma=journal_mode(MEMORY)&_txlock=deferred")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(dsn, "foreign_keys") || strings.Contains(dsn, "_txlock=immediate") {
		t.Fatalf("explicit query params must be kept: %s", dsn)
	}
	dsn, err = sqliteURLToDSN("sqlite://:memory:")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(dsn, "file::memory:?") || !strings.Contains(dsn, "mode=memory") {
		t.Fatalf("memory dsn = %q", dsn)
	}
}

func TestDetectDriver(t *testing.T) {
	cases := map[string]string{
		"postgres://u@h/db":               driverPGX,
		"postgresql://u@h/db":             driverPGX,
		"sqlite:///tmp/x.db":              driverSQLite,
		"file:/tmp/x.db":                  driverSQLite,
		"/var/lib/planner/planner.db":     driverSQLite,
		"root:root@tcp(127.0.0.1:3306)/p": driverMySQL,
		"root@unix(/run/mysql)/planner":   driverMySQL,
	}
	for dsn, want := range cases {
		if got := detectDriver(dsn); got != want {
			t.Fatalf("detectDriver(%q) = %q, want %q", dsn, got, want)
		}
	}
}

func TestConfigFromDSN(t *testing.T) {
	cfg := ConfigFromDSN("/var/lib/planner.db")
	if cfg.Driver != driverSQLite || !strings.HasPrefix(cfg.DSN, "file:///var/lib/planner.db?") || !strings.Contains(cfg.DSN, "foreign_keys") {
		t.Fatalf("plain sqlite path config = %+v", cfg)
	}
	cfg = ConfigFromDSN("file:/tmp/p.db")
	if cfg.Driver != driverSQLite || !strings.Contains(cfg.DSN, "_txlock=immediate") {
		t.Fatalf("file dsn config = %+v", cfg)
	}
	cfg = ConfigFromDSN("root@tcp(db:3306)/planner")
	if cfg.Driver != driverMySQL || cfg.DSN != "root@tcp(db:3306)/planner" {
		t.Fatalf("mysql dsn config = %+v", cfg)
	}
	cfg = ConfigFromDSN("postgres://u@db/planner")
	if cfg.Driver != driverPGX || cfg.DSN != "postgres://u@db/planner" {
		t.Fatalf("postgres dsn config = %+v", cfg)
	}
}

func TestRewriteSQL(t *testing.T) {
	q := "SELECT `user` FROM collections WHERE `user` = ? AND name = 'a?b' AND id = ?"
	if got := rewriteSQL(dialectMySQL, q); got != q {
		t.Fatalf("mysql rewrite changed query: %s", got)
	}
	wantPG := `SELECT "user" FROM collections WHERE "user" = $1 AND name = 'a?b' AND id = $2`
	if got := rewriteSQL(dialectPostgres, q); got != wantPG {
		t.Fatalf("postgres rewrite = %q, want %q", got, wantPG)
	}
	wantSQLite := `SELECT "user" FROM collections WHERE "user" = ? AND name = 'a?b' AND id = ?`
	if got := rewriteSQL(dialectSQLite, q); got != wantSQLite {
		t.Fatalf("sqlite rewrite = %q, want %q", got, wantSQLite)
	}
}
