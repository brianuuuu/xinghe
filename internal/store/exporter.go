package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/brianuuuu/xinghe/internal/domain"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type ExportEntry struct {
	Path       string            `json:"path"`
	RevisionID domain.RevisionID `json:"revision_id,omitempty"`
	SHA256     string            `json:"sha256"`
	Size       int64             `json:"size"`
}
type ExportManifest struct {
	SchemaVersion     int           `json:"schema_version"`
	DataFormatVersion string        `json:"data_format_version"`
	ServiceGeneration int64         `json:"service_generation"`
	LastSeq           int64         `json:"last_seq"`
	Entries           []ExportEntry `json:"entries"`
	ManifestHash      string        `json:"manifest_hash"`
}
type ExportSyncResult struct {
	LastSeq       int64
	ExportedCount int
}
type ExportVerifyResult struct {
	VerifiedCount int
	Tampered      []string
}
type RevisionExporter struct {
	db   *DB
	root string
}

func NewRevisionExporter(db *DB, dataDir string) (*RevisionExporter, error) {
	if db == nil {
		return nil, problem(domain.ErrInvalidRequest, "database required")
	}
	p, e := canonicalBackupPath(dataDir)
	if e != nil {
		return nil, e
	}
	return &RevisionExporter{db: db, root: filepath.Join(p, "exports")}, nil
}
func exportHash(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func exportDigest(m ExportManifest) string {
	m.ManifestHash = ""
	b, _ := json.Marshal(m)
	return exportHash(b)
}
func exportPath(root, rel string) (string, error) {
	if e := domain.ValidateRelativeSafePath(rel); e != nil {
		return "", e
	}
	p := root
	// Reject links at every existing component, including the export root.
	for _, part := range append([]string{""}, strings.Split(rel, "/")...) {
		if part != "" {
			p = filepath.Join(p, part)
		}
		info, e := os.Lstat(p)
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil {
			return "", e
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", integrity("export path contains link", nil)
		}
		resolved, e := canonicalBackupPath(p)
		if e != nil {
			return "", e
		}
		expected, e := filepath.Abs(p)
		if e != nil {
			return "", e
		}
		if !strings.EqualFold(resolved, expected) {
			return "", integrity("export path alias", nil)
		}
	}
	return p, nil
}
func atomicExport(root, rel string, b []byte, replace bool) error {
	path, e := exportPath(root, rel)
	if e != nil {
		return e
	}
	if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".export-*")
	if e != nil {
		return e
	}
	name := f.Name()
	defer os.Remove(name)
	_, e = f.Write(b)
	e = errors.Join(e, f.Sync(), f.Close())
	if e != nil {
		return e
	}
	if replace {
		return replaceExport(name, path)
	}
	return placeObject(name, path)
}
func revisionExportPath(r ReadRepository, v domain.Revision) (string, error) {
	name := fmt.Sprintf("revisions/%04d.md", v.RevNum)
	segment := func(id string) error {
		if !backupIDValid(id) {
			return problem(domain.ErrInvalidRequest, "unsafe export identity")
		}
		return nil
	}
	if e := segment(v.DocID); e != nil {
		return "", e
	}
	var pid domain.ProjectID
	var prefix string
	switch v.DocType {
	case domain.DocTypeProject:
		pid = domain.ProjectID(v.DocID)
		prefix = "projects/" + string(pid)
	case domain.DocTypeProjectDoc:
		if v.Structured.ProjectDoc == nil {
			return "", integrity("missing project document", nil)
		}
		pid = v.Structured.ProjectDoc.ProjectID
		prefix = "projects/" + string(pid) + "/docs/" + v.DocID
	case domain.DocTypeTask, domain.DocTypeReviewTask:
		if v.Structured.Task == nil {
			return "", integrity("missing task content", nil)
		}
		pid = v.Structured.Task.Task.ProjectID
		prefix = "projects/" + string(pid) + "/tasks/" + v.DocID
	case domain.DocTypeRole:
		prefix = "roles/" + v.DocID
	case domain.DocTypeAppointment:
		prefix = "appointments/" + v.DocID
	case domain.DocTypeReport:
		if v.Structured.Report == nil {
			return "", integrity("missing report content", nil)
		}
		sub, e := r.SubmissionByRun(v.Structured.Report.RunID)
		if e != nil {
			return "", e
		}
		if sub == nil || sub.ReportRevisionID != v.ID {
			return "", integrity("report submission missing", nil)
		}
		base, e := r.Revision(sub.TaskRevisionID)
		if e != nil {
			return "", e
		}
		if base.Structured.Task == nil {
			return "", integrity("report task baseline missing", nil)
		}
		pid = base.Structured.Task.Task.ProjectID
		if e = segment(string(sub.TaskID)); e != nil {
			return "", e
		}
		prefix = "projects/" + string(pid) + "/tasks/" + string(sub.TaskID) + "/reports/" + v.DocID
	default:
		return "", integrity("unsupported export document", nil)
	}
	if pid != "" {
		if e := segment(string(pid)); e != nil {
			return "", e
		}
	}
	return prefix + "/" + name, nil
}

