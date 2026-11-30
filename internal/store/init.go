package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/brianuuuu/xinghe/internal/domain"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type BootstrapOptions struct {
	DataDir         string
	BackupProbePath string
}

type BootstrapResult struct {
	DB                   *DB
	Lock                 *InstanceLock
	ServiceGeneration    int64
	InitCompletedAt      time.Time
	UnknownRunsRecovered int
	Probe                SQLiteProbeReport
	closeOnce            sync.Once
	closeErr             error
}

// Close closes all SQLite handles before relinquishing exclusive ownership.
func (b *BootstrapResult) Close() error {
	if b == nil {
		return nil
	}
	b.closeOnce.Do(func() {
		if b.DB != nil {
			b.closeErr = b.DB.Close()
		}
		b.closeErr = errors.Join(b.closeErr, b.Lock.Release())
	})
	return b.closeErr
}

func Bootstrap(ctx context.Context, opts BootstrapOptions) (*BootstrapResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, unavailable("bootstrap cancelled", err)
	}
	lock, err := acquireInstanceLock(opts.DataDir)
	if err != nil {
		return nil, err
	}
	return bootstrapLocked(ctx, opts, lock)
}

// bootstrapLocked takes ownership of a lock already reserved by restore.
func bootstrapLocked(ctx context.Context, opts BootstrapOptions, lock *InstanceLock) (*BootstrapResult, error) {
	var err error
	b := &BootstrapResult{Lock: lock}
	success := false
	defer func() {
		if !success {
			_ = b.Close()
		}
	}()
	for _, name := range []string{"objects", "exports", "drafts", "logs", "backups"} {
		if err := writableDirectory(filepath.Join(opts.DataDir, name)); err != nil {
			return nil, err
		}
	}
	b.DB, err = Open(ctx, OpenOptions{Path: filepath.Join(opts.DataDir, "runtime.sqlite"), BackupProbePath: opts.BackupProbePath})
	if err != nil {
		return nil, err
	}
	if err := migrate(ctx, b.DB); err != nil {
		return nil, err
	}
	if err := seed(ctx, b.DB); err != nil {
		return nil, err
	}
	if err := recoverGeneration(ctx, b); err != nil {
		return nil, err
	}
	b.Probe = b.DB.Probe()
	success = true
	return b, nil
}

func writableDirectory(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return unavailable("create runtime directory", err)
	}
	f, err := os.CreateTemp(path, ".write-probe-*")
	if err != nil {
		return unavailable("runtime directory is not writable", err)
	}
	_, writeErr := f.Write([]byte("xinghe"))
	err = errors.Join(writeErr, f.Sync(), f.Close())
	// This is only our newly created probe, never a database or user artifact.
	err = errors.Join(err, os.Remove(f.Name()))
	if err != nil {
		return unavailable("verify runtime directory writes", err)
	}
	return nil
}

const inboxMarkdown = "---\nschema_version: 1\ndocument_type: project\nproject_id: P-inbox\nname: 收件箱\n---\n\n# 收件箱\n\n接收尚未归属具体项目的任务，由管理员整理与分配。\n"

func seed(ctx context.Context, db *DB) error {
	return immediate(ctx, db, func(c *sql.Conn) error {
		now := time.Now().UTC().Format(time.RFC3339)
		var exists int
		if err := c.QueryRowContext(ctx, "SELECT count(*) FROM projects WHERE id='P-inbox'").Scan(&exists); err != nil {
			return unavailable("inspect inbox", err)
		}
		if exists == 0 {
			if err := seedRevision(ctx, c, "project", "P-inbox", "收件箱", "PROJECT-INBOX", inboxMarkdown, now); err != nil {
				return err
			}
			if _, err := c.ExecContext(ctx, "INSERT INTO projects(id,name,is_inbox,archived,current_revision_id,current_revision,created_at,updated_at) VALUES('P-inbox','收件箱',1,0,'REV-SEED-PROJECT-INBOX-1',1,?,?)", now, now); err != nil {
				return unavailable("seed inbox", err)
			}
		}
		for _, role := range seedRoles {
			if err := c.QueryRowContext(ctx, "SELECT count(*) FROM roles WHERE id=?", role.id).Scan(&exists); err != nil {
				return unavailable("inspect role", err)
			}
			if exists != 0 {
				continue
			}
			if err := seedRevision(ctx, c, "role", role.id, role.name, "ROLE-"+role.id, role.markdown, now); err != nil {
				return err
			}
			if _, err := c.ExecContext(ctx, "INSERT INTO roles(id,name,current_revision_id,current_revision,archived) VALUES(?,?,?,1,0)", role.id, role.name, "REV-SEED-ROLE-"+role.id+"-1"); err != nil {
				return unavailable("seed role", err)
			}
		}
		if _, err := c.ExecContext(ctx, "INSERT INTO assistant_policies(id,member_id,appointment_revision_id,level,version,updated_at) VALUES(1,NULL,NULL,'L1',1,?) ON CONFLICT(id) DO NOTHING", now); err != nil {
			return unavailable("seed assistant policy", err)
		}
		for _, consumer := range []string{"exporter", "sse", "runtime_wakeup"} {
			if _, err := c.ExecContext(ctx, "INSERT INTO outbox_cursors(consumer,last_seq,updated_at) VALUES(?,0,?) ON CONFLICT(consumer) DO NOTHING", consumer, now); err != nil {
				return unavailable("seed outbox cursor", err)
			}
		}
		return nil
	})
}

