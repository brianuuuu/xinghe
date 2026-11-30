package store

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/brianuuuu/xinghe/internal/domain"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func exportFixture(t *testing.T) (*DB, *RevisionExporter, string) {
	t.Helper()
	ctx := context.Background()
	db := p04DB(t)
	root := db.DataDir()
	leaf := backupObject(t, root, "leaf bytes")
	nested := backupObject(t, root, fmt.Sprintf(`{"files":[{"sha256":%q,"size":%d}]}`, leaf.SHA256, leaf.Size))
	_, e := db.Transact(ctx, domain.CommandContext{}, func(r TxRepository) error {
		now := time.Now().UTC()
		ch := testChange("CH-export")
		if e := r.AppendChange(ch); e != nil {
			return e
		}
		member := domain.Member{ID: "M-export", Name: "member", Harness: domain.HarnessCodex, Model: "model", Enabled: true, Version: 1}
		if e := r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateMember, Member: &member}); e != nil {
			return e
		}
		var revisions []domain.Revision
		add := func(id string, kind domain.DocType, doc string, content domain.RevisionContent) domain.Revision {
			v := domain.Revision{ID: domain.RevisionID(id), DocType: kind, DocID: doc, RevNum: 1, SpecRevision: 1, Structured: content, RawMarkdown: "# " + doc + "\r\n中文\n", ChangeID: ch.ID, CreatedAt: now}
			v.ContentSHA256 = digest(v.RawMarkdown)
			revisions = append(revisions, v)
			return v
		}
		p := domain.Project{ID: "P-other", Name: "other", CurrentRevisionID: "REV-project", CurrentRevision: 1, CreatedAt: now, UpdatedAt: now}
		add("REV-project", domain.DocTypeProject, string(p.ID), domain.RevisionContent{Project: &p})
		doc := domain.ProjectDoc{ID: "doc-export", ProjectID: "P-inbox", Name: "doc", CurrentRevisionID: "REV-doc", CurrentRevision: 1, ArtifactRefs: []domain.ArtifactRef{{Path: "nested.json", Object: domain.ObjectRef{SHA256: nested.SHA256, Size: nested.Size}}}}
		add("REV-doc", domain.DocTypeProjectDoc, doc.ID, domain.RevisionContent{ProjectDoc: &doc})
		role := domain.Role{ID: "role-export", Name: "role", CurrentRevisionID: "REV-role", CurrentRevision: 1}
		add("REV-role", domain.DocTypeRole, string(role.ID), domain.RevisionContent{Role: &role})
		ap := domain.Appointment{ID: "ap-export", MemberID: member.ID, RoleID: role.ID, RoleRevisionID: role.CurrentRevisionID, CurrentRevisionID: "REV-ap", CurrentRevision: 1, IssuedBy: "admin"}
		add("REV-ap", domain.DocTypeAppointment, string(ap.ID), domain.RevisionContent{Appointment: &ap})
		task := domain.Task{ID: "T-export", ProjectID: "P-inbox", Kind: domain.TaskKindExecution, Title: "task", OwnerMemberID: member.ID, AppointmentRevisionID: ap.CurrentRevisionID, BusinessState: domain.BusinessSubmitted, CurrentRevisionID: "REV-task", CurrentRevision: 1, SpecRevision: 1, ActiveSubmissionID: "SUB-export", Inputs: []domain.FixedRef{{RevisionID: doc.CurrentRevisionID}}, CreatedAt: now, UpdatedAt: now}
		add("REV-task", domain.DocTypeTask, string(task.ID), domain.RevisionContent{Task: &domain.TaskDocument{Task: task, Goal: "goal", AcceptanceCriteria: []string{"criterion"}}})
		run := domain.Run{ID: "RUN-export", TaskID: task.ID, MemberID: member.ID, Purpose: domain.RunPurposeExecute, State: domain.RunExited, AuthorizationChangeID: ch.ID, AuthorizationKey: "export-run", TaskRevisionID: task.CurrentRevisionID, SpecRevision: 1, AppointmentRevisionID: ap.CurrentRevisionID, LeaseEpoch: 1, ServiceGeneration: 1, CreatedAt: now, EndedAt: &now}
		report := add("REV-report", domain.DocTypeReport, "report-export", domain.RevisionContent{Report: &domain.ReportDocument{TaskID: task.ID, RunID: run.ID, Outcome: domain.SubmissionOutcomeCompleted}})
		sub := domain.Submission{ID: "SUB-export", TaskID: task.ID, TaskRevisionID: task.CurrentRevisionID, SpecRevision: 1, AppointmentRevisionID: ap.CurrentRevisionID, RunID: run.ID, MemberID: member.ID, LeaseEpoch: 1, Outcome: domain.SubmissionOutcomeCompleted, InputRefs: task.Inputs, ReportRevisionID: report.ID, BaseSnapshotHash: nested.SHA256, ResultSnapshotHash: nested.SHA256, SubmittedBy: "runtime", ChangeID: ch.ID, CreatedAt: now}
		for _, v := range revisions {
			if e := r.AppendRevision(v); e != nil {
				return e
			}
		}
		for _, m := range []domain.BusinessMutation{{Kind: domain.BusinessMutateProject, Project: &p}, {Kind: domain.BusinessMutateProjectDoc, ProjectDoc: &doc}, {Kind: domain.BusinessMutateRole, Role: &role}, {Kind: domain.BusinessMutateAppointment, Appointment: &ap}, {Kind: domain.BusinessMutateTask, Task: &task}} {
			if e := r.ApplyBusiness(m); e != nil {
				return e
			}
		}
		if e := r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run}); e != nil {
			return e
		}
		if e := r.AppendSubmission(sub); e != nil {
			return e
		}
		for _, v := range revisions {
			ev := testEvent(string(v.ID), domain.OutboxTopicExportRevision)
			ev.Payload = domain.OutboxPayload{RevisionID: v.ID, ChangeID: ch.ID, SubmissionID: sub.ID}
			if e := r.AppendOutbox(ev); e != nil {
				return e
			}
		}
		return nil
	})
	must(t, e)
	x, e := NewRevisionExporter(db, root)
	must(t, e)
	return db, x, leaf.SHA256
}
func syncExports(t *testing.T, x *RevisionExporter) {
	t.Helper()
	for {
		r, e := x.SyncOnce(context.Background(), 1000)
		must(t, e)
		if r.ExportedCount == 0 {
			return
		}
	}
}
func TestRevisionExporterRawHistoryAndFixedPaths(t *testing.T) {
	ctx := context.Background()
	db, x, _ := exportFixture(t)
	syncExports(t, x)
	result, e := x.VerifyExports(ctx)
	must(t, e)
	if result.VerifiedCount < 8 {
		t.Fatal(result)
	}
	m, e := x.loadManifest()
	must(t, e)
	for _, entry := range m.Entries {
		if entry.RevisionID == "" {
			continue
		}
		must(t, db.View(ctx, func(r ReadRepository) error {
			v, e := r.Revision(entry.RevisionID)
			if e != nil {
				return e
			}
			b, e := os.ReadFile(filepath.Join(x.root, filepath.FromSlash(entry.Path)))
			if string(b) != v.RawMarkdown {
				t.Fatal("raw bytes changed")
			}
			return e
		}))
	}
	_, e = db.Transact(ctx, domain.CommandContext{}, func(r TxRepository) error {
		task, e := r.Task("T-export")
		if e != nil {
			return e
		}
		old, e := r.Revision(task.CurrentRevisionID)
		if e != nil {
			return e
		}
		ch := testChange("CH-move")
		if e = r.AppendChange(ch); e != nil {
			return e
		}
		task.ProjectID = "P-other"
		task.CurrentRevision++
		task.CurrentRevisionID = "REV-task-moved"
		d := *old.Structured.Task
		d.Task = task
		v := old
		v.ID = task.CurrentRevisionID
		v.RevNum++
		v.ParentRevisionID = old.ID
		v.Structured.Task = &d
		v.ChangeID = ch.ID
		v.RawMarkdown = "moved\n"
		v.ContentSHA256 = digest(v.RawMarkdown)
		if e = r.AppendRevision(v); e != nil {
			return e
		}
		if e = r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateTask, Task: &task}); e != nil {
			return e
		}
		ev := testEvent("move", domain.OutboxTopicExportRevision)
		ev.Payload = domain.OutboxPayload{RevisionID: v.ID, ChangeID: ch.ID}
		return r.AppendOutbox(ev)
	})
	must(t, e)
	syncExports(t, x)
	for _, p := range []string{"projects/P-inbox/tasks/T-export/revisions/0001.md", "projects/P-other/tasks/T-export/revisions/0002.md", "projects/P-inbox/tasks/T-export/reports/report-export/revisions/0001.md", "projects/P-inbox/tasks/T-export/submissions/SUB-export.json"} {
		if _, e = os.Stat(filepath.Join(x.root, filepath.FromSlash(p))); e != nil {
			t.Fatal(p, e)
		}
	}
	if _, e = os.Stat(filepath.Join(x.root, "projects/P-other/tasks/T-export/revisions/0001.md")); !os.IsNotExist(e) {
		t.Fatal("old path rewritten")
	}
}
func TestExporterFailureRetryAndTamper(t *testing.T) {
	ctx := context.Background()
	db, x, _ := exportFixture(t)
	before, e := db.Cursor(ctx, domain.ConsumerExporter)
	must(t, e)
	must(t, os.WriteFile(filepath.Join(x.root, "projects"), []byte("path blocker"), 0600))
	if _, e = x.SyncOnce(ctx, 1000); e == nil {
		t.Fatal("blocked export succeeded")
	}
	after, e := db.Cursor(ctx, domain.ConsumerExporter)
	must(t, e)
	if after != before {
		t.Fatal("cursor advanced")
	}
	wantScalar(t, db, "SELECT count(*) FROM submissions", "1")
	must(t, os.Rename(filepath.Join(x.root, "projects"), filepath.Join(x.root, "blocker-retained")))
	syncExports(t, x)
	p := filepath.Join(x.root, "projects/P-inbox/tasks/T-export/revisions/0001.md")
	must(t, os.WriteFile(p, []byte("external modification"), 0600))
	v, e := x.VerifyExports(ctx)
	if e == nil || len(v.Tampered) != 1 {
		t.Fatal(v, e)
	}
	if _, e = x.SyncOnce(ctx, 1000); e == nil {
		t.Fatal("sync ignored tamper")
	}
	wantScalar(t, db, "SELECT count(*) FROM runtime_audit WHERE action='export_tamper_detected'", "2")
	wantScalar(t, db, "SELECT raw_markdown FROM revisions WHERE id='REV-task'", "# T-export\r\n中文\n")
}
func TestFullExportConsistencyObjectsAndJobs(t *testing.T) {
	ctx := context.Background()
	db, _, _ := exportFixture(t)
	m, e := NewExportManager(db, db.DataDir())
	must(t, e)
	defer m.Close()
	all, e := m.CreateFullExport(ctx, "all", "admin", "", "审阅")
	must(t, e)
	filtered, e := m.CreateFullExport(ctx, "project", "admin", "P-inbox", "项目审阅")
	must(t, e)
	if all.Status != "completed" || all.ReadAtSeq == 0 || len(all.Objects) != 2 || all.VerifiedCount != len(all.Files)+len(all.Objects) || len(filtered.Files) >= len(all.Files) {
		t.Fatal(all, filtered)
	}
	for _, o := range all.Objects {
		must(t, verifyBackupFile(ctx, filepath.Join(db.DataDir(), "exports/full/all", filepath.FromSlash(o.Path)), o))
	}
	for _, f := range filtered.Files {
		if strings.HasPrefix(f.Path, "projects/P-other/") {
			t.Fatal("foreign project included")
		}
	}
	job, e := m.StartFullExport(ctx, "admin", "P-inbox", "异步")
	must(t, e)
	m.Close()
	got, e := m.GetFullExport(ctx, job.JobID)
	must(t, e)
	if got.Status != "completed" || got.Manifest == nil {
		t.Fatal(got)
	}
	if _, e = m.StartFullExport(ctx, "admin", "", "closed"); e == nil {
		t.Fatal("closed manager accepted job")
	}
}
func TestFullExportMissingOrCorruptObject(t *testing.T) {
	for _, fault := range []string{"missing", "corrupt"} {
		t.Run(fault, func(t *testing.T) {
			ctx := context.Background()
			db, _, leaf := exportFixture(t)
			p := filepath.Join(db.DataDir(), "objects", leaf)
			if fault == "missing" {
				must(t, os.Rename(p, p+".retained"))
			} else {
				must(t, os.WriteFile(p, []byte("damage"), 0600))
			}
			m, e := NewExportManager(db, db.DataDir())
			must(t, e)
			defer m.Close()
			v, e := m.CreateFullExport(ctx, fault, "admin", "", "故障注入")
			if e == nil || v.Status == "completed" {
				t.Fatal(v, e)
			}
			job, e := m.GetFullExport(ctx, fault)
			must(t, e)
			if job.Status != "failed" {
				t.Fatal(job)
			}
			wantScalar(t, db, "SELECT count(*) FROM runtime_audit WHERE action='full_export_failed'", "1")
			if _, e = os.Stat(filepath.Join(db.DataDir(), "exports/full", fault, "manifest.json")); !os.IsNotExist(e) {
				t.Fatal("completion manifest on failure")
			}
		})
	}
}
func TestExportManifestAndPathProtection(t *testing.T) {
	ctx := context.Background()
	_, x, _ := exportFixture(t)
	syncExports(t, x)
	for _, p := range []string{"../outside", "a/../../outside", "C:/outside", "/outside"} {
		if _, e := exportPath(x.root, p); e == nil {
			t.Fatal("unsafe path", p)
		}
	}
	m, e := x.loadManifest()
	must(t, e)
	m.LastSeq++
	b, e := json.Marshal(m)
	must(t, e)
	must(t, os.WriteFile(filepath.Join(x.root, "manifest.json"), b, 0600))
	if _, e = x.VerifyExports(ctx); e == nil {
		t.Fatal("manifest tamper ignored")
	}
}
func TestExportMissingFileAndFullWriteFailure(t *testing.T) {
	ctx := context.Background()
	db, x, _ := exportFixture(t)
	syncExports(t, x)
	path := filepath.Join(x.root, "projects/P-inbox/tasks/T-export/revisions/0001.md")
	must(t, os.Rename(path, path+".retained"))
	v, e := x.VerifyExports(ctx)
	if e == nil || len(v.Tampered) != 1 {
		t.Fatal(v, e)
	}
	must(t, os.WriteFile(filepath.Join(x.root, "full"), []byte("blocker"), 0600))
	m, e := NewExportManager(db, db.DataDir())
	must(t, e)
	defer m.Close()
	if _, e = m.CreateFullExport(ctx, "blocked", "admin", "", "path failure"); e == nil {
		t.Fatal("full export ignored path blocker")
	}
	job, e := m.GetFullExport(ctx, "blocked")
	must(t, e)
	if job.Status != "failed" {
		t.Fatal(job)
	}
}
