package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"modernc.org/sqlite"
)

// OpenOptions accepts filesystem paths, never caller-controlled SQLite DSNs.
type OpenOptions struct {
	Path string
	// BackupProbePath optionally requests a real startup backup to a new file.
	// The file is retained even if probing fails.
	BackupProbePath string
}

// DB owns the single-writer and bounded read-only pools; SQL handles stay private.
type DB struct {
	dataDir  string
	write    *sql.DB
	read     *sql.DB
	mu       sync.RWMutex
	exportMu sync.Mutex
	probe    SQLiteProbeReport
}

func Open(ctx context.Context, opts OpenOptions) (*DB, error) {
	if strings.TrimSpace(opts.Path) == "" {
		return nil, unavailable("database path is empty", nil)
	}
	path, err := filepath.Abs(opts.Path)
	if err != nil {
		return nil, unavailable("resolve database path", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, unavailable("open database", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, unavailable("create database directory", err)
	}
	dataDir, err := canonicalBackupPath(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	w, err := openPool(path, false)
	if err != nil {
		return nil, err
	}
	db := &DB{write: w, probe: buildProbe(), dataDir: dataDir}
	failed := true
	defer func() {
		if failed {
			_ = db.Close()
		}
	}()
	if err := w.QueryRowContext(ctx, "SELECT sqlite_version(), sqlite_source_id()").Scan(&db.probe.SQLiteVersion, &db.probe.SQLiteSourceID); err != nil {
		return nil, unavailable("read SQLite identity", err)
	}
	if err := VerifySQLiteIdentity(db.probe.SQLiteVersion, db.probe.SQLiteSourceID); err != nil {
		return nil, err
	}
	db.probe.WALResetFixVerified = true
	for _, p := range []struct {
		name string
		dst  any
	}{
		{"journal_mode", &db.probe.PRAGMAJournalMode}, {"synchronous", &db.probe.PRAGMASynchronous},
		{"foreign_keys", &db.probe.PRAGMAForeignKeys}, {"busy_timeout", &db.probe.PRAGMABusyTimeout},
	} {
		if err := w.QueryRowContext(ctx, "PRAGMA "+p.name).Scan(p.dst); err != nil {
			return nil, unavailable("read probe PRAGMA", err)
		}
	}
	db.read, err = openPool(path, true)
	if err != nil {
		return nil, err
	}
	if err := db.read.PingContext(ctx); err != nil {
		return nil, unavailable("open read pool", err)
	}
	if opts.BackupProbePath != "" {
		if err := db.ProbeBackupAPI(ctx, opts.BackupProbePath); err != nil {
			return nil, err
		}
	}
	failed = false
	return db, nil
}

func (db *DB) Probe() SQLiteProbeReport { db.mu.RLock(); defer db.mu.RUnlock(); return db.probe }

func (db *DB) Close() error {
	var errs []error
	if db.read != nil {
		errs = append(errs, db.read.Close())
	}
	if db.write != nil {
		errs = append(errs, db.write.Close())
	}
	return errors.Join(errs...)
}

func (db *DB) writeConn(ctx context.Context) (*sql.Conn, error) { return db.write.Conn(ctx) }
func (db *DB) readConn(ctx context.Context) (*sql.Conn, error)  { return db.read.Conn(ctx) }

func fileDSN(path, mode string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	u := url.URL{Scheme: "file", Path: p}
	q := url.Values{"mode": {mode}}
	u.RawQuery = q.Encode()
	return u.String()
}

func openPool(path string, readOnly bool) (*sql.DB, error) {
	mode, limit := "rwc", 1
	if readOnly {
		mode, limit = "ro", 4
	}
	base, err := sqlite.NewConnector(fileDSN(path, mode))
	if err != nil {
		return nil, unavailable("create SQLite connector", err)
	}
	pool := sql.OpenDB(verifiedConnector{Connector: base, readOnly: readOnly})
	pool.SetMaxOpenConns(limit)
	pool.SetMaxIdleConns(limit)
	return pool, nil
}

type verifiedConnector struct {
	driver.Connector
	readOnly bool
}

func (c verifiedConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, unavailable("connect SQLite", err)
	}
	if err := verifyConnection(ctx, conn, c.readOnly); err != nil {
		return nil, unavailable("verify connection PRAGMA", errors.Join(err, conn.Close()))
	}
	return conn, nil
}

func verifyConnection(ctx context.Context, conn driver.Conn, readOnly bool) error {
	exec, ok := conn.(driver.ExecerContext)
	if !ok {
		return fmt.Errorf("SQLite connection lacks ExecerContext")
	}
	query, ok := conn.(driver.QueryerContext)
	if !ok {
		return fmt.Errorf("SQLite connection lacks QueryerContext")
	}
	settings := []struct {
		name, value string
		expected    driver.Value
	}{
		{"busy_timeout", "5000", int64(5000)}, {"journal_mode", "WAL", "wal"},
		{"synchronous", "FULL", int64(2)}, {"foreign_keys", "ON", int64(1)},
	}
	if readOnly {
		settings = append(settings, struct {
			name, value string
			expected    driver.Value
		}{"query_only", "ON", int64(1)})
	}
	for _, s := range settings {
		// WAL is persistent: a read-only connection verifies it without requesting a mode change.
		if !(readOnly && s.name == "journal_mode") {
			if _, err := exec.ExecContext(ctx, "PRAGMA "+s.name+" = "+s.value, nil); err != nil {
				return fmt.Errorf("set %s: %w", s.name, err)
			}
		}
		v, err := driverScalar(ctx, query, "PRAGMA "+s.name)
		if err != nil {
			return fmt.Errorf("read %s: %w", s.name, err)
		}
		if v != s.expected {
			return fmt.Errorf("%s: got %v, want %v", s.name, v, s.expected)
		}
	}
	return ctx.Err()
}

func driverScalar(ctx context.Context, q driver.QueryerContext, statement string) (value driver.Value, err error) {
	rows, err := q.QueryContext(ctx, statement, nil)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	if len(rows.Columns()) != 1 {
		return nil, fmt.Errorf("expected one PRAGMA column")
	}
	values := make([]driver.Value, 1)
	if err := rows.Next(values); err != nil {
		return nil, err
	}
	value = values[0]
	if err := rows.Next(values); err != io.EOF {
		return nil, fmt.Errorf("expected one PRAGMA row: %v", err)
	}
	return value, nil
}

// DataDir is local configuration, never a database handle.
func (db *DB) DataDir() string { return db.dataDir }
