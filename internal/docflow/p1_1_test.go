package docflow

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

func createProject(t *testing.T, s *Service, key, work string) domain.Project {
	t.Helper()
	result, err := s.CreateProject(context.Background(), cmd(key), CreateProjectRequest{Document: domain.Project{Name: "项目", Goal: "目标"}, LocalWorkdir: work})
	require(t, err)
	v, err := s.ReadRevision(context.Background(), result.RevisionIDs[0])
	require(t, err)
	return *v.Structured.Project
}
func TestProjectLifecycleAndBindings(t *testing.T) {
	s, _ := fixture(t)
	ctx := context.Background()
	d := createProject(t, s, "create", "")
	b, err := s.GetProjectBinding(ctx, d.ID)
	require(t, err)
	if b != nil {
		t.Fatal(b)
	}
	d.Name = "修改"
	_, err = s.UpdateProject(ctx, cmd("update"), d, 1)
	require(t, err)
	_, err = s.UpdateProject(ctx, cmd("stale"), d, 1)
	wantCode(t, err, domain.ErrVersionConflict)
	_, err = s.ArchiveProject(ctx, cmd("archive"), d.ID, 2, "完成")
	require(t, err)
	got, err := s.GetProject(ctx, d.ID)
	require(t, err)
	if !got.Archived || got.CurrentRevision != 3 {
		t.Fatal(got)
	}
	archived := true
	p, err := s.ListProjects(ctx, domain.ListQuery{Archived: &archived})
	require(t, err)
	if len(p.Projects) != 1 {
		t.Fatal(p)
	}
	_, err = s.PutProjectBinding(ctx, cmd("archived-bind"), PutProjectBindingRequest{ProjectID: d.ID, LocalWorkdir: t.TempDir()})
	wantCode(t, err, domain.ErrInvalidTransition)
	got.Archived = false
	_, err = s.UpdateProject(ctx, cmd("restore"), got, 3)
	require(t, err)
	_, err = s.ArchiveProject(ctx, cmd("inbox"), "P-inbox", 1, "remove")
	wantCode(t, err, domain.ErrForbidden)
	inbox, err := s.GetProject(ctx, "P-inbox")
	require(t, err)
	inbox.Archived = true
	_, err = s.UpdateProject(ctx, cmd("inbox-update"), inbox, 1)
	wantCode(t, err, domain.ErrForbidden)
	work := t.TempDir()
	bound := createProject(t, s, "bound", work)
	b, err = s.GetProjectBinding(ctx, bound.ID)
	require(t, err)
	if b == nil || b.Version != 1 {
		t.Fatal(b)
	}
	_, err = s.PutProjectBinding(ctx, cmd("rebind"), PutProjectBindingRequest{ProjectID: bound.ID, ExpectedVersion: 1, LocalWorkdir: work, ExcludeRules: []string{"cache/**"}})
	require(t, err)
	_, err = s.PutProjectBinding(ctx, cmd("stale-bind"), PutProjectBindingRequest{ProjectID: bound.ID, ExpectedVersion: 1, LocalWorkdir: work})
	wantCode(t, err, domain.ErrVersionConflict)
	child := filepath.Join(s.dataDir, "child")
	require(t, os.Mkdir(child, 0700))
	for _, path := range []string{s.dataDir, child, filepath.Dir(s.dataDir), "", filepath.Join(work, "missing")} {
		_, err = s.PutProjectBinding(ctx, cmd("bad-"+path), PutProjectBindingRequest{ProjectID: d.ID, LocalWorkdir: path})
		wantCode(t, err, domain.ErrInvalidRequest)
	}
	file := filepath.Join(work, "file")
	require(t, os.WriteFile(file, []byte("x"), 0600))
	_, err = s.PutProjectBinding(ctx, cmd("file"), PutProjectBindingRequest{ProjectID: d.ID, LocalWorkdir: file})
	wantCode(t, err, domain.ErrInvalidRequest)
}

