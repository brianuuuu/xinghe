package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"modernc.org/sqlite"
)

type BackupFile struct {
	Path   string `json:"path,omitempty"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}
type BackupManifest struct {
	SchemaVersion     int          `json:"schema_version"`
	BackupID          string       `json:"backup_id"`
	Status            string       `json:"status"`
	Reason            string       `json:"reason"`
	CreatedAt         string       `json:"created_at"`
	VerifiedAt        string       `json:"verified_at"`
	DataFormatVersion string       `json:"data_format_version"`
	ServiceGeneration int64        `json:"service_generation"`
	SQLiteVersion     string       `json:"sqlite_version"`
	SQLiteSourceID    string       `json:"sqlite_source_id"`
	Database          BackupFile   `json:"database"`
	Objects           []BackupFile `json:"objects"`
	ManifestHash      string       `json:"manifest_hash"`
}
type BackupJob struct {
	JobID        string             `json:"job_id"`
	Status       string             `json:"status"`
	Manifest     *BackupManifest    `json:"manifest,omitempty"`
	ManifestHash string             `json:"manifest_hash,omitempty"`
	VerifiedAt   string             `json:"verified_at,omitempty"`
	Errors       []domain.ErrorCode `json:"errors"`
}
type RestoreResult struct {
	JobID             string `json:"job_id"`
	Status            string `json:"status"`
	ServiceGeneration int64  `json:"service_generation"`
}

// Close drains accepted jobs before the composition root closes the live DB.
type BackupManager struct {
	db      *DB
	dataDir string
	mu      sync.Mutex
	closed  bool
	jobs    sync.WaitGroup
}

func NewBackupManager(db *DB, dataDir string) (*BackupManager, error) {
	p, err := canonicalBackupPath(dataDir)
	if err != nil {
		return nil, err
	}
	return &BackupManager{db: db, dataDir: p}, nil
}
func (m *BackupManager) Close() { m.mu.Lock(); m.closed = true; m.mu.Unlock(); m.jobs.Wait() }
func backupIDValid(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}
func backupJobID(prefix string) string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%s-%x", prefix, b)
}
func backupError(err error) domain.ErrorCode {
	var app *domain.AppError
	if errors.As(err, &app) {
		return app.Code
	}
	return domain.ErrStorageUnavailable
}
func auditBackup(ctx context.Context, db *DB, id, principal, action string, details any) error {
	b, err := json.Marshal(details)
	if err != nil {
		return err
	}
	return immediate(ctx, db, func(c *sql.Conn) error {
		_, err := c.ExecContext(ctx, "INSERT INTO runtime_audit(id,principal_id,action,subject_id,details_json,created_at) VALUES(?,?,?,?,?,?)", backupJobID("AUD"), principal, action, id, string(b), timestamp())
		return readError(err)
	})
}
func (m *BackupManager) finishAudit(id, principal, action string, err error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	details := struct {
		Error domain.ErrorCode `json:"error,omitempty"`
	}{}
	if err != nil {
		details.Error = backupError(err)
	}
	return auditBackup(ctx, m.db, id, principal, action, details)
}
func (m *BackupManager) CreateBackup(ctx context.Context, backupID, principalID, reason string) (manifest BackupManifest, err error) {
	if !backupIDValid(backupID) || strings.TrimSpace(reason) == "" || principalID == "" {
		return manifest, problem(domain.ErrInvalidRequest, "backup ID, principal and reason are required")
	}
	createdAt := timestamp()
	generation, err := m.db.ServiceGeneration(ctx)
	if err != nil {
		return manifest, err
	}
	if err = auditBackup(ctx, m.db, backupID, principalID, "backup_started", map[string]any{"service_generation": generation}); err != nil {
		return
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, m.finishAudit(backupID, principalID, "backup_failed", err))
		}
	}()
	dir := filepath.Join(m.dataDir, "backups", backupID)
	if err = makePrivateBackupDir(dir); err != nil {
		return manifest, problem(domain.ErrInvalidRequest, "backup destination must not exist")
	}
	if err = os.Mkdir(filepath.Join(dir, "objects"), 0700); err != nil {
		return
	}
	path := filepath.Join(dir, "runtime.sqlite")
	if err = m.db.BackupDatabase(ctx, path); err != nil {
		return
	}
	snapshot, err := inspectBackupDB(ctx, path, &manifest)
	if err != nil {
		return manifest, err
	}
	defer snapshot.Close()
	manifest.Objects, err = backupClosure(ctx, snapshot, filepath.Join(m.dataDir, "objects"))
	if err != nil {
		return manifest, err
	}
	for _, obj := range manifest.Objects {
		if err = copyBackupFile(ctx, filepath.Join(m.dataDir, "objects", obj.SHA256), filepath.Join(dir, "objects", obj.SHA256), obj); err != nil {
			return manifest, err
		}
	}
	manifest.Database, err = hashBackupFile(ctx, path)
	if err != nil {
		return manifest, err
	}
	manifest.Database.Path = "runtime.sqlite"
	manifest.SchemaVersion = 1
	manifest.BackupID = backupID
	manifest.Status = "completed"
	manifest.Reason = reason
	manifest.CreatedAt = createdAt
	manifest.VerifiedAt = timestamp()
	manifest.ManifestHash = manifestDigest(manifest)
	encoded, _ := json.MarshalIndent(manifest, "", "  ")
	// Publish the manifest before recording completion. Partial artifacts are retained.
	if err = writeBackupFile(filepath.Join(dir, "manifest.pending"), encoded); err != nil {
		return manifest, err
	}
	if err = placeObject(filepath.Join(dir, "manifest.pending"), filepath.Join(dir, "manifest.json")); err != nil {
		return manifest, err
	}
	if err = m.finishAudit(backupID, principalID, "backup_completed", nil); err != nil {
		return manifest, err
	}
	return
}
func manifestDigest(m BackupManifest) string {
	m.ManifestHash = ""
	b, _ := json.Marshal(m)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
func writeBackupFile(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return unavailable("create backup file", err)
	}
	_, err = f.Write(b)
	return errors.Join(err, f.Sync(), f.Close())
}
func hashBackupFile(ctx context.Context, path string) (BackupFile, error) {
	var result BackupFile
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return result, problem(domain.ErrObjectMissing, "backup file is missing")
	}
	if err != nil {
		return result, unavailable("inspect backup file", err)
	}
	if !info.Mode().IsRegular() {
		return result, integrity("backup file is not regular", nil)
	}
	f, err := os.Open(path)
	if err != nil {
		return result, unavailable("read backup file", err)
	}
	defer f.Close()
	h := sha256.New()
	result.Size, err = io.Copy(h, contextReader{ctx, f})
	if err != nil {
		return result, unavailable("hash backup file", err)
	}
	result.SHA256 = fmt.Sprintf("%x", h.Sum(nil))
	return result, nil
}
func verifyBackupFile(ctx context.Context, path string, want BackupFile) error {
	got, err := hashBackupFile(ctx, path)
	if err != nil {
		return err
	}
	if got.SHA256 != want.SHA256 || got.Size != want.Size {
		return integrity("backup file hash or length mismatch", nil)
	}
	return nil
}
func copyBackupFile(ctx context.Context, src, dst string, want BackupFile) error {
	if err := verifyBackupFile(ctx, src, want); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return unavailable("open backup source", err)
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return unavailable("reserve backup destination", err)
	}
	_, err = io.Copy(out, contextReader{ctx, in})
	err = errors.Join(err, out.Sync(), out.Close())
	if err != nil {
		return unavailable("persist backup copy", err)
	}
	return verifyBackupFile(ctx, dst, want)
}

// Immutable read-only connections cannot create sidecars or change the backup.
func inspectBackupDB(ctx context.Context, path string, m *BackupManifest) (*sql.DB, error) {
	connector, err := sqlite.NewConnector(fileDSN(path, "ro") + "&immutable=1")
	if err != nil {
		return nil, integrity("open backup database", err)
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(1)
	fail := func(e error) (*sql.DB, error) { _ = db.Close(); return nil, integrity("invalid backup database", e) }
	rows, err := db.QueryContext(ctx, "PRAGMA integrity_check")
	if err != nil {
		return fail(err)
	}
	count := 0
	for rows.Next() {
		var v string
		if err = rows.Scan(&v); err != nil {
			break
		}
		if v != "ok" {
			err = fmt.Errorf("integrity check failed")
			break
		}
		count++
	}
	err = errors.Join(err, rows.Err(), rows.Close())
	if err != nil || count != 1 {
		return fail(err)
	}
	rows, err = db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return fail(err)
	}
	has := rows.Next()
	err = errors.Join(rows.Err(), rows.Close())
	if err != nil || has {
		return fail(err)
	}
	if err = db.QueryRowContext(ctx, "SELECT sqlite_version(),sqlite_source_id()").Scan(&m.SQLiteVersion, &m.SQLiteSourceID); err != nil {
		return fail(err)
	}
	if err = db.QueryRowContext(ctx, "SELECT value FROM system_meta WHERE key='data_format_version'").Scan(&m.DataFormatVersion); err != nil {
		return fail(err)
	}
	if err = db.QueryRowContext(ctx, "SELECT value FROM system_meta WHERE key='service_generation'").Scan(&m.ServiceGeneration); err != nil || m.ServiceGeneration < 1 {
		return fail(err)
	}
	return db, nil
}

// Fixed SQL covers history, drafts and queued events. Content/request/session
// hashes are not object references and are intentionally excluded.
var backupReferenceQueries = []string{
	"SELECT structured_json FROM revisions",
	"SELECT inputs_json,block_evidence_refs_json FROM tasks",
	"SELECT input_refs_json,artifact_refs_json,filter_policy_json,base_snapshot_hash,result_snapshot_hash,patch_object_hash FROM submissions",
	"SELECT context_refs_json,filter_policy_json,base_snapshot_hash,result_snapshot_hash FROM runs",
	"SELECT before_refs_json,after_refs_json FROM changes",
	"SELECT refs_json FROM messages",
	"SELECT payload_json FROM run_events",
	"SELECT evidence_json FROM usage_records",
	"SELECT details_json FROM runtime_audit",
	"SELECT draft_json FROM task_drafts",
	"SELECT payload_json,base_refs_json FROM assistant_action_drafts",
	"SELECT payload_json FROM outbox_events",
}

func backupClosure(ctx context.Context, db *sql.DB, objectDir string) ([]BackupFile, error) {
	refs := map[string]*int64{}
	add := func(hash string, size *int64) error {
		if err := domain.ValidateSHA256Hex(hash); err != nil {
			return integrity("invalid object reference", err)
		}
		if old, ok := refs[hash]; ok && old != nil && size != nil && *old != *size {
			return integrity("conflicting object lengths", nil)
		}
		if old, ok := refs[hash]; !ok || old == nil {
			refs[hash] = size
		}
		return nil
	}
	var walk func(any) error
	walk = func(v any) error {
		switch x := v.(type) {
		case []any:
			for _, item := range x {
				if err := walk(item); err != nil {
					return err
				}
			}
		case map[string]any:
			var size *int64
			for k, value := range x {
				if strings.EqualFold(k, "size") {
					n, ok := value.(json.Number)
					if ok {
						parsed, err := n.Int64()
						if err != nil || parsed < 0 {
							return integrity("invalid object length", err)
						}
						size = &parsed
					}
				}
			}
			for key, value := range x {
				k := strings.ReplaceAll(strings.ToLower(key), "_", "")
				switch k {
				case "sha256", "objecthash", "basesnapshothash", "resultsnapshothash", "patchobjecthash", "contextmanifesthash":
					if value == nil {
						continue
					}
					hash, ok := value.(string)
					if !ok {
						return integrity("invalid object hash", nil)
					}
					if hash == "" {
						continue
					}
					if err := add(hash, size); err != nil {
						return err
					}
				default:
					if err := walk(value); err != nil {
						return err
					}
				}
			}
		}
		return nil
	}
	parse := func(raw []byte) error {
		var v any
		dec := json.NewDecoder(strings.NewReader(string(raw)))
		dec.UseNumber()
		if err := dec.Decode(&v); err != nil {
			return integrity("invalid reference JSON", err)
		}
		return walk(v)
	}
	for _, q := range backupReferenceQueries {
		rows, err := db.QueryContext(ctx, q)
		if err != nil {
			return nil, integrity("read backup references", err)
		}
		cols, err := rows.Columns()
		if err != nil {
			rows.Close()
			return nil, err
		}
		for rows.Next() {
			values := make([]sql.NullString, len(cols))
			args := make([]any, len(cols))
			for i := range values {
				args[i] = &values[i]
			}
			if err = rows.Scan(args...); err != nil {
				break
			}
			for i, v := range values {
				if !v.Valid || v.String == "" {
					continue
				}
				if strings.HasSuffix(cols[i], "_hash") {
					err = add(v.String, nil)
				} else {
					err = parse([]byte(v.String))
				}
				if err != nil {
					break
				}
			}
			if err != nil {
				break
			}
		}
		err = errors.Join(err, rows.Err(), rows.Close())
		if err != nil {
			return nil, err
		}
	}
	visited := map[string]BackupFile{}
	for {
		pending := []string{}
		for hash := range refs {
			if _, ok := visited[hash]; !ok {
				pending = append(pending, hash)
			}
		}
		if len(pending) == 0 {
			break
		}
		sort.Strings(pending)
		for _, hash := range pending {
			path := filepath.Join(objectDir, hash)
			f, err := hashBackupFile(ctx, path)
			if err != nil {
				return nil, err
			}
			if f.SHA256 != hash {
				return nil, integrity("referenced object hash mismatch", nil)
			}
			if size := refs[hash]; size != nil && f.Size != *size {
				return nil, integrity("referenced object size mismatch", nil)
			}
			visited[hash] = f
			// JSON objects can be snapshot manifests. Non-JSON attachments are leaves.
			b, err := os.ReadFile(path)
			if err != nil {
				return nil, unavailable("read snapshot object", err)
			}
			if json.Valid(b) {
				if err = parse(b); err != nil {
					return nil, err
				}
			}
		}
	}
	result := make([]BackupFile, 0, len(visited))
	for hash, f := range visited {
		if size := refs[hash]; size != nil && *size != f.Size {
			return nil, integrity("recursive reference length mismatch", nil)
		}
		result = append(result, f)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].SHA256 < result[j].SHA256 })
	return result, nil
}

func (m *BackupManager) readManifest(id string) (BackupManifest, error) {
	var v BackupManifest
	if !backupIDValid(id) {
		return v, problem(domain.ErrInvalidRequest, "invalid backup ID")
	}
	path := filepath.Join(m.dataDir, "backups", id, "manifest.json")
	info, err := os.Lstat(path)
	if err != nil {
		return v, err
	}
	if !info.Mode().IsRegular() {
		return v, integrity("invalid manifest file", nil)
	}
	f, err := openObjectFile(context.Background(), path)
	if err != nil {
		return v, err
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		return v, err
	}
	if err = json.Unmarshal(b, &v); err != nil {
		return v, integrity("invalid manifest JSON", err)
	}
	if v.SchemaVersion != 1 || v.BackupID != id || v.Status != "completed" || v.ManifestHash != manifestDigest(v) || v.Database.Path != "runtime.sqlite" || v.VerifiedAt == "" {
		return v, integrity("invalid backup manifest", nil)
	}
	last := ""
	for _, o := range v.Objects {
		if domain.ValidateSHA256Hex(o.SHA256) != nil || o.Size < 0 || o.Path != "" || o.SHA256 <= last {
			return v, integrity("invalid manifest objects", nil)
		}
		last = o.SHA256
	}
	return v, nil
}
func (m *BackupManager) GetBackup(ctx context.Context, id string) (BackupJob, error) {
	job := BackupJob{JobID: id, Errors: []domain.ErrorCode{}}
	if !backupIDValid(id) {
		return job, problem(domain.ErrInvalidRequest, "invalid backup ID")
	}
	var action, details string
	err := m.db.read.QueryRowContext(ctx, "SELECT action,details_json FROM runtime_audit WHERE subject_id=? AND action IN ('backup_queued','backup_started','backup_completed','backup_failed') ORDER BY created_at DESC,id DESC LIMIT 1", id).Scan(&action, &details)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return job, readError(err)
	}
	if action != "" {
		job.Status = strings.TrimPrefix(action, "backup_")
		if job.Status == "started" {
			job.Status = "running"
		}
		var d struct {
			Error      domain.ErrorCode `json:"error"`
			Generation int64            `json:"service_generation"`
		}
		if e := json.Unmarshal([]byte(details), &d); e != nil {
			return job, integrity("invalid backup audit", e)
		}
		if job.Status == "queued" || job.Status == "running" {
			generation, e := m.db.ServiceGeneration(ctx)
			if e != nil {
				return job, e
			}
			if d.Generation != generation {
				job.Status = "failed"
				job.Errors = append(job.Errors, domain.ErrNotReady)
			}
		}
		if d.Error != "" {
			job.Errors = append(job.Errors, d.Error)
		}
	}
	v, e := m.readManifest(id)
	if e == nil {
		job.Manifest = &v
		job.ManifestHash = v.ManifestHash
		job.VerifiedAt = v.VerifiedAt
		job.Status = "completed"
		job.Errors = []domain.ErrorCode{}
	} else if errors.Is(e, os.ErrNotExist) && job.Status == "completed" {
		job.Status = "failed"
		job.Errors = append(job.Errors, domain.ErrIntegrityError)
	} else if !errors.Is(e, os.ErrNotExist) {
		job.Status = "failed"
		job.Errors = append(job.Errors, backupError(e))
	}
	if job.Status == "" {
		return job, problem(domain.ErrNotFound, "backup not found")
	}
	return job, nil
}
func (m *BackupManager) ListBackups(ctx context.Context) ([]BackupJob, error) {
	ids := map[string]bool{}
	rows, err := m.db.read.QueryContext(ctx, "SELECT DISTINCT subject_id FROM runtime_audit WHERE action IN ('backup_queued','backup_started','backup_completed','backup_failed')")
	if err != nil {
		return nil, readError(err)
	}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			break
		}
		ids[id] = true
	}
	err = errors.Join(err, rows.Err(), rows.Close())
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(filepath.Join(m.dataDir, "backups"))
	if err != nil {
		return nil, unavailable("list backups", err)
	}
	for _, entry := range entries {
		if entry.IsDir() && backupIDValid(entry.Name()) {
			ids[entry.Name()] = true
		}
	}
	keys := []string{}
	for id := range ids {
		keys = append(keys, id)
	}
	sort.Strings(keys)
	jobs := make([]BackupJob, 0, len(keys))
	for _, id := range keys {
		job, e := m.GetBackup(ctx, id)
		if e != nil {
			if backupError(e) == domain.ErrNotFound {
				continue
			}
			return nil, e
		}
		jobs = append(jobs, job)
	}
	return jobs, nil
}

// Resolve existing ancestors and nonexistent tails before checking containment.
func canonicalBackupPath(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", problem(domain.ErrInvalidRequest, "directory is required")
	}
	p, err := filepath.Abs(path)
	if err != nil {
		return "", problem(domain.ErrInvalidRequest, "invalid directory")
	}
	tail := []string{}
	base := p
	for {
		_, err = os.Lstat(base)
		if err == nil {
			break
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", unavailable("resolve directory", err)
		}
		parent := filepath.Dir(base)
		if parent == base {
			return "", problem(domain.ErrInvalidRequest, "invalid directory")
		}
		tail = append(tail, filepath.Base(base))
		base = parent
	}
	base, err = resolveBackupExisting(base)
	if err != nil {
		return "", problem(domain.ErrInvalidRequest, "invalid directory alias")
	}
	for i := len(tail) - 1; i >= 0; i-- {
		base = filepath.Join(base, tail[i])
	}
	return filepath.Clean(base), nil
}
func backupPathsOverlap(a, b string) bool {
	if runtime.GOOS == "windows" {
		a = strings.ToLower(a)
		b = strings.ToLower(b)
	}
	contains := func(x, y string) bool {
		rel, err := filepath.Rel(x, y)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	return contains(a, b) || contains(b, a)
}
func (m *BackupManager) restoreDestination(id, destination string, confirm bool) (string, error) {
	if !confirm || !backupIDValid(id) {
		return "", problem(domain.ErrInvalidRequest, "explicit new location confirmation is required")
	}
	dst, err := canonicalBackupPath(destination)
	if err != nil {
		return "", err
	}
	backupDir, err := canonicalBackupPath(filepath.Join(m.dataDir, "backups", id))
	if err != nil {
		return "", err
	}
	if backupPathsOverlap(dst, m.dataDir) || backupPathsOverlap(dst, backupDir) {
		return "", problem(domain.ErrInvalidRequest, "restore requires an independent directory")
	}
	entries, err := os.ReadDir(dst)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", problem(domain.ErrInvalidRequest, "restore destination is unavailable")
	}
	if len(entries) != 0 {
		return "", problem(domain.ErrInvalidRequest, "restore destination must be empty")
	}
	return dst, nil
}
func (m *BackupManager) RestoreBackup(ctx context.Context, id, destination string, confirm bool, principal string) (RestoreResult, error) {
	return m.restoreBackup(ctx, backupJobID("RESTORE"), id, destination, confirm, principal)
}
func (m *BackupManager) restoreBackup(ctx context.Context, jobID, id, destination string, confirm bool, principal string) (result RestoreResult, err error) {
	result.JobID = jobID
	if err = auditBackup(ctx, m.db, result.JobID, principal, "restore_started", struct {
		BackupID string `json:"backup_id"`
	}{id}); err != nil {
		return
	}
	defer func() {
		if err != nil {
			result.Status = "failed"
			err = errors.Join(err, m.finishAudit(result.JobID, principal, "restore_failed", err))
		}
	}()
	dst, err := m.restoreDestination(id, destination, confirm)
	if err != nil {
		return result, err
	}
	v, err := m.readManifest(id)
	if err != nil {
		return result, integrity("restore manifest verification failed", err)
	}
	dir := filepath.Join(m.dataDir, "backups", id)
	path := filepath.Join(dir, "runtime.sqlite")
	if err = verifyBackupFile(ctx, path, v.Database); err != nil {
		return result, err
	}
	var metadata BackupManifest
	snapshot, err := inspectBackupDB(ctx, path, &metadata)
	if err != nil {
		return result, err
	}
	objects, closureErr := backupClosure(ctx, snapshot, filepath.Join(dir, "objects"))
	err = errors.Join(closureErr, snapshot.Close())
	if err != nil {
		return result, err
	}
	if metadata.DataFormatVersion != v.DataFormatVersion || metadata.ServiceGeneration != v.ServiceGeneration {
		return result, integrity("manifest database metadata mismatch", nil)
	}
	if len(objects) != len(v.Objects) {
		return result, integrity("manifest object closure mismatch", nil)
	}
	for i, o := range objects {
		if o != v.Objects[i] {
			return result, integrity("manifest object closure mismatch", nil)
		}
	}
	// Recheck before reservation; every output uses O_EXCL, never replacement.
	dst, err = m.restoreDestination(id, dst, true)
	if err != nil {
		return result, err
	}
	if err = os.MkdirAll(dst, 0700); err != nil {
		return result, err
	}
	lock, err := acquireInstanceLock(dst)
	if err != nil {
		return result, err
	}
	defer lock.Release()
	for _, name := range []string{"objects", "exports", "drafts", "logs", "backups"} {
		if err = os.Mkdir(filepath.Join(dst, name), 0700); err != nil {
			return result, err
		}
	}
	if err = copyBackupFile(ctx, path, filepath.Join(dst, "runtime.sqlite"), v.Database); err != nil {
		return result, err
	}
	for _, o := range objects {
		if err = copyBackupFile(ctx, filepath.Join(dir, "objects", o.SHA256), filepath.Join(dst, "objects", o.SHA256), o); err != nil {
			return result, err
		}
	}
	boot, err := bootstrapLocked(ctx, BootstrapOptions{DataDir: dst}, lock)
	if err != nil {
		return result, err
	}
	result.ServiceGeneration = boot.ServiceGeneration
	err = auditBackup(ctx, boot.DB, result.JobID, principal, "restore_completed", struct {
		BackupID string `json:"backup_id"`
	}{id})
	err = errors.Join(err, boot.Close())
	if err != nil {
		return result, err
	}
	err = m.finishAudit(result.JobID, principal, "restore_completed", nil)
	if err == nil {
		result.Status = "completed"
	}
	return
}
