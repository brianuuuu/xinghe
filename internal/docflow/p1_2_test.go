package docflow

import (
	"context"
	"testing"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/member"
	"github.com/brianuuuu/xinghe/internal/store"
)

func assignedMember(t *testing.T, s *Service) (domain.Member, domain.RevisionID) {
	t.Helper()
	ctx := context.Background()
	_, e := s.CreateMember(ctx, cmd("member"), domain.Member{Name: "成员", Harness: domain.HarnessCodex, Model: "fixed", Enabled: true})
	require(t, e)
	page, e := s.ListMembers(ctx, domain.ListQuery{Limit: 100})
	require(t, e)
	m := page.Members[0]
	roles, e := s.List(ctx, domain.ListQuery{Kind: domain.ListRoles, Limit: 100})
	require(t, e)
	result, e := s.CreateAppointment(ctx, cmd("appoint"), domain.Appointment{MemberID: m.ID, RoleRevisionID: roles.Roles[0].CurrentRevisionID})
	require(t, e)
	return m, result.RevisionIDs[0]
}
func TestMemberCRUD(t *testing.T) {
	s, _ := fixture(t)
	ctx := context.Background()
	m, _ := assignedMember(t, s)
	got, e := s.GetMember(ctx, m.ID)
	require(t, e)
	if got.Model != "fixed" {
		t.Fatal(got)
	}
	model := "changed"
	h := domain.HarnessAntigravity
	for i, p := range []member.MemberPatch{{Model: &model}, {Harness: &h}} {
		_, e = s.UpdateMember(ctx, cmd(string(rune('a'+i))), m.ID, p, 1)
		wantCode(t, e, domain.ErrInvalidRequest)
	}
	name := "renamed"
	enabled := false
	_, e = s.UpdateMember(ctx, cmd("update-member"), m.ID, member.MemberPatch{Name: &name, Enabled: &enabled}, 1)
	require(t, e)
	got, e = s.GetMember(ctx, m.ID)
	require(t, e)
	if got.Version != 2 || got.Enabled || got.Name != name {
		t.Fatal(got)
	}
	_, e = s.UpdateMember(ctx, cmd("stale-member"), m.ID, member.MemberPatch{}, 1)
	wantCode(t, e, domain.ErrVersionConflict)
	_, e = s.UpdateMember(ctx, cmd("missing-version"), m.ID, member.MemberPatch{}, 0)
	wantCode(t, e, domain.ErrPreconditionRequired)
}
func TestAssignTaskAndEpoch(t *testing.T) {
	s, db := fixture(t)
	ctx := context.Background()
	m, appt := assignedMember(t, s)
	result, e := s.PublishManualTask(ctx, cmd("publish"), request())
	require(t, e)
	rev, e := s.ReadRevision(ctx, result.RevisionIDs[0])
	require(t, e)
	tid := domain.TaskID(rev.DocID)
	page, e := s.List(ctx, domain.ListQuery{Kind: domain.ListRuns, Limit: 100})
	require(t, e)
	events, e := db.ReadAfter(ctx, domain.ConsumerRuntimeWakeup, 0, 100)
	require(t, e)
	if len(page.Runs) != 0 || len(events) != 0 {
		t.Fatal("publication woke CLI")
	}
	req := AssignTaskRequest{TaskID: tid, MemberID: m.ID, AppointmentRevisionID: appt, ExpectedRevision: 1, ExpectedSpecRevision: 1}
	result, e = s.AssignTask(ctx, adminAction("assign"), req)
	require(t, e)
	replay, e := s.AssignTask(ctx, adminAction("assign"), req)
	require(t, e)
	if replay.ChangeID != result.ChangeID {
		t.Fatal("replay")
	}
	page, e = s.List(ctx, domain.ListQuery{Kind: domain.ListRuns, Limit: 100})
	require(t, e)
	if len(page.Runs) != 1 {
		t.Fatal(page)
	}
	run := page.Runs[0]
	if run.State != domain.RunQueued || run.LeaseEpoch != 1 || run.SpecRevision != 2 || run.AuthorizationChangeID != result.ChangeID || len(run.ContextRefs) < 2 {
		t.Fatal(run)
	}
	require(t, db.View(ctx, func(r store.ReadRepository) error {
		a, e := r.Authority(domain.AuthorityQuery{TaskID: tid})
		if e == nil && (a.Lease.RunID != run.ID || a.Lease.Epoch != 1) {
			t.Fatal(a)
		}
		return e
	}))
	msgs, e := s.List(ctx, domain.ListQuery{Kind: domain.ListMessages, TaskID: tid, Limit: 100})
	require(t, e)
	if len(msgs.Messages) != 1 || msgs.Messages[0].RunID != run.ID {
		t.Fatal(msgs)
	}
	causes := map[string]bool{}
	for _, c := range []domain.Consumer{domain.ConsumerExporter, domain.ConsumerSSE, domain.ConsumerRuntimeWakeup} {
		ev, e := db.ReadAfter(ctx, c, 0, 100)
		require(t, e)
		n := 0
		for _, v := range ev {
			if v.Payload.ChangeID == result.ChangeID {
				if causes[v.CauseID] {
					t.Fatal("duplicate cause")
				}
				causes[v.CauseID] = true
				n++
			}
		}
		if n != 1 {
			t.Fatal(c, n)
		}
	}
	req.ExpectedRevision = 2
	req.ExpectedSpecRevision = 2
	_, e = s.AssignTask(ctx, adminAction("active"), req)
	wantCode(t, e, domain.ErrInvalidTransition)
	run.State = domain.RunUnknown
	_, e = db.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
		return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run})
	})
	require(t, e)
	_, e = s.AssignTask(ctx, adminAction("unknown"), req)
	wantCode(t, e, domain.ErrRunUnknown)
	run.State = domain.RunFailed
	_, e = db.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
		return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run})
	})
	require(t, e)
	_, e = s.AssignTask(ctx, adminAction("again"), req)
	require(t, e)
	require(t, db.View(ctx, func(r store.ReadRepository) error {
		a, e := r.Authority(domain.AuthorityQuery{TaskID: tid})
		if e == nil && (a.Lease.Epoch != 2 || a.Task.SpecRevision != 2) {
			t.Fatal(a)
		}
		return e
	}))
}
func TestPublishAssignAtomicAndDependency(t *testing.T) {
	s, _ := fixture(t)
	ctx := context.Background()
	m, appt := assignedMember(t, s)
	req := request()
	req.Assign = true
	req.Assignment = AssignTaskRequest{MemberID: m.ID, AppointmentRevisionID: "missing"}
	_, e := s.PublishManualTask(ctx, cmd("bad-combined"), req)
	wantCode(t, e, domain.ErrNotFound)
	if taskCount(t, s.transactions.(*store.DB)) != 0 {
		t.Fatal("partial publish")
	}
	req.Assignment.AppointmentRevisionID = appt
	result, e := s.PublishManualTask(ctx, cmd("combined"), req)
	require(t, e)
	if len(result.RevisionIDs) != 2 {
		t.Fatal(result)
	}
	rev, e := s.ReadRevision(ctx, result.RevisionIDs[1])
	require(t, e)
	downstream := request()
	downstream.Document.Task.DependsOn = []domain.TaskID{domain.TaskID(rev.DocID)}
	downstream.Assign = true
	downstream.Assignment = req.Assignment
	_, e = s.PublishManualTask(ctx, cmd("dependency"), downstream)
	wantCode(t, e, domain.ErrDependencyUnmet)
	if taskCount(t, s.transactions.(*store.DB)) != 1 {
		t.Fatal("dependency rollback")
	}
}
func TestAssignGatesInTransaction(t *testing.T) {
	s, db := fixture(t)
	ctx := context.Background()
	m, appt := assignedMember(t, s)
	result, e := s.PublishManualTask(ctx, cmd("publish"), request())
	require(t, e)
	rev, e := s.ReadRevision(ctx, result.RevisionIDs[0])
	require(t, e)
	original := rev.Structured.Task.Task
	req := AssignTaskRequest{TaskID: original.ID, MemberID: m.ID, AppointmentRevisionID: appt, ExpectedRevision: 1, ExpectedSpecRevision: 1}
	for _, mode := range []string{"blocked", "clarification", "group", "acceptance", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			task := original
			switch mode {
			case "blocked":
				task.BlockReason = "blocked"
			case "clarification":
				task.ClarificationPending = true
			case "group":
				task.Kind = domain.TaskKindGroup
			case "acceptance":
				task.Kind = domain.TaskKindAcceptance
			case "cancelled":
				task.BusinessState = domain.BusinessCancelled
			}
			_, e := db.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
				return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateTask, Task: &task})
			})
			require(t, e)
			_, e = s.AssignTask(ctx, adminAction(mode), req)
			wantCode(t, e, domain.ErrInvalidTransition)
		})
	}
	_, e = db.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
		return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateTask, Task: &original})
	})
	require(t, e)
	disabled := false
	_, e = s.UpdateMember(ctx, cmd("disable"), m.ID, member.MemberPatch{Enabled: &disabled}, 1)
	require(t, e)
	_, e = s.AssignTask(ctx, adminAction("disabled-assign"), req)
	wantCode(t, e, domain.ErrInvalidTransition)
	enabled := true
	poolID := domain.QuotaPoolID("pool")
	_, e = db.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
		return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateQuotaPool, QuotaPool: &domain.QuotaPool{ID: poolID, Name: "pool", Provider: "provider", Kind: domain.QuotaPoolKindWindow, Unit: "tokens", Measurement: domain.QuotaMeasurementUnknown, Version: 1}})
	})
	require(t, e)
	_, e = s.UpdateMember(ctx, cmd("enable"), m.ID, member.MemberPatch{Enabled: &enabled, QuotaPoolID: &poolID}, 2)
	require(t, e)
	_, e = s.AssignTask(ctx, adminAction("quota-unknown"), req)
	wantCode(t, e, domain.ErrQuotaUnknown)
	req.UnknownQuotaAck = true
	_, e = s.AssignTask(ctx, adminAction("quota-ack"), req)
	require(t, e)
}

