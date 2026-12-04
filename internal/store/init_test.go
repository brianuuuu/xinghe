package store

import (
	"bufio"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
)

func bootTest(t *testing.T, dir string) *BootstrapResult {
	t.Helper()
	b, err := Bootstrap(context.Background(), BootstrapOptions{DataDir: dir})
	if err != nil {
		t.Fatalf("bootstrap: %v (%+v)", err, errors.Unwrap(err))
	}
	t.Cleanup(func() {
		if err := b.Close(); err != nil {
			t.Error(err)
		}
	})
	return b
}
func execTest(t *testing.T, db *DB, q string, args ...any) {
	t.Helper()
	if _, err := db.write.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}
func scalarTest(t *testing.T, db *DB, q string, args ...any) string {
	t.Helper()
	var s string
	if err := db.write.QueryRow(q, args...).Scan(&s); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return s
}
func wantScalar(t *testing.T, db *DB, q, want string) {
	t.Helper()
	if got := scalarTest(t, db, q); got != want {
		t.Fatalf("%s = %q; want %q", q, got, want)
	}
}
func integrityTest(t *testing.T, err error) {
	t.Helper()
	var app *domain.AppError
	if !errors.As(err, &app) || app.Code != domain.ErrIntegrityError {
		t.Fatalf("want integrity_error, got %v", err)
	}
}