func deletion(id domain.ProjectID, version int64) domain.ProjectBindingDeletion {
	return domain.ProjectBindingDeletion{ProjectID: id, ExpectedVersion: version, Reason: "管理员批准解除本地绑定", Approval: domain.BindingDeleteApproval{Operation: "delete_binding", ProjectID: id, Version: version, Confirmed: true}}
}
func TestBindingDeletionApproval(t *testing.T) {
	s, db := fixture(t)
	ctx := context.Background()
	d := createProject(t, s, "project", t.TempDir())
	variants := []func(*domain.ProjectBindingDeletion){func(d *domain.ProjectBindingDeletion) { d.Approval = domain.BindingDeleteApproval{} }, func(d *domain.ProjectBindingDeletion) { d.Approval.Confirmed = false }, func(d *domain.ProjectBindingDeletion) { d.Approval.Operation = "delete_project" }, func(d *domain.ProjectBindingDeletion) { d.Approval.ProjectID = "other" }, func(d *domain.ProjectBindingDeletion) { d.Approval.Version++ }, func(d *domain.ProjectBindingDeletion) { d.Reason = " \n" }}
	for i, mutate := range variants {
		v := deletion(d.ID, 1)
		mutate(&v)
		_, err := s.DeleteProjectBinding(ctx, cmd(string(rune('a'+i))), v)
		wantCode(t, err, domain.ErrDeletionApprovalRequired)
		b, e := s.GetProjectBinding(ctx, d.ID)
		require(t, e)
		if b == nil {
			t.Fatal("deleted without approval")
		}
	}
	result, err := s.DeleteProjectBinding(ctx, cmd("delete"), deletion(d.ID, 1))
	require(t, err)
	b, err := s.GetProjectBinding(ctx, d.ID)
	require(t, err)
	if b != nil {
		t.Fatal(b)
	}
	again, err := s.DeleteProjectBinding(ctx, cmd("delete"), deletion(d.ID, 1))
	require(t, err)
	if again.ChangeID != result.ChangeID {
		t.Fatal("replay")
	}
	events, err := db.ReadAfter(ctx, domain.ConsumerSSE, 0, 100)
	require(t, err)
	if events[len(events)-1].EventType != "project.binding.updated" {
		t.Fatal(events)
	}
}

func TestSharedDocsAndAppointmentsFreezeTaskHistory(t *testing.T) {
	s, db := fixture(t)
	ctx := context.Background()
	project := createProject(t, s, "project", "")
	res, err := s.AddProjectDoc(ctx, cmd("doc"), domain.ProjectDoc{ProjectID: project.ID, Name: "资料", Body: "第一版"})
	require(t, err)
	rev1, err := s.ReadRevision(ctx, res.RevisionIDs[0])
	require(t, err)
	req := request()
	req.RawMarkdown = ""
	req.Document.Task.ProjectID = project.ID
	req.Document.Task.Inputs = []domain.FixedRef{{RevisionID: rev1.ID}}
	taskResult, err := s.PublishManualTask(ctx, cmd("task"), req)
	require(t, err)
	taskRev, err := s.ReadRevision(ctx, taskResult.RevisionIDs[0])
	require(t, err)
	d := *rev1.Structured.ProjectDoc
	d.Body = "第二版"
	_, err = s.UpdateProjectDoc(ctx, cmd("doc2"), d, 1)
	require(t, err)
	_, err = s.ArchiveProjectDoc(ctx, cmd("archive-doc"), d.ID, 2)
	require(t, err)
	task, _, err := s.ReadTask(ctx, domain.TaskID(taskRev.DocID))
	require(t, err)
	if task.Inputs[0].RevisionID != rev1.ID {
		t.Fatal(task)
	}
	old, err := s.ReadRevision(ctx, rev1.ID)
	require(t, err)
	if old.RawMarkdown != rev1.RawMarkdown {
		t.Fatal("history rewritten")
	}
	roleResult, err := s.CreateRole(ctx, cmd("role"), domain.Role{Name: "实现", Responsibilities: "职责"})
	require(t, err)
	roleRev, err := s.ReadRevision(ctx, roleResult.RevisionIDs[0])
	require(t, err)
	_, err = db.Transact(ctx, cmd("member"), func(r store.TxRepository) error {
		return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateMember, Member: &domain.Member{ID: "M", Name: "成员", Harness: domain.HarnessCodex, Model: "fixed", Version: 1, Enabled: true}})
	})
	require(t, err)
	_, err = s.CreateAppointment(ctx, cmd("wrong-type"), domain.Appointment{MemberID: "M", RoleRevisionID: rev1.ID})
	wantCode(t, err, domain.ErrInvalidRequest)
	_, err = s.CreateAppointment(ctx, cmd("missing-member"), domain.Appointment{MemberID: "missing", RoleRevisionID: roleRev.ID})
	wantCode(t, err, domain.ErrNotFound)
	apResult, err := s.CreateAppointment(ctx, cmd("appoint"), domain.Appointment{MemberID: "M", RoleRevisionID: roleRev.ID, Responsibilities: "补充", Methods: "方法"})
	require(t, err)
	apRev, err := s.ReadRevision(ctx, apResult.RevisionIDs[0])
	require(t, err)
	// P1-2 owns assignment. Establish its fixed head via the existing closed store
	// contract, then assert P1-1 updates cannot follow that reference backwards.
	_, err = db.Transact(ctx, cmd("assign-fixture"), func(r store.TxRepository) error {
		task.OwnerMemberID = "M"
		task.AppointmentRevisionID = apRev.ID
		return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateTask, Task: &task})
	})
	require(t, err)
	appointment := *apRev.Structured.Appointment
	appointment.Methods = "新方法"
	_, err = s.UpdateAppointment(ctx, cmd("ap2"), appointment, 1)
	require(t, err)
	appointment, versions, err := s.GetAppointment(ctx, appointment.ID)
	require(t, err)
	if len(versions) != 2 {
		t.Fatal(versions)
	}
	now := time.Now().UTC()
	appointment.RevokedAt = &now
	_, err = s.UpdateAppointment(ctx, cmd("revoke"), appointment, 2)
	require(t, err)
	task, _, err = s.ReadTask(ctx, task.ID)
	require(t, err)
	if task.AppointmentRevisionID != apRev.ID {
		t.Fatal(task)
	}
	_, err = s.ReadRevision(ctx, apRev.ID)
	require(t, err)
	role := *roleRev.Structured.Role
	role.Principles = "新原则"
	_, err = s.UpdateRole(ctx, cmd("role2"), role, 1)
	require(t, err)
	gotRole, err := s.GetRole(ctx, string(role.ID))
	require(t, err)
	if gotRole.CurrentRevision != 2 {
		t.Fatal(gotRole)
	}
	_, err = s.UpdateRole(ctx, cmd("stale-role"), role, 1)
	wantCode(t, err, domain.ErrVersionConflict)
	_, err = s.UpdateProjectDoc(ctx, cmd("stale-doc"), d, 1)
	wantCode(t, err, domain.ErrVersionConflict)
	_, err = s.UpdateAppointment(ctx, cmd("stale-appointment"), appointment, 1)
	wantCode(t, err, domain.ErrVersionConflict)
	page, err := s.ListAppointments(ctx, domain.ListQuery{MemberID: "M"})
	require(t, err)
	if len(page.Appointments) != 1 || page.Appointments[0].RevokedAt == nil {
		t.Fatal(page)
	}
	archived := true
	page, err = s.ListProjectDocs(ctx, domain.ListQuery{ProjectID: project.ID, Archived: &archived})
	require(t, err)
	if len(page.ProjectDocs) != 1 || page.ProjectDocs[0].CurrentRevision != 3 {
		t.Fatal(page)
	}
	page, err = s.ListRoles(ctx, domain.ListQuery{Limit: 1})
	require(t, err)
	if len(page.Roles) != 1 || page.NextCursor == "" {
		t.Fatal(page)
	}
}

