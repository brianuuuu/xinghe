package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"modernc.org/sqlite"
)

const source3541 = "2026-10-16 14:45:20 555e07ef33f69a0957d24d8e555b702464a131d6f1607f4c3c1e4551e8e6ca76"

func testDB(t *testing.T) *DB {
	t.Helper()
	dir := t.TempDir()
	db, err := Open(context.Background(), OpenOptions{Path: filepath.Join(dir, "中文 # %", "runtime.sqlite")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return db
}

func storageError(t *testing.T, err error) {
	t.Helper()
	var app *domain.AppError
	if !errors.As(err, &app) || app.Code != domain.ErrStorageUnavailable {
		t.Fatalf("want storage_unavailable, got %v", err)
	}
}

func TestOpenProbe(t *testing.T) {
	db := testDB(t)
	if db.Probe().BackupAPIAvailable {
		t.Fatal("backup not yet probed")
	}
	if err := db.ProbeBackupAPI(context.Background(), filepath.Join(t.TempDir(), "probe.sqlite")); err != nil {
		t.Fatal(err)
	}
	p := db.Probe()
	t.Logf("SQLiteProbeReport: %+v", p)
	if p.SQLiteVersion != "3.54.1" || p.SQLiteSourceID != source3541 || !p.WALResetFixVerified || !p.BackupAPIAvailable {
		t.Fatalf("identity: %+v", p)
	}
	if p.PRAGMAJournalMode != "wal" || p.PRAGMASynchronous != 2 || p.PRAGMAForeignKeys != 1 || p.PRAGMABusyTimeout != 5000 {
		t.Fatalf("PRAGMA: %+v", p)
	}
	if p.GoVersion == "" || p.DriverModule != "modernc.org/sqlite" {
		t.Fatalf("build identity: %+v", p)
	}
	if p.DriverVersion != "v1.63.0" {
		t.Fatalf("driver: %q", p.DriverVersion)
	}
}

func TestVerifySQLiteIdentity(t *testing.T) {
	for _, tc := range []struct{ version, source string }{
		{"3.54.1", source3541},
		{"3.51.3", "2026-03-13 10:38:09 737ae4a34738ffa0c3ff7f9bb18df914dd1cad163f28fd6b6e114a344fe6d618"},
	} {
		if err := VerifySQLiteIdentity(tc.version, tc.source); err != nil {
			t.Fatal(err)
		}
	}
	for _, version := range []string{"3.46.1", "3.51.2", "3.50.6", "3.44.5", "3.44.6", "3.50.7", "3.54.1-rc1", "3.99.0", "", "3.54", "3.54.1.0", "-3.54.1", "+3.54.1", "3.a.1", "3.54.9999999999999999999999", "03.54.1"} {
		t.Run(version, func(t *testing.T) { storageError(t, VerifySQLiteIdentity(version, source3541)) })
	}
	for _, source := range []string{
		source3541[:len(source3541)-1] + "0", strings.Replace(source3541, "2026-10-16", "2026-02-30", 1),
		strings.ToUpper(source3541), source3541 + " ", source3541[:len(source3541)-1], "", strings.Replace(source3541, "14:45:20", "25:45:20", 1),
	} {
		storageError(t, VerifySQLiteIdentity("3.54.1", source))
	}
}

func checkPragmas(ctx context.Context, c *sql.Conn, readOnly bool) error {
	for name, want := range map[string]int{"busy_timeout": 5000, "synchronous": 2, "foreign_keys": 1} {
		var got int
		if err := c.QueryRowContext(ctx, "PRAGMA "+name).Scan(&got); err != nil {
			return err
		}
		if got != want {
			return fmt.Errorf("%s=%d want %d", name, got, want)
		}
	}
	var mode string
	if err := c.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil {
		return err
	}
	if mode != "wal" {
		return fmt.Errorf("journal_mode=%s", mode)
	}
	var only int
	if err := c.QueryRowContext(ctx, "PRAGMA query_only").Scan(&only); err != nil {
		return err
	}
	if readOnly && only != 1 || !readOnly && only != 0 {
		return fmt.Errorf("query_only=%d", only)
	}
	if readOnly {
		if _, err := c.ExecContext(ctx, "INSERT INTO checks VALUES (1)"); err == nil {
			return errors.New("read connection accepted a write")
		}
		// Even disabling query_only cannot bypass mode=ro.
		if _, err := c.ExecContext(ctx, "PRAGMA query_only=OFF"); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, "INSERT INTO checks VALUES (1)"); err == nil {
			return errors.New("mode=ro accepted a write")
		}
		if _, err := c.ExecContext(ctx, "PRAGMA query_only=ON"); err != nil {
			return err
		}
	}
	return nil
}

func TestEveryPhysicalConnection(t *testing.T) {
	db := testDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := db.write.ExecContext(ctx, "CREATE TABLE checks (id INTEGER)"); err != nil {
		t.Fatal(err)
	}
	if db.write.Stats().MaxOpenConnections != 1 || db.read.Stats().MaxOpenConnections != 4 {
		t.Fatal("pool bounds")
	}
	for round := 0; round < 2; round++ {
		w, err := db.writeConn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := checkPragmas(ctx, w, false); err != nil {
			t.Error(err)
		}
		w.Close()
		var conns []*sql.Conn
		for i := 0; i < 4; i++ {
			c, err := db.readConn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			conns = append(conns, c)
		}
		var wg sync.WaitGroup
		for _, c := range conns {
			wg.Go(func() {
				defer c.Close()
				if err := checkPragmas(ctx, c, true); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		// Evict idle connections to prove replacements run the connector checks too.
		db.write.SetMaxIdleConns(0)
		db.write.SetMaxIdleConns(1)
		db.read.SetMaxIdleConns(0)
		db.read.SetMaxIdleConns(4)
	}
}

func TestBackupWithActiveWALAndReadSnapshot(t *testing.T) {
	db := testDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, statement := range []string{
		"CREATE TABLE parent (id INTEGER PRIMARY KEY)",
		"CREATE TABLE child (id INTEGER PRIMARY KEY REFERENCES parent(id), payload TEXT NOT NULL)",
		"INSERT INTO parent VALUES (1)", "INSERT INTO child VALUES (1, printf('%08000d', 1))",
	} {
		if _, err := db.write.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	snapshot, err := db.read.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Rollback()
	var initial int
	if err := snapshot.QueryRowContext(ctx, "SELECT count(*) FROM parent").Scan(&initial); err != nil {
		t.Fatal(err)
	}
	insert := func(id int) error {
		tx, err := db.write.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx, "INSERT INTO parent VALUES (?)", id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO child VALUES (?, printf('%08000d', ?))", id, id); err != nil {
			return err
		}
		return tx.Commit()
	}
	for i := 2; i <= 100; i++ {
		if err := insert(i); err != nil {
			t.Fatal(err)
		}
	}
	stop := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		for i := 101; ; i++ {
			select {
			case <-stop:
				done <- nil
				return
			default:
			}
			if err := insert(i); err != nil {
				done <- err
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()
	dst := filepath.Join(t.TempDir(), "backup # 中文.sqlite")
	err = db.BackupDatabase(ctx, dst)
	close(stop)
	if writeErr := <-done; writeErr != nil {
		t.Fatal(writeErr)
	}
	if err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(dst); err != nil || st.Size() == 0 {
		t.Fatalf("backup file: %v", err)
	}
	backup, err := openPool(dst, true)
	if err != nil {
		t.Fatal(err)
	}
	defer backup.Close()
	var integrity string
	if err := backup.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("integrity=%s: %v", integrity, err)
	}
	rows, err := backup.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		t.Fatal(err)
	}
	if rows.Next() {
		t.Error("foreign key violation")
	}
	if err := rows.Err(); err != nil {
		t.Error(err)
	}
	rows.Close()
	var n, maxID, sum, bad int
	if err := backup.QueryRowContext(ctx, "SELECT count(*), max(id), sum(id) FROM parent").Scan(&n, &maxID, &sum); err != nil {
		t.Fatal(err)
	}
	if n < 100 || maxID != n || sum != n*(n+1)/2 {
		t.Fatalf("incomplete rows: %d %d %d", n, maxID, sum)
	}
	if err := backup.QueryRowContext(ctx, "SELECT count(*) FROM parent p LEFT JOIN child c ON c.id=p.id WHERE c.id IS NULL OR c.payload != printf('%08000d',p.id)").Scan(&bad); err != nil || bad != 0 {
		t.Fatalf("inconsistent child rows: %d %v", bad, err)
	}
	var childCount int
	if err := backup.QueryRowContext(ctx, "SELECT count(*) FROM child").Scan(&childCount); err != nil || childCount != n {
		t.Fatalf("child count %d %v", childCount, err)
	}
	if err := snapshot.QueryRowContext(ctx, "SELECT count(*) FROM parent").Scan(&n); err != nil || n != initial {
		t.Fatalf("snapshot changed: %d %v", n, err)
	}
	before, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	storageError(t, db.BackupDatabase(ctx, dst))
	after, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("existing backup overwritten")
	}
}

func TestBackupFailureAndStartupProbe(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := Open(ctx, OpenOptions{Path: filepath.Join(dir, "source.sqlite"), BackupProbePath: filepath.Join(dir, "probe.sqlite")})
	if err != nil {
		t.Fatal(err)
	}
	if !db.Probe().BackupAPIAvailable {
		t.Fatal("startup backup not verified")
	}
	storageError(t, db.BackupDatabase(ctx, " "))
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	err = db.BackupDatabase(canceled, filepath.Join(dir, "canceled.sqlite"))
	storageError(t, err)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "failed.sqlite")
	storageError(t, db.BackupDatabase(ctx, dst))
	if _, err := os.Stat(dst); err != nil {
		t.Fatalf("failure output was not retained: %v", err)
	}
	storageError(t, db.BackupDatabase(ctx, dst))
	_, err = Open(ctx, OpenOptions{})
	storageError(t, err)
	_, err = Open(canceled, OpenOptions{Path: filepath.Join(dir, "other.sqlite")})
	storageError(t, err)
}

// Fault injection wraps only the temporary connection, never the global driver.
type faultyConnector struct {
	driver.Connector
	fault string
	conn  *faultyConn
}

func (c *faultyConnector) Connect(ctx context.Context) (driver.Conn, error) {
	raw, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	c.conn = &faultyConn{Conn: raw, fault: c.fault}
	return c.conn, nil
}

type faultyConn struct {
	driver.Conn
	fault  string
	closed bool
}

func (c *faultyConn) Close() error { c.closed = true; return c.Conn.Close() }
func (c *faultyConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	if c.fault == q {
		return nil, errors.New("injected setting failure")
	}
	return c.Conn.(driver.ExecerContext).ExecContext(ctx, q, args)
}
func (c *faultyConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	if c.fault == q {
		q = "SELECT -1"
	}
	return c.Conn.(driver.QueryerContext).QueryContext(ctx, q, args)
}
func TestConnectorRejectsFailedOrMismatchedPragmas(t *testing.T) {
	for _, name := range []string{"busy_timeout", "journal_mode", "synchronous", "foreign_keys", "query_only"} {
		for _, setting := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/set=%v", name, setting), func(t *testing.T) {
				base, err := sqlite.NewConnector(filepath.Join(t.TempDir(), "fault.sqlite"))
				if err != nil {
					t.Fatal(err)
				}
				fault := "PRAGMA " + name
				if setting {
					fault += " = " + map[string]string{"busy_timeout": "5000", "journal_mode": "WAL", "synchronous": "FULL", "foreign_keys": "ON", "query_only": "ON"}[name]
				}
				// Set persistent WAL first for the query-only branch.
				if name == "query_only" {
					pool := sql.OpenDB(base)
					if _, err := pool.Exec("PRAGMA journal_mode=WAL"); err != nil {
						t.Fatal(err)
					}
					pool.Close()
				}
				fc := &faultyConnector{Connector: base, fault: fault}
				_, err = (verifiedConnector{Connector: fc, readOnly: name == "query_only"}).Connect(context.Background())
				storageError(t, err)
				if fc.conn == nil || !fc.conn.closed {
					t.Fatal("failed connection not closed")
				}
			})
		}
	}
}

