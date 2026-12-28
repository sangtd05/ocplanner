package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

var (
	ErrNotFound = errors.New("not found")
	ErrExists   = errors.New("already exists")
)

const KindCalendar = "calendar"
const KindAddressbook = "addressbook"

type dialect int

const (
	dialectMySQL dialect = iota
	dialectPostgres
	dialectSQLite
)

type Store struct {
	db      *sql.DB
	dialect dialect
}

func Open(ctx context.Context, cfg Config) (*Store, error) {
	var d dialect
	switch cfg.Driver {
	case driverMySQL, "mariadb":
		d = dialectMySQL
	case driverPGX, "postgres", "postgresql":
		d = dialectPostgres
	case driverSQLite:
		d = dialectSQLite
	default:
		return nil, fmt.Errorf("open store: unsupported driver %q", cfg.Driver)
	}
	db, err := sql.Open(cfg.Driver, cfg.DSN)
	if err != nil {
		return nil, err
	}
	if d == dialectSQLite {
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
	} else {
		db.SetMaxOpenConns(16)
		db.SetMaxIdleConns(4)
		db.SetConnMaxLifetime(5 * time.Minute)
	}
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, err
	}
	s := &Store{db: db, dialect: d}
	if err := s.initSchemaLocked(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

type queryer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type handle struct {
	q       queryer
	dialect dialect
}

func (h handle) exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return h.q.ExecContext(ctx, rewriteSQL(h.dialect, query), args...)
}

func (h handle) query(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return h.q.QueryContext(ctx, rewriteSQL(h.dialect, query), args...)
}

func (h handle) queryRow(ctx context.Context, query string, args ...any) *sql.Row {
	return h.q.QueryRowContext(ctx, rewriteSQL(h.dialect, query), args...)
}

func (s *Store) h() handle { return handle{q: s.db, dialect: s.dialect} }

func (s *Store) txh(tx *sql.Tx) handle { return handle{q: tx, dialect: s.dialect} }

// rewriteSQL adapts a query written with MySQL-style backtick identifiers and
// ? placeholders to the target dialect.
func rewriteSQL(d dialect, query string) string {
	if d == dialectMySQL {
		return query
	}
	query = strings.ReplaceAll(query, "`", `"`)
	if d == dialectPostgres {
		query = rebindPostgres(query)
	}
	return query
}

