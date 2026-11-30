package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
)

func backupFixture(t *testing.T) (*BackupManager, *BootstrapResult, string) {
	t.Helper()
	root, err := os.MkdirTemp("", "xinghe-p07-")
	if err != nil {
		t.Fatal(err)
	}
	t.Log("retained backup/restore fixture:", root)
	dir := filepath.Join(root, "live")
	b := bootTest(t, dir)
	m, err := NewBackupManager(b.DB, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return m, b, root
}
func backupObject(t *testing.T, dir, body string) BackupFile {
	t.Helper()
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
	if err := os.WriteFile(filepath.Join(dir, "objects", hash), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return BackupFile{SHA256: hash, Size: int64(len(body))}
}
func backupWantError(t *testing.T, err error, code domain.ErrorCode) {
	t.Helper()
	if err == nil || backupError(err) != code {
		t.Fatalf("want %s, got %v", code, err)
	}
}
func TestBackupActiveWALRestore(t *testing.T) {
	ctx := context.Background()
	m, b, root := backupFixture(t)
	runtimeFixtures(t, b.DB)
	token := "private-session-token-p07"
	tokenHash := fmt.Sprintf("%x", sha256.Sum256([]byte(token)))
	execTest(t, b.DB, "UPDATE admin_sessions SET token_hash=?,created_at=? WHERE id='S1'", tokenHash, timestamp())
	leaf := backupObject(t, m.dataDir, "attachment bytes\n")
	nested := backupObject(t, m.dataDir, fmt.Sprintf(`{"files":[{"object_hash":%q,"size":%d}]}`, leaf.SHA256, leaf.Size))
	top := backupObject(t, m.dataDir, fmt.Sprintf(`{"entries":[{"sha256":%q,"size":%d},{"sha256":%q}]}`, nested.SHA256, nested.Size, leaf.SHA256))
	// CamelCase is the current domain DTO serialization; snake_case is the wire format.
	execTest(t, b.DB, `UPDATE tasks SET inputs_json=? WHERE id='T1'`, fmt.Sprintf(`[{"ObjectHash":%q}]`, top.SHA256))
	execTest(t, b.DB, `UPDATE runs SET base_snapshot_hash=?,result_snapshot_hash=? WHERE id='running'`, top.SHA256, top.SHA256)
	if err := auditBackup(ctx, b.DB, "fixture", "admin", "evidence", map[string]any{"object_hash": nested.SHA256}); err != nil {
		t.Fatal(err)
	}
	// Establish a real read snapshot to keep the writer's changes in WAL.
	conn, err := b.DB.readConn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err = conn.ExecContext(ctx, "BEGIN"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err = conn.QueryRowContext(ctx, "SELECT count(*) FROM tasks").Scan(&n); err != nil {
		t.Fatal(err)
	}
	defer conn.ExecContext(ctx, "ROLLBACK")
	var writes atomic.Int64
	stop := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		for {
			select {
			case <-stop:
				done <- nil
				return
			default:
			}
			_, e := b.DB.write.ExecContext(ctx, "UPDATE projects SET name=? WHERE id='P-inbox'", fmt.Sprint(writes.Add(1)))
			if e != nil {
				done <- e
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()
	manifest, err := m.CreateBackup(ctx, "online", "admin", "WAL consistency drill")
	close(stop)
	if e := <-done; e != nil {
		t.Fatal(e)
	}
	if err != nil {
		t.Fatal(err)
	}
	if writes.Load() == 0 || len(manifest.Objects) != 3 || manifest.ManifestHash != manifestDigest(manifest) {
		t.Fatalf("bad backup: %+v writes=%d", manifest, writes.Load())
	}
	for i := 1; i < len(manifest.Objects); i++ {
		if manifest.Objects[i-1].SHA256 >= manifest.Objects[i].SHA256 {
			t.Fatal("unsorted closure")
		}
	}
	pkg := filepath.Join(m.dataDir, "backups", "online")
	if err = verifyBackupFile(ctx, filepath.Join(pkg, "runtime.sqlite"), manifest.Database); err != nil {
		t.Fatal(err)
	}
	for _, f := range manifest.Objects {
		if err = verifyBackupFile(ctx, filepath.Join(pkg, "objects", f.SHA256), f); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"manifest.json", "runtime.sqlite"} {
		raw, e := os.ReadFile(filepath.Join(pkg, name))
		if e != nil {
			t.Fatal(e)
		}
		if strings.Contains(string(raw), token) {
			t.Fatal("plaintext credential leaked")
		}
	}
	for _, sidecar := range []string{"runtime.sqlite-wal", "runtime.sqlite-shm", "bootstrap.credential"} {
		if _, e := os.Stat(filepath.Join(pkg, sidecar)); !os.IsNotExist(e) {
			t.Fatal("unexpected backup artifact", sidecar, e)
		}
	}
	before, err := hashBackupFile(ctx, filepath.Join(m.dataDir, "runtime.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(root, "restored 中文")
	result, err := m.RestoreBackup(ctx, "online", destination, true, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "completed" || result.ServiceGeneration != manifest.ServiceGeneration+1 {
		t.Fatal(result)
	}
	if err = verifyBackupFile(ctx, filepath.Join(m.dataDir, "runtime.sqlite"), before); err != nil {
		t.Fatal("original main database changed", err)
	}
	db, err := Open(ctx, OpenOptions{Path: filepath.Join(destination, "runtime.sqlite")})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	wantScalar(t, db, "PRAGMA integrity_check", "ok")
	wantScalar(t, db, "SELECT count(*) FROM pragma_foreign_key_check", "0")
	wantScalar(t, db, "SELECT count(*) FROM tasks", "1")
	wantScalar(t, db, "SELECT raw_markdown FROM revisions WHERE id='REV-SEED-PROJECT-INBOX-1'", inboxMarkdown)
	wantScalar(t, db, "SELECT state FROM runs WHERE id='running'", "unknown")
	wantScalar(t, db, "SELECT epoch FROM task_leases WHERE task_id='T1'", "8")
	wantScalar(t, db, "SELECT count(*) FROM task_leases WHERE run_id IS NULL AND member_id IS NULL", "1")
	wantScalar(t, db, "SELECT count(*) FROM workdir_locks WHERE run_id='running' AND released_at IS NULL", "1")
	wantScalar(t, db, "SELECT count(*) FROM runtime_audit WHERE action='restore_completed'", "1")
	_, err = db.VerifyAdminSession(ctx, tokenHash, time.Now())
	backupWantError(t, err, domain.ErrUnauthorized)
	_, err = db.Transact(ctx, domain.CommandContext{}, func(r TxRepository) error {
		return r.CheckFence(domain.Fence{TaskID: "T1", RunID: "running", MemberID: "M1", LeaseEpoch: 7, ServiceGeneration: 1})
	})
	backupWantError(t, err, domain.ErrLeaseLost)
	for _, f := range manifest.Objects {
		if err = verifyBackupFile(ctx, filepath.Join(destination, "objects", f.SHA256), f); err != nil {
			t.Fatal(err)
		}
	}
	wantScalar(t, b.DB, "SELECT count(*) FROM runtime_audit WHERE action='restore_completed'", "1")
	wantScalar(t, b.DB, "SELECT state FROM runs WHERE id='running'", "running")
	if _, err = b.DB.VerifyAdminSession(ctx, tokenHash, time.Now()); err != nil {
		t.Fatal("live session changed", err)
	}
	job, err := m.GetBackup(ctx, "online")
	if err != nil || job.Status != "completed" || job.ManifestHash != manifest.ManifestHash {
		t.Fatal(job, err)
	}
	jobs, err := m.ListBackups(ctx)
	if err != nil || len(jobs) != 1 {
		t.Fatal(jobs, err)
	}
}

func TestBackupMissingCorruptObjectsRetained(t *testing.T) {
	for _, kind := range []string{"missing", "corrupt", "size"} {
		t.Run(kind, func(t *testing.T) {
			m, b, _ := backupFixture(t)
			ctx := context.Background()
			hash := fmt.Sprintf("%x", sha256.Sum256([]byte("original")))
			details := map[string]any{"object_hash": hash, "size": int64(8)}
			code := domain.ErrObjectMissing
			if kind != "missing" {
				body := "original"
				if kind == "corrupt" {
					body = "tampered"
				} else {
					details["size"] = 9
				}
				if err := os.WriteFile(filepath.Join(m.dataDir, "objects", hash), []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
				code = domain.ErrIntegrityError
			}
			if err := auditBackup(ctx, b.DB, "fixture", "admin", "evidence", details); err != nil {
				t.Fatal(err)
			}
			_, err := m.CreateBackup(ctx, "failed", "admin", "negative case")
			backupWantError(t, err, code)
			if _, err = os.Stat(filepath.Join(m.dataDir, "backups", "failed", "runtime.sqlite")); err != nil {
				t.Fatal("failed database not retained", err)
			}
			if _, err = os.Stat(filepath.Join(m.dataDir, "backups", "failed", "manifest.json")); !os.IsNotExist(err) {
				t.Fatal("failed backup marked completed", err)
			}
			job, err := m.GetBackup(ctx, "failed")
			if err != nil || job.Status != "failed" || len(job.Errors) != 1 || job.Errors[0] != code {
				t.Fatal(job, err)
			}
			wantScalar(t, b.DB, "SELECT count(*) FROM runtime_audit WHERE action='backup_failed'", "1")
		})
	}
}

func TestRestoreRejectsTamperingAndDestinations(t *testing.T) {
	for _, kind := range []string{"object", "database", "manifest", "closure", "missing", "confirm", "empty", "same", "nested", "parent", "backup", "nonempty"} {
		t.Run(kind, func(t *testing.T) {
			m, b, root := backupFixture(t)
			ctx := context.Background()
			obj := backupObject(t, m.dataDir, "evidence")
			if err := auditBackup(ctx, b.DB, "fixture", "admin", "evidence", map[string]any{"object_hash": obj.SHA256}); err != nil {
				t.Fatal(err)
			}
			manifest, err := m.CreateBackup(ctx, "safe", "admin", "negative restore")
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(m.dataDir, "backups", "safe")
			dst := filepath.Join(root, "target")
			confirm := true
			code := domain.ErrInvalidRequest
			switch kind {
			case "object":
				if err = os.WriteFile(filepath.Join(dir, "objects", obj.SHA256), []byte("tampered"), 0600); err != nil {
					t.Fatal(err)
				}
				code = domain.ErrIntegrityError
			case "database": // Append corruption to this isolated test backup; never delete or truncate it.
				f, e := os.OpenFile(filepath.Join(dir, "runtime.sqlite"), os.O_WRONLY|os.O_APPEND, 0600)
				if e != nil {
					t.Fatal(e)
				}
				_, e = f.WriteString("tampered")
				if e != nil {
					t.Fatal(e)
				}
				if e = f.Close(); e != nil {
					t.Fatal(e)
				}
				code = domain.ErrIntegrityError
			case "manifest":
				manifest.Reason = "tampered"
				raw, _ := json.Marshal(manifest)
				if err = os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0600); err != nil {
					t.Fatal(err)
				}
				code = domain.ErrIntegrityError
			case "closure":
				manifest.Objects = []BackupFile{}
				manifest.ManifestHash = manifestDigest(manifest)
				raw, _ := json.Marshal(manifest)
				if err = os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0600); err != nil {
					t.Fatal(err)
				}
				code = domain.ErrIntegrityError
			case "missing": // Move a test object aside, retaining its bytes for inspection.
				if err = os.Rename(filepath.Join(dir, "objects", obj.SHA256), filepath.Join(dir, "saved-object")); err != nil {
					t.Fatal(err)
				}
				code = domain.ErrObjectMissing
			case "confirm":
				confirm = false
			case "empty":
				dst = ""
			case "same":
				dst = m.dataDir
			case "nested":
				dst = filepath.Join(m.dataDir, "nested")
			case "parent":
				dst = root
			case "backup":
				dst = dir
			case "nonempty":
				if err = os.Mkdir(dst, 0700); err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(filepath.Join(dst, "keep"), []byte("keep"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			_, err = m.RestoreBackup(ctx, "safe", dst, confirm, "admin")
			backupWantError(t, err, code)
			wantScalar(t, b.DB, "SELECT count(*) FROM runtime_audit WHERE action='restore_failed'", "1")
			if strings.HasPrefix(dst, filepath.Join(root, "target")) {
				if _, err = os.Stat(filepath.Join(dst, "runtime.sqlite")); !os.IsNotExist(err) {
					t.Fatal("invalid restore initialized target", err)
				}
			}
		})
	}
}

func TestBackupNeverOverwritesAndCommandReplay(t *testing.T) {
	m, b, root := backupFixture(t)
	ctx := context.Background()
	first, err := m.CreateBackup(ctx, "existing", "admin", "first")
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.CreateBackup(ctx, "existing", "admin", "second")
	backupWantError(t, err, domain.ErrInvalidRequest)
	original, err := m.readManifest("existing")
	if err != nil || original.ManifestHash != first.ManifestHash {
		t.Fatal("existing manifest overwritten", err)
	}
	cmd := domain.CommandContext{PrincipalID: "admin", IdempotencyKey: "request", RequestSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("request")))}
	job, err := m.RequestBackup(ctx, cmd, "request")
	if err != nil {
		t.Fatal(err)
	}
	again, err := m.RequestBackup(ctx, cmd, "request")
	if err != nil || again.JobID != job.JobID {
		t.Fatal(again, err)
	}
	m.jobs.Wait()
	// Reconstruct manager to prove the response is persisted, not held in RAM.
	other, err := NewBackupManager(b.DB, m.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	again, err = other.RequestBackup(ctx, cmd, "request")
	if err != nil || again.JobID != job.JobID {
		t.Fatal(again, err)
	}
	cmd.RequestSHA256 = strings.Repeat("a", 64)
	_, err = other.RequestBackup(ctx, cmd, "different")
	backupWantError(t, err, domain.ErrIdempotencyConflict)
	cmd.IdempotencyKey = "restore"
	dst := filepath.Join(root, "restore")
	r, err := other.RestoreBackupCommand(ctx, cmd, job.JobID, dst, true)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := other.RestoreBackupCommand(ctx, cmd, job.JobID, dst, true)
	if err != nil || r != replay {
		t.Fatal(r, replay, err)
	}
	wantScalar(t, b.DB, "SELECT count(*) FROM runtime_audit WHERE action='restore_started'", "1")
}

func TestBackupAllReferenceColumnsAndSnapshotAuthority(t *testing.T) {
	m, b, _ := backupFixture(t)
	ctx := context.Background()
	runtimeFixtures(t, b.DB)
	expected := map[string]bool{}
	ref := func(label string) string {
		obj := backupObject(t, m.dataDir, label)
		expected[obj.SHA256] = true
		return fmt.Sprintf(`{"object_hash":%q}`, obj.SHA256)
	}
	hash := func(label string) string {
		obj := backupObject(t, m.dataDir, label)
		expected[obj.SHA256] = true
		return obj.SHA256
	}
	execTest(t, b.DB, `INSERT INTO revisions(id,doc_type,doc_id,rev_num,structured_json,raw_markdown,content_sha256,spec_revision,change_id,created_at) VALUES('R-extra','project','P-inbox',2,?,'history',?,1,'CH-SEED-PROJECT-INBOX',?)`, ref("revision"), strings.Repeat("a", 64), timestamp())
	execTest(t, b.DB, `UPDATE tasks SET inputs_json=?,block_evidence_refs_json=? WHERE id='T1'`, ref("task-inputs"), ref("task-evidence"))
	execTest(t, b.DB, `UPDATE runs SET context_refs_json=?,filter_policy_json=?,base_snapshot_hash=?,result_snapshot_hash=? WHERE id='running'`, ref("run-context"), ref("run-filter"), hash("run-base"), hash("run-result"))
	execTest(t, b.DB, `INSERT INTO submissions(id,task_id,task_revision_id,spec_revision,appointment_revision_id,run_id,member_id,lease_epoch,outcome,input_refs_json,report_revision_id,artifact_refs_json,filter_policy_json,base_snapshot_hash,result_snapshot_hash,patch_object_hash,submitted_by,change_id,created_at) VALUES('SUB','T1','REV-SEED-PROJECT-INBOX-1',1,'REV-SEED-ROLE-implementer-1','running','M1',7,'completed',?,'R-extra',?,?,?,?,?,'admin','CH-SEED-PROJECT-INBOX',?)`, ref("submission-input"), ref("submission-artifact"), ref("submission-filter"), hash("submission-base"), hash("submission-result"), hash("submission-patch"), timestamp())
	execTest(t, b.DB, `INSERT INTO changes VALUES('CH-extra','admin','test','task','T1',?,?,'fixture','hash',?)`, ref("change-before"), ref("change-after"), timestamp())
	execTest(t, b.DB, `INSERT INTO messages(id,task_id,sender_type,sender_id,target_type,target_id,kind,body,refs_json,created_at) VALUES('MSG','T1','admin','admin','member','M1','supplement','body',?,?)`, ref("message"), timestamp())
	execTest(t, b.DB, `INSERT INTO run_events VALUES('running',1,'report',?,?,?)`, ref("event"), strings.Repeat("b", 64), timestamp())
	execTest(t, b.DB, `INSERT INTO quota_pools(id,name,provider,kind,unit,measurement,version) VALUES('Q','quota','provider','budget','tokens','unknown',1)`)
	execTest(t, b.DB, `INSERT INTO usage_records(id,pool_id,cause_id,kind,unit,evidence_json,created_at) VALUES('U','Q','cause','report','tokens',?,?)`, ref("usage"), timestamp())
	var details any
	if err := json.Unmarshal([]byte(ref("audit")), &details); err != nil {
		t.Fatal(err)
	}
	if err := auditBackup(ctx, b.DB, "fixture", "admin", "evidence", details); err != nil {
		t.Fatal(err)
	}
	execTest(t, b.DB, `INSERT INTO task_drafts(id,project_id,draft_json,version,status,created_by,updated_at) VALUES('D','P-inbox',?,1,'editing','admin',?)`, ref("draft"), timestamp())
	execTest(t, b.DB, `INSERT INTO assistant_action_drafts(id,policy_version,kind,status,action,payload_json,base_refs_json,version,created_at) VALUES('A',1,'action_proposal','pending_confirm','test',?,?,1,?)`, ref("assistant-payload"), ref("assistant-base"), timestamp())
	execTest(t, b.DB, `INSERT INTO outbox_events(cause_id,topic,event_type,aggregate_type,aggregate_id,payload_json,created_at) VALUES('event','sse_broadcast','test','task','T1',?,?)`, ref("outbox"), timestamp())
	manifest, err := m.CreateBackup(ctx, "all-columns", "admin", "reference coverage")
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest.Objects) != len(expected) {
		t.Fatalf("objects=%d want=%d", len(manifest.Objects), len(expected))
	}
	for _, o := range manifest.Objects {
		if !expected[o.SHA256] {
			t.Fatal("unexpected reference", o)
		}
	}
	// A missing reference added to the live DB after the snapshot cannot change
	// that snapshot's closure or prevent its successful restoration.
	if err = auditBackup(ctx, b.DB, "late", "admin", "evidence", map[string]string{"object_hash": strings.Repeat("c", 64)}); err != nil {
		t.Fatal(err)
	}
	snapshot, err := inspectBackupDB(ctx, filepath.Join(m.dataDir, "backups", "all-columns", "runtime.sqlite"), &BackupManifest{})
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	objects, err := backupClosure(ctx, snapshot, filepath.Join(m.dataDir, "objects"))
	if err != nil || len(objects) != len(expected) {
		t.Fatal(objects, err)
	}
}

func TestBackupInterruptedJobAndEmptyDestination(t *testing.T) {
	m, b, root := backupFixture(t)
	ctx := context.Background()
	if err := auditBackup(ctx, b.DB, "interrupted", "admin", "backup_started", map[string]int64{"service_generation": 0}); err != nil {
		t.Fatal(err)
	}
	job, err := m.GetBackup(ctx, "interrupted")
	if err != nil || job.Status != "failed" || len(job.Errors) != 1 {
		t.Fatal(job, err)
	}
	if _, err = m.CreateBackup(ctx, "empty-target", "admin", "empty target"); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(root, "empty")
	if err = os.Mkdir(dst, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err = m.RestoreBackup(ctx, "empty-target", dst, true, "admin"); err != nil {
		t.Fatal(err)
	}
}

func TestRestorePathAliasesAndTraversal(t *testing.T) {
	m, _, root := backupFixture(t)
	ctx := context.Background()
	if _, err := m.CreateBackup(ctx, "safe", "admin", "path guards"); err != nil {
		t.Fatal(err)
	}
	paths := []string{filepath.Join(m.dataDir, "objects", ".."), filepath.Join(m.dataDir, "backups", "safe", "nested"), filepath.Join(m.dataDir, "..")}
	for _, dst := range paths {
		_, err := m.RestoreBackup(ctx, "safe", dst, true, "admin")
		backupWantError(t, err, domain.ErrInvalidRequest)
	}
	if _, err := m.CreateBackup(ctx, "../escape", "admin", "invalid"); err == nil {
		t.Fatal("backup traversal accepted")
	}
	if _, err := m.GetBackup(ctx, "../escape"); err == nil {
		t.Fatal("query traversal accepted")
	}
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(m.dataDir, alias); err != nil {
		t.Log("symlink creation unavailable; lexical containment tested:", err)
		return
	}
	for _, dst := range []string{alias, filepath.Join(alias, "new")} {
		_, err := m.RestoreBackup(ctx, "safe", dst, true, "admin")
		backupWantError(t, err, domain.ErrInvalidRequest)
	}
}