func TestBootstrapIdempotent(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "中文 空格")
	for generation := int64(1); generation <= 3; generation++ {
		b := bootTest(t, dir)
		if b.ServiceGeneration != generation || b.InitCompletedAt.IsZero() || b.UnknownRunsRecovered != 0 {
			t.Fatalf("unexpected bootstrap: %+v", b)
		}
		if !b.Probe.WALResetFixVerified || b.Probe.SQLiteVersion != "3.54.1" {
			t.Fatalf("probe: %+v", b.Probe)
		}
		for _, check := range []struct{ q, w string }{
			{"SELECT count(*) FROM projects", "1"}, {"SELECT count(*) FROM roles", "4"},
			{"SELECT count(*) FROM revisions", "5"}, {"SELECT count(*) FROM changes", "5"},
			{"SELECT count(*) FROM schema_migrations", "3"}, {"SELECT count(*) FROM outbox_cursors", "3"},
			{"SELECT count(*) FROM assistant_policies WHERE id=1 AND member_id IS NULL AND appointment_revision_id IS NULL AND level='L1' AND version=1", "1"},
			{"SELECT count(*) FROM revisions WHERE rev_num=1", "5"},
			{"SELECT count(*) FROM projects WHERE is_inbox=1 AND archived=0", "1"},
		} {
			wantScalar(t, b.DB, check.q, check.w)
		}
		wantScalar(t, b.DB, "SELECT value FROM system_meta WHERE key='init_completed_at'", b.InitCompletedAt.Format(time.RFC3339))
		if generation == 1 {
			execTest(t, b.DB, "UPDATE projects SET name='自定义收件箱' WHERE id='P-inbox'")
			execTest(t, b.DB, "UPDATE roles SET name='自定义角色' WHERE id='assistant'")
			execTest(t, b.DB, "UPDATE outbox_cursors SET last_seq=42 WHERE consumer='sse'")
		} else {
			wantScalar(t, b.DB, "SELECT name FROM projects WHERE id='P-inbox'", "自定义收件箱")
			wantScalar(t, b.DB, "SELECT name FROM roles WHERE id='assistant'", "自定义角色")
			wantScalar(t, b.DB, "SELECT last_seq FROM outbox_cursors WHERE consumer='sse'", "42")
		}
		rows, err := b.DB.write.Query("SELECT raw_markdown,content_sha256 FROM revisions")
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var body, hash string
			if err := rows.Scan(&body, &hash); err != nil {
				t.Fatal(err)
			}
			if fmt.Sprintf("%x", sha256.Sum256([]byte(body))) != hash || !strings.Contains(body, "---\n") {
				t.Fatal("invalid seed body/hash")
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		rows.Close()
		if err := b.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSeedTemplatesAndMigrationBlueprint(t *testing.T) {
	for _, role := range seedRoles {
		body, err := os.ReadFile(filepath.Join("..", "..", "templates", "roles", role.id+".md"))
		if err != nil {
			t.Fatal(err)
		}
		if strings.ReplaceAll(string(body), "\r\n", "\n") != role.markdown {
			t.Fatalf("role template drift: %s", role.id)
		}
	}
	plan, err := os.ReadFile(filepath.Join("..", "..", "docs", "EXECUTION_PLAN.md"))
	if err != nil {
		t.Fatal(err)
	}
	p := strings.ReplaceAll(string(plan), "\r\n", "\n")
	var blocks []string
	for _, section := range []string{"### A.2", "### A.3"} {
		s := strings.SplitN(p, section, 2)[1]
		s = strings.SplitN(s, "```sql\n", 2)[1]
		blocks = append(blocks, strings.SplitN(s, "```", 2)[0])
	}
	ddl, err := migrations.ReadFile("migrations/0001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if strings.ReplaceAll(string(ddl), "\r\n", "\n") != strings.Join(blocks, "\n") {
		t.Fatal("migration differs from Appendix A.2/A.3")
	}
	b := bootTest(t, t.TempDir())
	wantScalar(t, b.DB, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'", "29")
	wantScalar(t, b.DB, "SELECT count(*) FROM sqlite_master WHERE type='index' AND sql IS NOT NULL", "15")
	wantScalar(t, b.DB, "SELECT count(*) FROM sqlite_master WHERE type='trigger'", "14")
	wantScalar(t, b.DB, "SELECT count(*) FROM pragma_foreign_key_check", "0")
}

func TestBootstrapInterruptedBeforeSeed(t *testing.T) {
	for _, phase := range []string{"migration", "partial_seed", "seed"} {
		t.Run(phase, func(t *testing.T) {
			dir := t.TempDir()
			db, err := Open(context.Background(), OpenOptions{Path: filepath.Join(dir, "runtime.sqlite")})
			if err != nil {
				t.Fatal(err)
			}
			if err := migrate(context.Background(), db); err != nil {
				t.Fatal(err)
			}
			if phase == "partial_seed" {
				err := immediate(context.Background(), db, func(c *sql.Conn) error {
					now := time.Now().UTC().Format(time.RFC3339)
					if err := seedRevision(context.Background(), c, "project", "P-inbox", "收件箱", "PROJECT-INBOX", inboxMarkdown, now); err != nil {
						return err
					}
					_, err := c.ExecContext(context.Background(), "INSERT INTO projects(id,name,is_inbox,current_revision_id,current_revision,created_at,updated_at) VALUES('P-inbox','已存在',1,'REV-SEED-PROJECT-INBOX-1',1,?,?)", now, now)
					return err
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			if phase == "seed" {
				if err := seed(context.Background(), db); err != nil {
					t.Fatal(err)
				}
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			b := bootTest(t, dir)
			if b.ServiceGeneration != 1 {
				t.Fatal(b.ServiceGeneration)
			}
			wantScalar(t, b.DB, "SELECT count(*) FROM revisions", "5")
			wantScalar(t, b.DB, "SELECT count(*) FROM roles", "4")
			wantScalar(t, b.DB, "SELECT count(*) FROM outbox_cursors", "3")
			if phase == "partial_seed" {
				wantScalar(t, b.DB, "SELECT name FROM projects", "已存在")
			}
		})
	}
}

func TestBootstrapExclusiveLock(t *testing.T) {
	dir := t.TempDir()
	b := bootTest(t, dir)
	done := make(chan error, 1)
	go func() {
		other, err := Bootstrap(context.Background(), BootstrapOptions{DataDir: dir})
		if other != nil {
			_ = other.Close()
		}
		done <- err
	}()
	select {
	case err := <-done:
		storageError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("second bootstrap blocked instead of failing immediately")
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "xinghe.lock")); err != nil {
		t.Fatal("lock file removed", err)
	}
	next := bootTest(t, dir)
	if next.ServiceGeneration != 2 {
		t.Fatal(next.ServiceGeneration)
	}
}

func TestBootstrapIntegrityFailures(t *testing.T) {
	for _, tamper := range []string{
		"UPDATE schema_migrations SET checksum='tampered'",
		"UPDATE system_meta SET value='99' WHERE key='data_format_version'",
		"UPDATE system_meta SET value='broken' WHERE key='data_format_version'",
		"UPDATE system_meta SET value='9223372036854775807' WHERE key='service_generation'",
		"INSERT INTO schema_migrations VALUES(4,'future','2026-01-01T00:00:00Z')",
	} {
		t.Run(tamper, func(t *testing.T) {
			dir := t.TempDir()
			b := bootTest(t, dir)
			execTest(t, b.DB, tamper)
			if err := b.Close(); err != nil {
				t.Fatal(err)
			}
			got, err := Bootstrap(context.Background(), BootstrapOptions{DataDir: dir})
			if got != nil {
				got.Close()
				t.Fatal("corruption accepted")
			}
			integrityTest(t, err)
			lock, err := acquireInstanceLock(dir)
			if err != nil {
				t.Fatal("failed startup retained lock", err)
			}
			if err := lock.Release(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// All fixtures and attempted deletions below are confined to user-authorized
// t.TempDir databases; each DELETE must abort and leave the row intact.
func runtimeFixtures(t *testing.T, db *DB) {
	execTest(t, db, `INSERT INTO members(id,name,harness,model,capabilities_json,cli_config_json,can_be_assistant,version) VALUES('M1','成员','codex','model','[]','{}',0,1)`)
	execTest(t, db, `INSERT INTO tasks(id,project_id,kind,title,business_state,current_revision_id,current_revision,spec_revision,depends_on_json,file_scope_json,inputs_json,created_at,updated_at) VALUES('T1','P-inbox','execution','任务','published','REV-SEED-PROJECT-INBOX-1',1,1,'[]','[]','[]','now','now')`)
	for _, state := range []string{"starting", "running", "stopping", "blocked", "queued", "exited"} {
		execTest(t, db, `INSERT INTO runs(id,task_id,member_id,purpose,state,authorization_change_id,authorization_key,appointment_revision_id,service_generation,context_refs_json,created_at) VALUES(?,'T1','M1','execute',?,'CH-SEED-PROJECT-INBOX',?,'REV-SEED-ROLE-implementer-1',1,'[]','now')`, state, state, state)
	}
	execTest(t, db, `INSERT INTO task_leases VALUES('T1','running','M1',7,1,'2099-01-01T00:00:00Z')`)
	execTest(t, db, `INSERT INTO workdir_locks VALUES('workdir','running',7,1,'now',NULL)`)
	execTest(t, db, `INSERT INTO admin_sessions(id,principal_id,token_hash,created_at,expires_at,service_generation) VALUES('S1','admin','hash','now','2099-01-01T00:00:00Z',1)`)
}

func TestBootstrapOldGenerationRecovery(t *testing.T) {
	dir := t.TempDir()
	first := bootTest(t, dir)
	runtimeFixtures(t, first.DB)
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	b := bootTest(t, dir)
	if b.ServiceGeneration != 2 || b.UnknownRunsRecovered != 4 {
		t.Fatalf("generation=%d unknown=%d", b.ServiceGeneration, b.UnknownRunsRecovered)
	}
	for _, check := range []struct{ q, w string }{
		{"SELECT count(*) FROM runs WHERE state='unknown' AND last_error_code='run_unknown' AND service_generation=1", "4"},
		{"SELECT state FROM runs WHERE id='queued'", "queued"}, {"SELECT state FROM runs WHERE id='exited'", "exited"},
		{"SELECT count(*) FROM runs", "6"},
		{"SELECT count(*) FROM workdir_locks WHERE released_at IS NULL AND run_id='running' AND service_generation=1", "1"},
		{"SELECT count(*) FROM task_leases WHERE run_id IS NULL AND member_id IS NULL AND expires_at IS NULL AND epoch=8 AND service_generation=2", "1"},
		{"SELECT count(*) FROM admin_sessions WHERE revoked_at IS NOT NULL", "1"},
		{"SELECT count(*) FROM runtime_audit WHERE action='recover_run_unknown'", "4"},
		{"SELECT count(*) FROM runtime_audit WHERE action='revoke_admin_session'", "1"},
	} {
		wantScalar(t, b.DB, check.q, check.w)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	third := bootTest(t, dir)
	if third.UnknownRunsRecovered != 0 {
		t.Fatal("recovered twice")
	}
	wantScalar(t, third.DB, "SELECT count(*) FROM runtime_audit", "5")
}

func TestImmutableTables(t *testing.T) {
	b := bootTest(t, t.TempDir())
	db := b.DB
	runtimeFixtures(t, db)
	execTest(t, db, `INSERT INTO submissions(id,task_id,task_revision_id,spec_revision,appointment_revision_id,run_id,member_id,lease_epoch,outcome,input_refs_json,report_revision_id,artifact_refs_json,filter_policy_json,submitted_by,change_id,created_at) VALUES('SUB1','T1','REV-SEED-PROJECT-INBOX-1',1,'REV-SEED-ROLE-implementer-1','running','M1',7,'completed','[]','REV-SEED-ROLE-reviewer-1','[]','{}','M1','CH-SEED-PROJECT-INBOX','now')`)
	execTest(t, db, `INSERT INTO quota_pools(id,name,provider,kind,unit,measurement,version) VALUES('Q1','额度','provider','budget','tokens','unknown',1)`)
	execTest(t, db, `INSERT INTO usage_records(id,pool_id,cause_id,kind,unit,evidence_json,created_at) VALUES('U1','Q1','cause','estimate','tokens','{}','now')`)
	execTest(t, db, `INSERT INTO run_events VALUES('running',1,'report','{}',?,'now')`, strings.Repeat("a", 64))
	execTest(t, db, `INSERT INTO runtime_audit(id,principal_id,action,subject_id,details_json,created_at) VALUES('A1','system','test','running','{}','now')`)
	execTest(t, db, `INSERT INTO outbox_events(cause_id,topic,event_type,aggregate_type,aggregate_id,payload_json,created_at) VALUES('cause','sse_broadcast','test','task','T1','{}','now')`)
	wantScalar(t, db, "SELECT count(*) FROM pragma_foreign_key_check", "0")
	for _, tc := range []struct{ table, column, code string }{
		{"revisions", "id", "immutable_revision"}, {"submissions", "id", "immutable_submission"},
		{"changes", "id", "immutable_change"}, {"usage_records", "id", "immutable_usage"},
		{"run_events", "seq", "immutable_event"}, {"runtime_audit", "id", "immutable_audit"}, {"outbox_events", "seq", "immutable_outbox"},
	} {
		t.Run(tc.table, func(t *testing.T) {
			before := scalarTest(t, db, "SELECT count(*) FROM "+tc.table)
			for _, statement := range []string{"UPDATE " + tc.table + " SET " + tc.column + "=" + tc.column, "DELETE FROM " + tc.table} {
				_, err := db.write.Exec(statement)
				if err == nil || !strings.Contains(err.Error(), tc.code) {
					t.Fatalf("%s: %v", statement, err)
				}
				var coded interface{ Code() int }
				if !errors.As(err, &coded) || coded.Code() != 1811 {
					t.Fatalf("want SQLITE_CONSTRAINT_TRIGGER, got %v", err)
				}
				wantScalar(t, db, "SELECT count(*) FROM "+tc.table, before)
			}
		})
	}
}

func TestBootstrapFailureCleanupAndProbe(t *testing.T) {
	_, err := Bootstrap(context.Background(), BootstrapOptions{})
	storageError(t, err)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "objects"), []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = Bootstrap(context.Background(), BootstrapOptions{DataDir: dir})
	storageError(t, err)
	if _, err := os.Stat(filepath.Join(dir, "runtime.sqlite")); !os.IsNotExist(err) {
		t.Fatal("database opened before directory validation")
	}
	lock, err := acquireInstanceLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	lock.Release()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = Bootstrap(ctx, BootstrapOptions{DataDir: t.TempDir()})
	storageError(t, err)
	dir = t.TempDir()
	b, err := Bootstrap(context.Background(), BootstrapOptions{DataDir: dir, BackupProbePath: filepath.Join(dir, "backups", "probe.sqlite")})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if !b.Probe.BackupAPIAvailable {
		t.Fatal("backup probe not performed")
	}
}

func TestRecoveryTransactionRollback(t *testing.T) {
	dir := t.TempDir()
	b := bootTest(t, dir)
	runtimeFixtures(t, b.DB)
	execTest(t, b.DB, `INSERT INTO runtime_audit(id,principal_id,action,subject_id,details_json,created_at) VALUES('AUD-BOOT-2-SESSION-S1','system','collision','S1','{}','now')`)
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := Bootstrap(context.Background(), BootstrapOptions{DataDir: dir})
	if got != nil {
		got.Close()
	}
	storageError(t, err)
	db, err := Open(context.Background(), OpenOptions{Path: filepath.Join(dir, "runtime.sqlite")})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	wantScalar(t, db, "SELECT value FROM system_meta WHERE key='service_generation'", "1")
	wantScalar(t, db, "SELECT state FROM runs WHERE id='running'", "running")
	wantScalar(t, db, "SELECT epoch FROM task_leases", "7")
	wantScalar(t, db, "SELECT count(*) FROM runtime_audit", "1")
	wantScalar(t, db, "SELECT count(*) FROM admin_sessions WHERE revoked_at IS NULL", "1")
}

func TestInstanceLockProcessCrash(t *testing.T) {
	if dir := os.Getenv("XINGHE_LOCK_TEST_DIR"); dir != "" {
		b, err := Bootstrap(context.Background(), BootstrapOptions{DataDir: dir})
		if err != nil {
			t.Fatal(err)
		}
		defer b.Close()
		fmt.Println("LOCK_READY")
		var input [1]byte
		_, _ = os.Stdin.Read(input[:])
		return
	}
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestInstanceLockProcessCrash$")
	cmd.Env = append(os.Environ(), "XINGHE_LOCK_TEST_DIR="+dir)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waited := false
	defer func() {
		if !waited {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	ready := make(chan bool, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			if scanner.Text() == "LOCK_READY" {
				ready <- true
				return
			}
		}
		ready <- false
	}()
	select {
	case ok := <-ready:
		if !ok {
			t.Fatal("child failed before lock")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("child startup timed out")
	}
	b, err := Bootstrap(context.Background(), BootstrapOptions{DataDir: dir})
	if b != nil {
		b.Close()
	}
	storageError(t, err)
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	waited = true
	next := bootTest(t, dir)
	if next.ServiceGeneration != 2 {
		t.Fatal(next.ServiceGeneration)
	}
}

func TestMigrationAndSeedRollback(t *testing.T) {
	t.Run("migration", func(t *testing.T) {
		db := testDB(t)
		execTest(t, db, "CREATE TABLE roles (sentinel TEXT)")
		if err := migrate(context.Background(), db); err == nil {
			t.Fatal("expected DDL conflict")
		}
		wantScalar(t, db, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'", "1")
		wantScalar(t, db, "SELECT count(*) FROM sqlite_master WHERE name='schema_migrations'", "0")
	})
	t.Run("seed", func(t *testing.T) {
		db := testDB(t)
		if err := migrate(context.Background(), db); err != nil {
			t.Fatal(err)
		}
		execTest(t, db, `INSERT INTO changes VALUES('CH-SEED-ROLE-reviewer','system','conflict','role','reviewer','[]','[]','fixture','hash','now')`)
		if err := seed(context.Background(), db); err == nil {
			t.Fatal("expected seed conflict")
		}
		wantScalar(t, db, "SELECT count(*) FROM projects", "0")
		wantScalar(t, db, "SELECT count(*) FROM roles", "0")
		wantScalar(t, db, "SELECT count(*) FROM revisions", "0")
		wantScalar(t, db, "SELECT count(*) FROM changes", "1")
	})
}