func rebindPostgres(query string) string {
	var b strings.Builder
	quoted := false
	n := 0
	for i := 0; i < len(query); i++ {
		c := query[i]
		if c == '\'' {
			quoted = !quoted
		}
		if c == '?' && !quoted {
			n++
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(n))
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

type schemaExec interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (s *Store) initSchemaLocked(ctx context.Context) error {
	switch s.dialect {
	case dialectPostgres:
		conn, err := s.db.Conn(ctx)
		if err != nil {
			return err
		}
		defer conn.Close()
		if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock(7457001)`); err != nil {
			return fmt.Errorf("schema lock: %w", err)
		}
		defer conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock(7457001)`)
		return s.initSchema(ctx, conn)
	case dialectMySQL:
		conn, err := s.db.Conn(ctx)
		if err != nil {
			return err
		}
		defer conn.Close()
		var locked sql.NullInt64
		if err := conn.QueryRowContext(ctx, `SELECT GET_LOCK('planner_schema_init', 60)`).Scan(&locked); err != nil {
			return fmt.Errorf("schema lock: %w", err)
		}
		if !locked.Valid || locked.Int64 != 1 {
			return fmt.Errorf("schema lock: timeout")
		}
		defer conn.ExecContext(context.Background(), `SELECT RELEASE_LOCK('planner_schema_init')`)
		return s.initSchema(ctx, conn)
	default:
		return s.initSchema(ctx, s.db)
	}
}

func (s *Store) initSchema(ctx context.Context, ex schemaExec) error {
	var stmts []string
	switch s.dialect {
	case dialectMySQL:
		stmts = []string{
			`CREATE TABLE IF NOT EXISTS collections (
				user VARCHAR(190) NOT NULL,
				kind VARCHAR(16) NOT NULL,
				id VARCHAR(100) NOT NULL,
				name VARCHAR(255) NOT NULL DEFAULT '',
				description TEXT NOT NULL,
				color VARCHAR(32) NOT NULL DEFAULT '',
				components VARCHAR(255) NOT NULL DEFAULT '',
				ctag BIGINT UNSIGNED NOT NULL DEFAULT 1,
				PRIMARY KEY (user, kind, id)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
			`CREATE TABLE IF NOT EXISTS objects (
				user VARCHAR(190) NOT NULL,
				kind VARCHAR(16) NOT NULL,
				collection_id VARCHAR(100) NOT NULL,
				resource VARCHAR(255) NOT NULL,
				uid VARCHAR(255) NOT NULL DEFAULT '',
				etag CHAR(64) NOT NULL,
				size BIGINT UNSIGNED NOT NULL,
				mod_time DATETIME(6) NOT NULL,
				seq BIGINT UNSIGNED NOT NULL DEFAULT 0,
				data LONGBLOB NOT NULL,
				PRIMARY KEY (user, kind, collection_id, resource),
				KEY idx_objects_uid (user, kind, collection_id, uid),
				CONSTRAINT fk_objects_collection FOREIGN KEY (user, kind, collection_id)
					REFERENCES collections (user, kind, id) ON DELETE CASCADE
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
			`CREATE TABLE IF NOT EXISTS tombstones (
				user VARCHAR(190) NOT NULL,
				kind VARCHAR(16) NOT NULL,
				collection_id VARCHAR(100) NOT NULL,
				resource VARCHAR(255) NOT NULL,
				seq BIGINT UNSIGNED NOT NULL,
				deleted_at DATETIME(6) NOT NULL,
				PRIMARY KEY (user, kind, collection_id, resource),
				CONSTRAINT fk_tombstones_collection FOREIGN KEY (user, kind, collection_id)
					REFERENCES collections (user, kind, id) ON DELETE CASCADE
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
			`CREATE TABLE IF NOT EXISTS dead_properties (
				user VARCHAR(190) NOT NULL,
				path VARCHAR(384) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
				ns VARCHAR(190) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
				name VARCHAR(190) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
				value LONGTEXT NOT NULL,
				PRIMARY KEY (user, path, ns, name)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		}
	case dialectPostgres:
		stmts = []string{
			`CREATE TABLE IF NOT EXISTS collections (
				"user" TEXT NOT NULL,
				kind TEXT NOT NULL,
				id TEXT NOT NULL,
				name TEXT NOT NULL DEFAULT '',
				description TEXT NOT NULL,
				color TEXT NOT NULL DEFAULT '',
				components TEXT NOT NULL DEFAULT '',
				ctag BIGINT NOT NULL DEFAULT 1,
				PRIMARY KEY ("user", kind, id)
			)`,
			`CREATE TABLE IF NOT EXISTS objects (
				"user" TEXT NOT NULL,
				kind TEXT NOT NULL,
				collection_id TEXT NOT NULL,
				resource TEXT NOT NULL,
				uid TEXT NOT NULL DEFAULT '',
				etag TEXT NOT NULL,
				size BIGINT NOT NULL,
				mod_time TIMESTAMPTZ NOT NULL,
				seq BIGINT NOT NULL DEFAULT 0,
				data BYTEA NOT NULL,
				PRIMARY KEY ("user", kind, collection_id, resource),
				CONSTRAINT fk_objects_collection FOREIGN KEY ("user", kind, collection_id)
					REFERENCES collections ("user", kind, id) ON DELETE CASCADE
			)`,
			`CREATE INDEX IF NOT EXISTS idx_objects_uid ON objects ("user", kind, collection_id, uid)`,
			`CREATE TABLE IF NOT EXISTS tombstones (
				"user" TEXT NOT NULL,
				kind TEXT NOT NULL,
				collection_id TEXT NOT NULL,
				resource TEXT NOT NULL,
				seq BIGINT NOT NULL,
				deleted_at TIMESTAMPTZ NOT NULL,
				PRIMARY KEY ("user", kind, collection_id, resource),
				CONSTRAINT fk_tombstones_collection FOREIGN KEY ("user", kind, collection_id)
					REFERENCES collections ("user", kind, id) ON DELETE CASCADE
			)`,
			`CREATE TABLE IF NOT EXISTS dead_properties (
				"user" TEXT NOT NULL,
				path TEXT NOT NULL,
				ns TEXT NOT NULL,
				name TEXT NOT NULL,
				value TEXT NOT NULL,
				PRIMARY KEY ("user", path, ns, name)
			)`,
		}
	case dialectSQLite:
		stmts = []string{
			`CREATE TABLE IF NOT EXISTS collections (
				"user" TEXT NOT NULL,
				kind TEXT NOT NULL,
				id TEXT NOT NULL,
				name TEXT NOT NULL DEFAULT '',
				description TEXT NOT NULL,
				color TEXT NOT NULL DEFAULT '',
				components TEXT NOT NULL DEFAULT '',
				ctag INTEGER NOT NULL DEFAULT 1,
				PRIMARY KEY ("user", kind, id)
			)`,
			`CREATE TABLE IF NOT EXISTS objects (
				"user" TEXT NOT NULL,
				kind TEXT NOT NULL,
				collection_id TEXT NOT NULL,
				resource TEXT NOT NULL,
				uid TEXT NOT NULL DEFAULT '',
				etag TEXT NOT NULL,
				size INTEGER NOT NULL,
				mod_time DATETIME NOT NULL,
				seq INTEGER NOT NULL DEFAULT 0,
				data BLOB NOT NULL,
				PRIMARY KEY ("user", kind, collection_id, resource),
				CONSTRAINT fk_objects_collection FOREIGN KEY ("user", kind, collection_id)
					REFERENCES collections ("user", kind, id) ON DELETE CASCADE
			)`,
			`CREATE INDEX IF NOT EXISTS idx_objects_uid ON objects ("user", kind, collection_id, uid)`,
			`CREATE TABLE IF NOT EXISTS tombstones (
				"user" TEXT NOT NULL,
				kind TEXT NOT NULL,
				collection_id TEXT NOT NULL,
				resource TEXT NOT NULL,
				seq INTEGER NOT NULL,
				deleted_at DATETIME NOT NULL,
				PRIMARY KEY ("user", kind, collection_id, resource),
				CONSTRAINT fk_tombstones_collection FOREIGN KEY ("user", kind, collection_id)
					REFERENCES collections ("user", kind, id) ON DELETE CASCADE
			)`,
			`CREATE TABLE IF NOT EXISTS dead_properties (
				"user" TEXT NOT NULL,
				path TEXT NOT NULL,
				ns TEXT NOT NULL,
				name TEXT NOT NULL,
				value TEXT NOT NULL,
				PRIMARY KEY ("user", path, ns, name)
			)`,
		}
	}
	for _, stmt := range stmts {
		if _, err := ex.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("init schema: %w", err)
		}
	}
	if err := s.migrateObjectsSeq(ctx, ex); err != nil {
		return err
	}
	return nil
}

func (s *Store) migrateObjectsSeq(ctx context.Context, ex schemaExec) error {
	switch s.dialect {
	case dialectMySQL:
		if _, err := ex.ExecContext(ctx,
			`ALTER TABLE objects ADD COLUMN seq BIGINT UNSIGNED NOT NULL DEFAULT 0`); err != nil &&
			!strings.Contains(err.Error(), "Duplicate column") {
			return fmt.Errorf("migrate objects.seq: %w", err)
		}
	case dialectPostgres:
		if _, err := ex.ExecContext(ctx,
			`ALTER TABLE objects ADD COLUMN IF NOT EXISTS seq BIGINT NOT NULL DEFAULT 0`); err != nil {
			return fmt.Errorf("migrate objects.seq: %w", err)
		}
	case dialectSQLite:
		var n int
		if err := ex.QueryRowContext(ctx,
			`SELECT count(*) FROM pragma_table_info('objects') WHERE name = 'seq'`).Scan(&n); err != nil {
			return fmt.Errorf("migrate objects.seq: %w", err)
		}
		if n == 0 {
			if _, err := ex.ExecContext(ctx,
				`ALTER TABLE objects ADD COLUMN seq INTEGER NOT NULL DEFAULT 0`); err != nil {
				return fmt.Errorf("migrate objects.seq: %w", err)
			}
		}
	}
	return nil
}

type Collection struct {
	User        string
	Kind        string
	ID          string
	Name        string
	Description string
	Color       string
	Components  string
	Ctag        uint64
}

func (c Collection) ComponentList() []string {
	var out []string
	for _, part := range strings.Split(c.Components, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func scanCollection(row interface{ Scan(...any) error }) (*Collection, error) {
	var c Collection
	if err := row.Scan(&c.User, &c.Kind, &c.ID, &c.Name, &c.Description, &c.Color, &c.Components, &c.Ctag); err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *Store) ListCollections(ctx context.Context, user, kind string) ([]Collection, error) {
	h := s.h()
	rows, err := h.query(ctx,
		`SELECT `+"`user`"+`, kind, id, name, description, color, components, ctag
		 FROM collections WHERE `+"`user`"+` = ? AND kind = ? ORDER BY id`, user, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Collection
	for rows.Next() {
		c, err := scanCollection(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

func (s *Store) GetCollection(ctx context.Context, user, kind, id string) (*Collection, error) {
	row := s.h().queryRow(ctx,
		`SELECT `+"`user`"+`, kind, id, name, description, color, components, ctag
		 FROM collections WHERE `+"`user`"+` = ? AND kind = ? AND id = ?`, user, kind, id)
	c, err := scanCollection(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return c, err
}

func (s *Store) CreateCollection(ctx context.Context, c Collection) error {
	if _, err := s.GetCollection(ctx, c.User, c.Kind, c.ID); err == nil {
		return ErrExists
	} else if !errors.Is(err, ErrNotFound) {
		return err
	}
	_, err := s.h().exec(ctx,
		`INSERT INTO collections (`+"`user`"+`, kind, id, name, description, color, components, ctag)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 1)`,
		c.User, c.Kind, c.ID, c.Name, c.Description, c.Color, c.Components)
	return err
}

func (s *Store) UpdateCollection(ctx context.Context, c Collection) error {
	res, err := s.h().exec(ctx,
		`UPDATE collections SET name = ?, description = ?, color = ?, components = ?, ctag = ctag + 1
		 WHERE `+"`user`"+` = ? AND kind = ? AND id = ?`,
		c.Name, c.Description, c.Color, c.Components, c.User, c.Kind, c.ID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteCollection(ctx context.Context, user, kind, id string) error {
	res, err := s.h().exec(ctx,
		`DELETE FROM collections WHERE `+"`user`"+` = ? AND kind = ? AND id = ?`, user, kind, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

type Object struct {
	Resource string
	UID      string
	ETag     string
	Size     int64
	ModTime  time.Time
	Seq      uint64
	Data     []byte
}

const objectColumns = "resource, uid, etag, size, mod_time, seq, data"

func scanObject(row interface{ Scan(...any) error }) (*Object, error) {
	var o Object
	var mod time.Time
	if err := row.Scan(&o.Resource, &o.UID, &o.ETag, &o.Size, &mod, &o.Seq, &o.Data); err != nil {
		return nil, err
	}
	o.ModTime = mod.UTC()
	return &o, nil
}

func (s *Store) ListObjects(ctx context.Context, user, kind, collID string) ([]Object, error) {
	rows, err := s.h().query(ctx,
		`SELECT `+objectColumns+` FROM objects
		 WHERE `+"`user`"+` = ? AND kind = ? AND collection_id = ? ORDER BY resource`, user, kind, collID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Object
	for rows.Next() {
		o, err := scanObject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *o)
	}
	return out, rows.Err()
}

func (s *Store) ListObjectsSince(ctx context.Context, user, kind, collID string, since uint64) ([]Object, error) {
	rows, err := s.h().query(ctx,
		`SELECT `+objectColumns+` FROM objects
		 WHERE `+"`user`"+` = ? AND kind = ? AND collection_id = ? AND seq > ? ORDER BY resource`,
		user, kind, collID, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Object
	for rows.Next() {
		o, err := scanObject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *o)
	}
	return out, rows.Err()
}

func (s *Store) ListTombstonesSince(ctx context.Context, user, kind, collID string, since uint64) ([]string, error) {
	rows, err := s.h().query(ctx,
		`SELECT resource FROM tombstones
		 WHERE `+"`user`"+` = ? AND kind = ? AND collection_id = ? AND seq > ? ORDER BY resource`,
		user, kind, collID, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var res string
		if err := rows.Scan(&res); err != nil {
			return nil, err
		}
		out = append(out, res)
	}
	return out, rows.Err()
}

func (s *Store) GetObject(ctx context.Context, user, kind, collID, resource string) (*Object, error) {
	row := s.h().queryRow(ctx,
		`SELECT `+objectColumns+` FROM objects
		 WHERE `+"`user`"+` = ? AND kind = ? AND collection_id = ? AND resource = ?`,
		user, kind, collID, resource)
	o, err := scanObject(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return o, nil
}

func (s *Store) UIDConflict(ctx context.Context, user, kind, collID, uid, exceptResource string) (bool, error) {
	if uid == "" {
		return false, nil
	}
	var one int
	err := s.h().queryRow(ctx,
		`SELECT 1 FROM objects WHERE `+"`user`"+` = ? AND kind = ? AND collection_id = ? AND uid = ? AND resource <> ? LIMIT 1`,
		user, kind, collID, uid, exceptResource).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) nextSeqTx(ctx context.Context, tx *sql.Tx, user, kind, collID string) (uint64, error) {
	h := s.txh(tx)
	res, err := h.exec(ctx,
		`UPDATE collections SET ctag = ctag + 1 WHERE `+"`user`"+` = ? AND kind = ? AND id = ?`,
		user, kind, collID)
	if err != nil {
		return 0, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return 0, err
	} else if n == 0 {
		return 0, ErrNotFound
	}
	var seq uint64
	if err := h.queryRow(ctx,
		`SELECT ctag FROM collections WHERE `+"`user`"+` = ? AND kind = ? AND id = ?`,
		user, kind, collID).Scan(&seq); err != nil {
		return 0, err
	}
	return seq, nil
}

func (s *Store) lockClause() string {
	if s.dialect == dialectSQLite {
		return ""
	}
	return " FOR UPDATE"
}

func (s *Store) PutObject(ctx context.Context, user, kind, collID, resource, uid, etag string, mod time.Time, data []byte) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	h := s.txh(tx)

	var exists int
	if err := h.queryRow(ctx,
		`SELECT 1 FROM collections WHERE `+"`user`"+` = ? AND kind = ? AND id = ?`+s.lockClause(),
		user, kind, collID).Scan(&exists); errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}

	seq, err := s.nextSeqTx(ctx, tx, user, kind, collID)
	if err != nil {
		return err
	}

	var current string
	err = h.queryRow(ctx,
		`SELECT resource FROM objects WHERE `+"`user`"+` = ? AND kind = ? AND collection_id = ? AND resource = ?`+s.lockClause(),
		user, kind, collID, resource).Scan(&current)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		_, err = h.exec(ctx,
			`INSERT INTO objects (`+"`user`"+`, kind, collection_id, resource, uid, etag, size, mod_time, seq, data)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			user, kind, collID, resource, uid, etag, len(data), mod.UTC(), seq, data)
		if err != nil {
			return err
		}
	case err != nil:
		return err
	default:
		_, err = h.exec(ctx,
			`UPDATE objects SET uid = ?, etag = ?, size = ?, mod_time = ?, seq = ?, data = ?
			 WHERE `+"`user`"+` = ? AND kind = ? AND collection_id = ? AND resource = ?`,
			uid, etag, len(data), mod.UTC(), seq, data, user, kind, collID, resource)
		if err != nil {
			return err
		}
	}
	if _, err := h.exec(ctx,
		`DELETE FROM tombstones WHERE `+"`user`"+` = ? AND kind = ? AND collection_id = ? AND resource = ?`,
		user, kind, collID, resource); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) DeleteObject(ctx context.Context, user, kind, collID, resource string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	h := s.txh(tx)

	res, err := h.exec(ctx,
		`DELETE FROM objects WHERE `+"`user`"+` = ? AND kind = ? AND collection_id = ? AND resource = ?`,
		user, kind, collID, resource)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	seq, err := s.nextSeqTx(ctx, tx, user, kind, collID)
	if err != nil {
		return err
	}
	deletedAt := time.Now().UTC().Truncate(time.Microsecond)
	var q string
	if s.dialect == dialectMySQL {
		q = `REPLACE INTO tombstones (` + "`user`" + `, kind, collection_id, resource, seq, deleted_at)
		 VALUES (?, ?, ?, ?, ?, ?)`
	} else {
		q = `INSERT INTO tombstones (` + "`user`" + `, kind, collection_id, resource, seq, deleted_at)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT (` + "`user`" + `, kind, collection_id, resource)
		 DO UPDATE SET seq = excluded.seq, deleted_at = excluded.deleted_at`
	}
	if _, err := h.exec(ctx, q, user, kind, collID, resource, seq, deletedAt); err != nil {
		return err
	}
	return tx.Commit()
}

type DeadPropKey struct {
	Space string
	Local string
}

type DeadProp struct {
	Space string
	Local string
	Raw   string
}

func (s *Store) GetDeadProps(ctx context.Context, user, path string) ([]DeadProp, error) {
	rows, err := s.h().query(ctx,
		`SELECT ns, name, value FROM dead_properties WHERE `+"`user`"+` = ? AND path = ?`, user, path)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DeadProp
	for rows.Next() {
		var p DeadProp
		if err := rows.Scan(&p.Space, &p.Local, &p.Raw); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) SetDeadProps(ctx context.Context, user, path string, sets []DeadProp, removes []DeadPropKey) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	h := s.txh(tx)
	var upsert string
	if s.dialect == dialectMySQL {
		upsert = `INSERT INTO dead_properties (` + "`user`" + `, path, ns, name, value) VALUES (?, ?, ?, ?, ?)
		 ON DUPLICATE KEY UPDATE value = VALUES(value)`
	} else {
		upsert = `INSERT INTO dead_properties (` + "`user`" + `, path, ns, name, value) VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT (` + "`user`" + `, path, ns, name) DO UPDATE SET value = excluded.value`
	}
	for _, p := range sets {
		if _, err := h.exec(ctx, upsert, user, path, p.Space, p.Local, p.Raw); err != nil {
			return err
		}
	}
	for _, k := range removes {
		if _, err := h.exec(ctx,
			`DELETE FROM dead_properties WHERE `+"`user`"+` = ? AND path = ? AND ns = ? AND name = ?`,
			user, path, k.Space, k.Local); err != nil {
			return err
		}
	}
	return tx.Commit()
}