func TestReviewAssignUsesActiveSubmission(t *testing.T) {
	s, db := fixture(t)
	ctx := context.Background()
	author, appt := assignedMember(t, s)
	req := request()
	req.Assign = true
	req.Assignment = AssignTaskRequest{MemberID: author.ID, AppointmentRevisionID: appt}
	published, e := s.PublishManualTask(ctx, cmd("source"), req)
	require(t, e)
	v, e := s.ReadRevision(ctx, published.RevisionIDs[1])
	require(t, e)
	source := v.Structured.Task.Task
	runs, e := s.List(ctx, domain.ListQuery{Kind: domain.ListRuns, Limit: 100})
	require(t, e)
	run := runs.Runs[0]
	_, e = db.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
		now := source.UpdatedAt
		if e := r.AppendChange(domain.Change{ID: "submit", PrincipalID: "admin", Action: "fixture-submit", CreatedAt: now}); e != nil {
			return e
		}
		if e := r.AppendRevision(domain.Revision{ID: "report", DocType: domain.DocTypeReport, DocID: "report", RevNum: 1, SpecRevision: 1, RawMarkdown: "report", ContentSHA256: hash("report"), ChangeID: "submit", CreatedAt: now}); e != nil {
			return e
		}
		if e := r.AppendSubmission(domain.Submission{ID: "submission", TaskID: source.ID, TaskRevisionID: v.ID, SpecRevision: source.SpecRevision, AppointmentRevisionID: appt, RunID: run.ID, MemberID: author.ID, LeaseEpoch: 1, Outcome: domain.SubmissionOutcomeCompleted, ReportRevisionID: "report", SubmittedBy: "admin", ChangeID: "submit", CreatedAt: now}); e != nil {
			return e
		}
		source.BusinessState = domain.BusinessSubmitted
		source.ActiveSubmissionID = "submission"
		return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateTask, Task: &source})
	})
	require(t, e)
	_, e = s.CreateMember(ctx, cmd("reviewer"), domain.Member{Name: "reviewer", Harness: domain.HarnessAntigravity, Model: "fixed", Enabled: true})
	require(t, e)
	members, e := s.ListMembers(ctx, domain.ListQuery{})
	require(t, e)
	var reviewer domain.Member
	for _, m := range members.Members {
		if m.ID != author.ID {
			reviewer = m
		}
	}
	roles, e := s.List(ctx, domain.ListQuery{Kind: domain.ListRoles, Limit: 100})
	require(t, e)
	appointment, e := s.CreateAppointment(ctx, cmd("reviewer-appoint"), domain.Appointment{MemberID: reviewer.ID, RoleRevisionID: roles.Roles[0].CurrentRevisionID})
	require(t, e)
	review := request()
	review.Document.Task.Kind = domain.TaskKindReview
	review.Document.Task.FileScope = nil
	review.Document.Task.TargetSubmissionID = "submission"
	review.Document.Task.DependsOn = []domain.TaskID{source.ID}
	review.Assign = true
	review.Assignment = AssignTaskRequest{MemberID: reviewer.ID, AppointmentRevisionID: appointment.RevisionIDs[0]}
	source.ActiveSubmissionID = ""
	_, e = db.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
		return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateTask, Task: &source})
	})
	require(t, e)
	_, e = s.PublishManualTask(ctx, cmd("stale-review"), review)
	wantCode(t, e, domain.ErrDependencyUnmet)
	source.ActiveSubmissionID = "submission"
	_, e = db.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
		return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateTask, Task: &source})
	})
	require(t, e)
	_, e = s.PublishManualTask(ctx, cmd("valid-review"), review)
	require(t, e)
	runs, e = s.List(ctx, domain.ListQuery{Kind: domain.ListRuns, MemberID: reviewer.ID, Limit: 100})
	require(t, e)
	if len(runs.Runs) != 1 || runs.Runs[0].Purpose != domain.RunPurposeReview {
		t.Fatal(runs)
	}
}