type exportDocument struct {
	entry ExportEntry
	bytes []byte
}

// P0 seed changes encoded revision IDs as strings. Decode that historical
// representation without rewriting the immutable database rows.
func exportChange(r *readRepository, id domain.ChangeID) (domain.Change, error) {
	var c domain.Change
	var before, after []json.RawMessage
	rec := changeRecord(&c)
	rec.columns[5] = js("before_refs_json", &before)
	rec.columns[6] = js("after_refs_json", &after)
	if e := r.load(rec, id); e != nil {
		return c, e
	}
	decode := func(raw []json.RawMessage) ([]domain.FixedRef, error) {
		var refs []domain.FixedRef
		for _, b := range raw {
			var ref domain.FixedRef
			if e := json.Unmarshal(b, &ref); e != nil {
				var rid domain.RevisionID
				if c.Action != "seed" || json.Unmarshal(b, &rid) != nil || rid == "" {
					return nil, integrity("invalid change reference", e)
				}
				ref.RevisionID = rid
			}
			refs = append(refs, ref)
		}
		return refs, nil
	}
	var e error
	c.BeforeRefs, e = decode(before)
	if e != nil {
		return c, e
	}
	c.AfterRefs, e = decode(after)
	return c, e
}

func revisionExport(r ReadRepository, v domain.Revision) (exportDocument, error) {
	p, e := revisionExportPath(r, v)
	if e != nil {
		return exportDocument{}, e
	}
	b := []byte(v.RawMarkdown)
	if exportHash(b) != v.ContentSHA256 {
		return exportDocument{}, integrity("revision hash mismatch", nil)
	}
	return exportDocument{ExportEntry{Path: p, RevisionID: v.ID, SHA256: v.ContentSHA256, Size: int64(len(b))}, b}, nil
}
func jsonExport(path string, v any) (exportDocument, error) {
	b, e := json.MarshalIndent(v, "", "  ")
	return exportDocument{ExportEntry{Path: path, SHA256: exportHash(b), Size: int64(len(b))}, b}, e
}
func submissionExport(r ReadRepository, s domain.Submission) (exportDocument, error) {
	v, e := r.Revision(s.TaskRevisionID)
	if e != nil {
		return exportDocument{}, e
	}
	if v.Structured.Task == nil {
		return exportDocument{}, integrity("submission task missing", nil)
	}
	for _, id := range []string{string(v.Structured.Task.Task.ProjectID), string(s.TaskID), string(s.ID)} {
		if !backupIDValid(id) {
			return exportDocument{}, integrity("unsafe submission identity", nil)
		}
	}
	return jsonExport("projects/"+string(v.Structured.Task.Task.ProjectID)+"/tasks/"+string(s.TaskID)+"/submissions/"+string(s.ID)+".json", s)
}
func (x *RevisionExporter) tamper(ctx context.Context, paths []string) error {
	e := auditBackup(ctx, x.db, "exports", "system", "export_tamper_detected", struct {
		Paths []string `json:"paths"`
	}{paths})
	return errors.Join(integrity("export files missing or modified: "+strings.Join(paths, ", "), nil), e)
}
func (x *RevisionExporter) loadManifest() (ExportManifest, error) {
	var m ExportManifest
	p, e := exportPath(x.root, "manifest.json")
	if e != nil {
		return m, e
	}
	b, e := os.ReadFile(p)
	if e != nil {
		return m, e
	}
	if e = json.Unmarshal(b, &m); e != nil {
		return m, e
	}
	if m.SchemaVersion != 1 || exportDigest(m) != m.ManifestHash {
		return m, integrity("invalid export manifest", nil)
	}
	return m, nil
}
func (x *RevisionExporter) verify(ctx context.Context, m ExportManifest) (result ExportVerifyResult, err error) {
	seen := map[string]bool{}
	for _, v := range m.Entries {
		p, e := exportPath(x.root, v.Path)
		if e == nil {
			e = verifyBackupFile(ctx, p, BackupFile{SHA256: v.SHA256, Size: v.Size})
		}
		if e != nil || seen[v.Path] {
			result.Tampered = append(result.Tampered, v.Path)
		} else {
			result.VerifiedCount++
		}
		seen[v.Path] = true
	}
	if len(result.Tampered) > 0 {
		err = x.tamper(ctx, result.Tampered)
	}
	return
}
func (x *RevisionExporter) VerifyExports(ctx context.Context) (ExportVerifyResult, error) {
	x.db.exportMu.Lock()
	defer x.db.exportMu.Unlock()
	m, e := x.loadManifest()
	if e != nil {
		return ExportVerifyResult{Tampered: []string{"manifest.json"}}, x.tamper(ctx, []string{"manifest.json"})
	}
	return x.verify(ctx, m)
}
func (x *RevisionExporter) SyncOnce(ctx context.Context, limit int) (result ExportSyncResult, err error) {
	x.db.exportMu.Lock()
	defer x.db.exportMu.Unlock()
	cursor, e := x.db.Cursor(ctx, domain.ConsumerExporter)
	if e != nil {
		return result, e
	}
	result.LastSeq = cursor
	m, e := x.loadManifest()
	if errors.Is(e, os.ErrNotExist) && cursor == 0 {
		m = ExportManifest{SchemaVersion: 1}
	} else if e != nil {
		return result, x.tamper(ctx, []string{"manifest.json"})
	} else if _, e = x.verify(ctx, m); e != nil {
		return result, e
	}
	events, e := x.db.ReadAfter(ctx, domain.ConsumerExporter, cursor, limit)
	if e != nil {
		return result, e
	}
	if len(events) == 0 {
		return result, nil
	}
	docs := map[string]exportDocument{}
	e = x.db.View(ctx, func(r ReadRepository) error {
		for _, ev := range events {
			if ev.Payload.RevisionID != "" {
				v, e := r.Revision(ev.Payload.RevisionID)
				if e != nil {
					return e
				}
				d, e := revisionExport(r, v)
				if e != nil {
					return e
				}
				docs[d.entry.Path] = d
			}
			if ev.Payload.SubmissionID != "" {
				v, e := r.Submission(ev.Payload.SubmissionID)
				if e != nil {
					return e
				}
				d, e := submissionExport(r, v)
				if e != nil {
					return e
				}
				docs[d.entry.Path] = d
			}
			if ev.Payload.ChangeID != "" {
				rr := r.(*readRepository)
				c, e := exportChange(rr, ev.Payload.ChangeID)
				if e != nil {
					return e
				}
				if !backupIDValid(string(c.ID)) {
					return integrity("unsafe change identity", nil)
				}
				d, e := jsonExport("changes/"+string(c.ID)+".json", c)
				if e != nil {
					return e
				}
				docs[d.entry.Path] = d
			}
		}
		return nil
	})
	if e != nil {
		return result, e
	}
	entries := map[string]ExportEntry{}
	for _, entry := range m.Entries {
		entries[entry.Path] = entry
	}
	for path, d := range docs {
		p, e := exportPath(x.root, path)
		if e != nil {
			return result, e
		}
		_, e = os.Lstat(p)
		if e == nil {
			if e = verifyBackupFile(ctx, p, BackupFile{SHA256: d.entry.SHA256, Size: d.entry.Size}); e != nil {
				return result, x.tamper(ctx, []string{path})
			}
		} else if errors.Is(e, os.ErrNotExist) {
			if e = atomicExport(x.root, path, d.bytes, false); e != nil {
				return result, e
			}
		} else {
			return result, e
		}
		entries[path] = d.entry
	}
	m.Entries = nil
	for _, entry := range entries {
		m.Entries = append(m.Entries, entry)
	}
	sort.Slice(m.Entries, func(i, j int) bool { return m.Entries[i].Path < m.Entries[j].Path })
	m.LastSeq = events[len(events)-1].Seq
	m.DataFormatVersion, e = x.db.DataFormatVersion(ctx)
	if e != nil {
		return result, e
	}
	m.ServiceGeneration, e = x.db.ServiceGeneration(ctx)
	if e != nil {
		return result, e
	}
	m.ManifestHash = exportDigest(m)
	b, _ := json.MarshalIndent(m, "", "  ")
	if e = atomicExport(x.root, "manifest.json", b, true); e != nil {
		return result, e
	}
	if e = x.db.Ack(ctx, domain.ConsumerExporter, cursor, m.LastSeq); e != nil {
		return result, e
	}
	result.LastSeq = m.LastSeq
	result.ExportedCount = len(docs)
	return result, nil
}