func seedRevision(ctx context.Context, c *sql.Conn, kind, id, name, suffix, markdown, now string) error {
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(markdown)))
	changeID, revisionID := "CH-SEED-"+suffix, "REV-SEED-"+suffix+"-1"
	content := domain.RevisionContent{}
	created, err := time.Parse(time.RFC3339Nano, now)
	if err != nil {
		return err
	}
	if kind == "project" {
		content.Project = &domain.Project{ID: domain.ProjectID(id), Name: name, IsInbox: true, CurrentRevisionID: domain.RevisionID(revisionID), CurrentRevision: 1, CreatedAt: created, UpdatedAt: created, Goal: "接收尚未归属具体项目的任务，由管理员整理与分配。"}
	}
	if kind == "role" {
		content.Role = &domain.Role{ID: domain.RoleID(id), Name: name, CurrentRevisionID: domain.RevisionID(revisionID), CurrentRevision: 1, Responsibilities: seedSection(markdown, "职责"), Principles: seedSection(markdown, "工作原则"), Boundaries: seedSection(markdown, "权限边界")}
	}
	structured, err := json.Marshal(content)
	if err != nil {
		return integrity("encode seed document", err)
	}
	after, _ := json.Marshal([]string{revisionID})
	if _, err := c.ExecContext(ctx, "INSERT INTO changes(id,principal_id,action,entity_type,entity_id,before_refs_json,after_refs_json,reason,request_sha256,created_at) VALUES(?,'system','seed',?,?,'[]',?,'冷启动默认文档',?,?)", changeID, kind, id, string(after), hash, now); err != nil {
		return unavailable("seed change", err)
	}
	if _, err := c.ExecContext(ctx, "INSERT INTO revisions(id,doc_type,doc_id,rev_num,structured_json,raw_markdown,content_sha256,spec_revision,change_id,created_at) VALUES(?,?,?,1,?,?,?,1,?,?)", revisionID, kind, id, string(structured), markdown, hash, changeID, now); err != nil {
		return unavailable("seed revision", err)
	}
	return nil
}

func recoverGeneration(ctx context.Context, b *BootstrapResult) error {
	return immediate(ctx, b.DB, func(c *sql.Conn) error {
		var previous string
		err := c.QueryRowContext(ctx, "SELECT value FROM system_meta WHERE key='service_generation'").Scan(&previous)
		generation := int64(0)
		if err == nil {
			generation, err = strconv.ParseInt(previous, 10, 64)
			if err != nil || generation < 1 || generation == math.MaxInt64 {
				return integrity("invalid service generation", err)
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return unavailable("read service generation", err)
		}
		generation++
		now := time.Now().UTC().Truncate(time.Second)
		timestamp := now.Format(time.RFC3339)
		if _, err := c.ExecContext(ctx, "INSERT INTO system_meta(key,value) VALUES('service_generation',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", strconv.FormatInt(generation, 10)); err != nil {
			return unavailable("advance generation", err)
		}
		// Audit every affected identity before changing it, in the same transaction.
		if _, err := c.ExecContext(ctx, `INSERT INTO runtime_audit(id,run_id,principal_id,action,subject_id,details_json,created_at)
   SELECT 'AUD-BOOT-' || ? || '-RUN-' || id,id,'system','recover_run_unknown',id,json_object('previous_state',state,'previous_generation',service_generation,'service_generation',?),?
   FROM runs WHERE service_generation < ? AND state IN ('starting','running','stopping','blocked')`, generation, generation, timestamp, generation); err != nil {
			return unavailable("audit recovered runs", err)
		}
		result, err := c.ExecContext(ctx, "UPDATE runs SET state='unknown',last_error_code='run_unknown' WHERE service_generation < ? AND state IN ('starting','running','stopping','blocked')", generation)
		if err != nil {
			return unavailable("recover old runs", err)
		}
		count, err := result.RowsAffected()
		if err != nil {
			return unavailable("count recovered runs", err)
		}
		// Queued runs remain queued in their old generation, awaiting explicit review.
		// Workdir locks are deliberately retained, including locks of unknown runs.
		if _, err := c.ExecContext(ctx, "UPDATE task_leases SET run_id=NULL,member_id=NULL,expires_at=NULL,epoch=epoch+1,service_generation=? WHERE service_generation < ?", generation, generation); err != nil {
			return unavailable("invalidate old leases", err)
		}
		if _, err := c.ExecContext(ctx, `INSERT INTO runtime_audit(id,principal_id,action,subject_id,details_json,created_at)
   SELECT 'AUD-BOOT-' || ? || '-SESSION-' || id,'system','revoke_admin_session',id,json_object('previous_generation',service_generation,'service_generation',?),?
   FROM admin_sessions WHERE revoked_at IS NULL AND service_generation < ?`, generation, generation, timestamp, generation); err != nil {
			return unavailable("audit revoked sessions", err)
		}
		if _, err := c.ExecContext(ctx, "UPDATE admin_sessions SET revoked_at=? WHERE revoked_at IS NULL AND service_generation < ?", timestamp, generation); err != nil {
			return unavailable("revoke old sessions", err)
		}
		if _, err := c.ExecContext(ctx, "INSERT INTO system_meta(key,value) VALUES('init_completed_at',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", timestamp); err != nil {
			return unavailable("record initialization", err)
		}
		b.ServiceGeneration, b.InitCompletedAt, b.UnknownRunsRecovered = generation, now, int(count)
		return nil
	})
}

func seedSection(raw, heading string) string {
	_, body, ok := strings.Cut(raw, "## "+heading+"\n")
	if !ok {
		return ""
	}
	body, _, _ = strings.Cut(body, "\n## ")
	return strings.TrimSpace(body)
}