func TestPublicationCannotOverrideControlledFields(t *testing.T) {
	s, _ := fixture(t)
	req := request()
	req.RawMarkdown = "---\nbusiness_state: accepted\n---\n" + SpecStart + SpecEnd
	req.Document.Summary = "伪造已完成报告"
	result, err := s.PublishManualTask(context.Background(), cmd("controlled"), req)
	require(t, err)
	v, err := s.ReadRevision(context.Background(), result.RevisionIDs[0])
	require(t, err)
	h, body, err := ParseFrontmatter(v.RawMarkdown)
	require(t, err)
	parts, err := taskSections(body)
	require(t, err)
	if h.BusinessState != domain.BusinessPublished || parts["summary"] != "\n\n" || v.Structured.Task.Summary != "" {
		t.Fatal(v)
	}
}

func TestActiveAndUnknownRunGates(t *testing.T) {
	for _, state := range []domain.RunState{domain.RunQueued, domain.RunStarting, domain.RunRunning, domain.RunBlocked, domain.RunStopping, domain.RunUnknown} {
		t.Run(string(state), func(t *testing.T) {
			s, db := fixture(t)
			ctx := context.Background()
			project := createProject(t, s, "project", t.TempDir())
			req := request()
			req.Document.Task.ProjectID = project.ID
			result, err := s.PublishManualTask(ctx, cmd("task"), req)
			require(t, err)
			v, err := s.ReadRevision(ctx, result.RevisionIDs[0])
			require(t, err)
			_, err = db.Transact(ctx, cmd("run"), func(r store.TxRepository) error {
				if e := r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateMember, Member: &domain.Member{ID: "M", Name: "member", Harness: domain.HarnessCodex, Model: "model", Enabled: true, Version: 1}}); e != nil {
					return e
				}
				run := domain.Run{ID: "RUN", TaskID: domain.TaskID(v.DocID), MemberID: "M", Purpose: domain.RunPurposeExecute, State: state, AuthorizationChangeID: result.ChangeID, AuthorizationKey: "run", TaskRevisionID: v.ID, SpecRevision: 1, AppointmentRevisionID: "REV-SEED-ROLE-implementer-1", ServiceGeneration: 1, CreatedAt: time.Now().UTC()}
				if state == domain.RunStarting {
					run.State = domain.RunQueued
					if e := r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run}); e != nil {
						return e
					}
					run.State = state
					return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run, ExpectedRunState: domain.RunQueued})
				}
				return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run})
			})
			require(t, err)
			_, err = s.ArchiveProject(ctx, cmd("archive"), project.ID, 1, "归档")
			wantCode(t, err, domain.ErrInvalidTransition)
			_, err = s.PutProjectBinding(ctx, cmd("rebind"), PutProjectBindingRequest{ProjectID: project.ID, ExpectedVersion: 1, LocalWorkdir: t.TempDir()})
			wantCode(t, err, domain.ErrInvalidTransition)
			_, err = s.DeleteProjectBinding(ctx, cmd("delete"), deletion(project.ID, 1))
			wantCode(t, err, domain.ErrInvalidTransition)
		})
	}
}