func TestBackupStepCancellationAndErrors(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	err := copyBackup(ctx, func(pages int32) (bool, error) {
		calls++
		if pages != 128 {
			t.Fatal(pages)
		}
		cancel()
		return true, nil
	})
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
	want := errors.New("step failed")
	if err := copyBackup(context.Background(), func(int32) (bool, error) { return false, want }); !errors.Is(err, want) {
		t.Fatal(err)
	}
}

func TestBackupBusyRetryBound(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	if _, err := db.write.ExecContext(ctx, "CREATE TABLE locks (id INTEGER)"); err != nil {
		t.Fatal(err)
	}
	tx, err := db.write.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "INSERT INTO locks VALUES (1)"); err != nil {
		t.Fatal(err)
	}
	// Obtain an authentic SQLITE_BUSY from a second writer with no busy wait.
	var path string
	var seq int
	var name string
	if err := db.read.QueryRowContext(ctx, "PRAGMA database_list").Scan(&seq, &name, &path); err != nil {
		t.Fatal(err)
	}
	base, err := sqlite.NewConnector(fileDSN(path, "rw"))
	if err != nil {
		t.Fatal(err)
	}
	other := sql.OpenDB(base)
	defer other.Close()
	_, busy := other.ExecContext(ctx, "INSERT INTO locks VALUES (2)")
	var se *sqlite.Error
	if !errors.As(busy, &se) || se.Code()&0xff != 5 {
		t.Fatalf("want SQLITE_BUSY: %v", busy)
	}
	calls := 0
	err = copyBackup(ctx, func(int32) (bool, error) { calls++; return false, busy })
	if !errors.Is(err, busy) || calls != 9 {
		t.Fatalf("retry bound: calls=%d err=%v", calls, err)
	}
	calls = 0
	err = copyBackup(ctx, func(int32) (bool, error) {
		calls++
		if calls < 3 {
			return false, busy
		}
		return false, nil
	})
	if err != nil || calls != 3 {
		t.Fatalf("retry recovery: calls=%d err=%v", calls, err)
	}
	canceled, cancel := context.WithCancel(ctx)
	err = copyBackup(canceled, func(int32) (bool, error) { cancel(); return false, busy })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel backoff: %v", err)
	}
	// The uncommitted row must not enter the online backup, nor block it.
	dst := filepath.Join(t.TempDir(), "uncommitted.sqlite")
	if err := db.BackupDatabase(ctx, dst); err != nil {
		t.Fatal(err)
	}
	b, err := openPool(dst, true)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	var count int
	if err := b.QueryRowContext(ctx, "SELECT count(*) FROM locks").Scan(&count); err != nil || count != 0 {
		t.Fatalf("uncommitted data: %d %v", count, err)
	}
}