type FullExportManifest struct {
	SchemaVersion     int           `json:"schema_version"`
	ExportID          string        `json:"export_id"`
	ProjectID         string        `json:"project_id"`
	Reason            string        `json:"reason"`
	Status            string        `json:"status"`
	DataFormatVersion string        `json:"data_format_version"`
	ServiceGeneration int64         `json:"service_generation"`
	ReadAtSeq         int64         `json:"read_at_seq"`
	VerifiedCount     int           `json:"verified_count"`
	Files             []ExportEntry `json:"files"`
	Objects           []BackupFile  `json:"objects"`
	ManifestHash      string        `json:"manifest_hash"`
	CreatedAt         string        `json:"created_at"`
	VerifiedAt        string        `json:"verified_at"`
}
type FullExportJob struct {
	JobID    string              `json:"job_id"`
	Status   string              `json:"status"`
	Manifest *FullExportManifest `json:"manifest,omitempty"`
	Errors   []domain.ErrorCode  `json:"errors"`
}
type ExportManager struct {
	db      *DB
	dataDir string
	mu      sync.Mutex
	closed  bool
	jobs    sync.WaitGroup
}

func NewExportManager(db *DB, dataDir string) (*ExportManager, error) {
	if db == nil {
		return nil, problem(domain.ErrInvalidRequest, "database required")
	}
	p, e := canonicalBackupPath(dataDir)
	if e != nil {
		return nil, e
	}
	return &ExportManager{db: db, dataDir: p}, nil
}
func (m *ExportManager) Close() { m.mu.Lock(); m.closed = true; m.mu.Unlock(); m.jobs.Wait() }
func fullExportDigest(v FullExportManifest) string {
	v.ManifestHash = ""
	b, _ := json.Marshal(v)
	return exportHash(b)
}
func (m *ExportManager) CreateFullExport(ctx context.Context, id, principal, project, reason string) (v FullExportManifest, err error) {
	if !backupIDValid(id) || principal == "" || strings.TrimSpace(reason) == "" || project != "" && !backupIDValid(project) {
		return v, problem(domain.ErrInvalidRequest, "export identity, principal and reason required")
	}
	var existing int
	if err = m.db.read.QueryRowContext(ctx, "SELECT count(*) FROM runtime_audit WHERE subject_id=? AND action IN ('full_export_started','full_export_completed','full_export_failed')", id).Scan(&existing); err != nil {
		return
	}
	if existing != 0 {
		return v, problem(domain.ErrInvalidRequest, "export ID already used")
	}
	if err = auditBackup(ctx, m.db, id, principal, "full_export_started", nil); err != nil {
		return
	}
	defer func() {
		if err != nil {
			v.Status = "failed"
			auditCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			err = errors.Join(err, auditBackup(auditCtx, m.db, id, principal, "full_export_failed", map[string]any{"error": backupError(err)}))
		}
	}()
	v = FullExportManifest{SchemaVersion: 1, ExportID: id, ProjectID: project, Reason: reason, Status: "running", CreatedAt: timestamp()}
	dir, e := exportPath(filepath.Join(m.dataDir, "exports"), "full/"+id)
	if e != nil {
		return v, e
	}
	if e = os.MkdirAll(filepath.Dir(dir), 0700); e != nil {
		return v, e
	}
	if e = makePrivateBackupDir(dir); e != nil {
		return v, e
	}
	closure := NewReferenceClosure()
	docs := map[string]exportDocument{}
	err = m.db.View(ctx, func(r ReadRepository) error {
		rr := r.(*readRepository)
		a, e := r.Authority(domain.AuthorityQuery{})
		if e != nil {
			return e
		}
		v.ReadAtSeq = a.ReadAtSeq
		v.ServiceGeneration, e = r.ServiceGeneration()
		if e != nil {
			return e
		}
		if e = rr.q.QueryRowContext(ctx, "SELECT value FROM system_meta WHERE key='data_format_version'").Scan(&v.DataFormatVersion); e != nil {
			return e
		}
		if project != "" {
			var p domain.Project
			if e = rr.load(projectRecord(&p), project); e != nil {
				return e
			}
		}
		refs := []domain.FixedRef{}
		changes := map[domain.ChangeID]bool{}
		for _, kind := range []domain.ListKind{domain.ListRevisions, domain.ListSubmissions} {
			q := domain.ListQuery{Kind: kind, Limit: 1000}
			for {
				p, e := r.List(q)
				if e != nil {
					return e
				}
				for _, rev := range p.Revisions {
					d, e := revisionExport(r, rev)
					if e != nil {
						return e
					}
					if project == "" || strings.HasPrefix(d.entry.Path, "projects/"+project+"/") {
						docs[d.entry.Path] = d
						refs = append(refs, domain.FixedRef{RevisionID: rev.ID})
						changes[rev.ChangeID] = true
					}
				}
				for _, sub := range p.Submissions {
					d, e := submissionExport(r, sub)
					if e != nil {
						return e
					}
					if project == "" || strings.HasPrefix(d.entry.Path, "projects/"+project+"/") {
						docs[d.entry.Path] = d
						refs = append(refs, domain.FixedRef{SubmissionID: sub.ID})
						changes[sub.ChangeID] = true
					}
				}
				if p.NextCursor == "" {
					break
				}
				q.Cursor = p.NextCursor
			}
		}
		if e = closure.Collect(r, refs); e != nil {
			return e
		}
		// Include fixed dependencies, even if they live outside the selected project.
		includeDependencies := func() error {
			for ref := range closure.seen {
				if ref.RevisionID != "" {
					rev, e := r.Revision(ref.RevisionID)
					if e != nil {
						return e
					}
					d, e := revisionExport(r, rev)
					if e != nil {
						return e
					}
					docs[d.entry.Path] = d
					changes[rev.ChangeID] = true
				}
				if ref.SubmissionID != "" {
					sub, e := r.Submission(ref.SubmissionID)
					if e != nil {
						return e
					}
					d, e := submissionExport(r, sub)
					if e != nil {
						return e
					}
					docs[d.entry.Path] = d
					changes[sub.ChangeID] = true
				}
			}
			return nil
		}
		if e = includeDependencies(); e != nil {
			return e
		}
		rows, e := rr.q.QueryContext(ctx, "SELECT id FROM changes ORDER BY id")
		if e != nil {
			return e
		}
		var changeIDs []domain.ChangeID
		for rows.Next() {
			var id domain.ChangeID
			if e = rows.Scan(&id); e != nil {
				break
			}
			changeIDs = append(changeIDs, id)
		}
		e = errors.Join(e, rows.Err(), rows.Close())
		if e != nil {
			return e
		}
		exportedChanges := map[domain.ChangeID]bool{}
		for {
			progress := false
			for _, id := range changeIDs {
				if exportedChanges[id] {
					continue
				}
				c, e := exportChange(rr, id)
				if e != nil {
					return e
				}
				if project != "" && !changes[c.ID] && !(c.EntityType == domain.DocTypeProject && c.EntityID == project) {
					continue
				}
				if !backupIDValid(string(c.ID)) {
					return integrity("unsafe change identity", nil)
				}
				d, e := jsonExport("changes/"+string(c.ID)+".json", c)
				if e != nil {
					return e
				}
				docs[d.entry.Path] = d
				if e = closure.Collect(r, append(append([]domain.FixedRef{}, c.BeforeRefs...), c.AfterRefs...)); e != nil {
					return e
				}
				exportedChanges[id] = true
				progress = true
			}
			if !progress {
				break
			}
			if e = includeDependencies(); e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		return
	}
	objects, e := NewObjectStore(m.dataDir)
	if e != nil {
		return v, e
	}
	if err = closure.Verify(ctx, objects); err != nil {
		return
	}
	for _, d := range docs {
		if err = atomicExport(dir, d.entry.Path, d.bytes, false); err != nil {
			return
		}
		p, e := exportPath(dir, d.entry.Path)
		if e != nil {
			return v, e
		}
		if err = verifyBackupFile(ctx, p, BackupFile{SHA256: d.entry.SHA256, Size: d.entry.Size}); err != nil {
			return
		}
		v.Files = append(v.Files, d.entry)
		v.VerifiedCount++
	}
	for h, size := range closure.Objects {
		b, e := os.ReadFile(filepath.Join(m.dataDir, "objects", h))
		if e != nil {
			return v, e
		}
		if err = atomicExport(dir, "objects/"+h, b, false); err != nil {
			return
		}
		f := BackupFile{Path: "objects/" + h, SHA256: h, Size: *size}
		if err = verifyBackupFile(ctx, filepath.Join(dir, "objects", h), f); err != nil {
			return
		}
		v.Objects = append(v.Objects, f)
		v.VerifiedCount++
	}
	sort.Slice(v.Files, func(i, j int) bool { return v.Files[i].Path < v.Files[j].Path })
	sort.Slice(v.Objects, func(i, j int) bool { return v.Objects[i].SHA256 < v.Objects[j].SHA256 })
	v.Status = "completed"
	v.VerifiedAt = timestamp()
	v.ManifestHash = fullExportDigest(v)
	b, _ := json.MarshalIndent(v, "", "  ")
	if err = atomicExport(dir, "manifest.json", b, false); err != nil {
		return
	}
	err = auditBackup(ctx, m.db, id, principal, "full_export_completed", nil)
	return
}
func (m *ExportManager) StartFullExport(ctx context.Context, principal, project, reason string) (FullExportJob, error) {
	job := FullExportJob{JobID: backupJobID("EXPORT"), Status: "queued", Errors: []domain.ErrorCode{}}
	if principal == "" || strings.TrimSpace(reason) == "" || project != "" && !backupIDValid(project) {
		return job, problem(domain.ErrInvalidRequest, "principal, project and reason required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return job, problem(domain.ErrNotReady, "export manager closed")
	}
	if e := auditBackup(ctx, m.db, job.JobID, principal, "full_export_queued", nil); e != nil {
		return job, e
	}
	m.jobs.Add(1)
	go func() {
		defer m.jobs.Done()
		_, _ = m.CreateFullExport(context.Background(), job.JobID, principal, project, reason)
	}()
	return job, nil
}
func (m *ExportManager) GetFullExport(ctx context.Context, id string) (FullExportJob, error) {
	job := FullExportJob{JobID: id, Errors: []domain.ErrorCode{}}
	if !backupIDValid(id) {
		return job, problem(domain.ErrInvalidRequest, "invalid export ID")
	}
	var action string
	e := m.db.read.QueryRowContext(ctx, "SELECT action FROM runtime_audit WHERE subject_id=? AND action IN ('full_export_queued','full_export_started','full_export_completed','full_export_failed') ORDER BY created_at DESC,id DESC LIMIT 1", id).Scan(&action)
	if e != nil {
		return job, readError(e)
	}
	job.Status = strings.TrimPrefix(action, "full_export_")
	if job.Status == "started" {
		job.Status = "running"
	}
	if job.Status == "completed" {
		p, e := exportPath(filepath.Join(m.dataDir, "exports"), "full/"+id+"/manifest.json")
		if e != nil {
			return job, e
		}
		b, e := os.ReadFile(p)
		var v FullExportManifest
		if e == nil {
			e = json.Unmarshal(b, &v)
		}
		if e != nil || v.ManifestHash != fullExportDigest(v) || v.Status != "completed" || v.ExportID != id {
			job.Status = "failed"
			job.Errors = append(job.Errors, domain.ErrIntegrityError)
		} else {
			job.Manifest = &v
		}
	}
	return job, nil
}
