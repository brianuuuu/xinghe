package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
)

// New P0-4 database fixtures are retained, never automatically deleted.
func p04DB(t *testing.T) *DB {
	t.Helper()
	dir, err := os.MkdirTemp("", "xinghe-p04-store-")
	if err != nil {
		t.Fatal(err)
	}
	t.Log("retained database:", dir)
	return bootTest(t, dir).DB
}
func digest(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
func codeIs(t *testing.T, err error, code domain.ErrorCode) {
	t.Helper()
	var app *domain.AppError
	if !errors.As(err, &app) || app.Code != code {
		t.Fatalf("want %s, got %v", code, err)
	}
}
func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%v (%v)", err, errors.Unwrap(err))
	}
}
func command(p, k string) domain.CommandContext {
	return domain.CommandContext{PrincipalID: domain.PrincipalID(p), IdempotencyKey: k, RequestSHA256: digest(k)}
}
func testChange(id string) domain.Change {
	return domain.Change{ID: domain.ChangeID(id), PrincipalID: "admin", Action: "test", EntityType: domain.DocTypeTask, EntityID: id, RequestSHA256: digest(id), CreatedAt: time.Now().UTC()}
}
func testRevision(id string, n int64, parent domain.RevisionID) domain.Revision {
	return domain.Revision{ID: domain.RevisionID(fmt.Sprintf("%s-%d", id, n)), DocType: domain.DocTypeTask, DocID: id, RevNum: n, SpecRevision: 1, RawMarkdown: "中文\r\n", ContentSHA256: digest("中文\r\n"), ParentRevisionID: parent, ChangeID: domain.ChangeID("CH-" + id), CreatedAt: time.Now().UTC()}
}
func testEvent(id string, topic domain.OutboxTopic) domain.OutboxEvent {
	return domain.OutboxEvent{CauseID: id + "/" + string(topic), Topic: topic, EventType: "task.updated", AggregateType: "task", AggregateID: id, CreatedAt: time.Now().UTC()}
}
func insertTask(t *testing.T, db *DB, id string) domain.Task {
	t.Helper()
	var task domain.Task
	_, err := db.Transact(context.Background(), domain.CommandContext{}, func(r TxRepository) error {
		if err := r.AppendChange(testChange("CH-" + id)); err != nil {
			return err
		}
		rev := testRevision(id, 1, "")
		if err := r.AppendRevision(rev); err != nil {
			return err
		}
		task = domain.Task{ID: domain.TaskID(id), ProjectID: "P-inbox", Kind: domain.TaskKindExecution, Title: id, BusinessState: domain.BusinessPublished, CurrentRevisionID: rev.ID, CurrentRevision: 1, SpecRevision: 1, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
		return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateTask, Task: &task})
	})
	must(t, err)
	return task
}
func TestTransactIdempotencyAndRollback(t *testing.T) {
	db := p04DB(t)
	ctx := context.Background()
	cmd := command("alice", "publish")
	calls := 0
	fn := func(r TxRepository) error {
		calls++
		if err := r.AppendChange(testChange("C1")); err != nil {
			return err
		}
		rev := testRevision("R", 1, "")
		rev.ChangeID = "C1"
		if err := r.AppendRevision(rev); err != nil {
			return err
		}
		return r.AppendOutbox(testEvent("C1", domain.OutboxTopicSSEBroadcast))
	}
	first, err := db.Transact(ctx, cmd, fn)
	must(t, err)
	second, err := db.Transact(ctx, cmd, fn)
	must(t, err)
	if calls != 1 || !reflect.DeepEqual(first, second) || first.OutboxSeq == 0 || len(first.RevisionIDs) != 1 {
		t.Fatalf("bad replay: %d %+v %+v", calls, first, second)
	}
	cmd.RequestSHA256 = digest("different")
	_, err = db.Transact(ctx, cmd, fn)
	codeIs(t, err, domain.ErrIdempotencyConflict)
	if domain.ErrIdempotencyConflict.HTTPStatus() != 409 {
		t.Fatal("status")
	}
	cmd = command("bob", "publish")
	_, err = db.Transact(ctx, cmd, func(r TxRepository) error { return r.AppendChange(testChange("C2")) })
	must(t, err)
	wantScalar(t, db, "SELECT count(*) FROM idempotency_records", "2")
	sentinel := errors.New("abort")
	cmd = command("alice", "rollback")
	_, err = db.Transact(ctx, cmd, func(r TxRepository) error {
		if e := r.AppendChange(testChange("bad")); e != nil {
			return e
		}
		rev := testRevision("bad", 1, "")
		rev.ChangeID = "bad"
		if e := r.AppendRevision(rev); e != nil {
			return e
		}
		if e := r.AppendOutbox(testEvent("bad", domain.OutboxTopicSSEBroadcast)); e != nil {
			return e
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatal(err)
	}
	for _, q := range []string{"SELECT count(*) FROM changes WHERE id='bad'", "SELECT count(*) FROM revisions WHERE doc_id='bad'", "SELECT count(*) FROM outbox_events WHERE aggregate_id='bad'", "SELECT count(*) FROM idempotency_records WHERE idempotency_key='rollback'"} {
		wantScalar(t, db, q, "0")
	}
	_, err = db.Transact(ctx, cmd, func(r TxRepository) error { return r.AppendChange(testChange("recovered")) })
	must(t, err)
	for _, bad := range []domain.CommandContext{{IdempotencyKey: "x", RequestSHA256: digest("x")}, {PrincipalID: "p", IdempotencyKey: "x", RequestSHA256: "bad"}} {
		_, err = db.Transact(ctx, bad, fn)
		codeIs(t, err, domain.ErrInvalidRequest)
	}
}
func TestTransactConcurrentReplay(t *testing.T) {
	db := p04DB(t)
	var wg sync.WaitGroup
	results := make(chan domain.CommitResult, 8)
	errs := make(chan error, 8)
	calls := 0
	for range 8 {
		wg.Go(func() {
			v, e := db.Transact(context.Background(), command("p", "same"), func(r TxRepository) error { calls++; return r.AppendChange(testChange("concurrent")) })
			results <- v
			errs <- e
		})
	}
	wg.Wait()
	close(results)
	close(errs)
	for e := range errs {
		must(t, e)
	}
	for v := range results {
		if v.ChangeID != "concurrent" {
			t.Fatal(v)
		}
	}
	if calls != 1 {
		t.Fatal(calls)
	}
}
func TestTransactionFailureAndSnapshot(t *testing.T) {
	db := p04DB(t)
	ctx := context.Background()
	task := insertTask(t, db, "snapshot")
	must(t, db.View(ctx, func(r ReadRepository) error {
		before, e := r.Task(task.ID)
		if e != nil {
			return e
		}
		_, e = db.Transact(ctx, domain.CommandContext{}, func(w TxRepository) error {
			task.Title = "new"
			return w.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateTask, Task: &task})
		})
		if e != nil {
			return e
		}
		after, e := r.Task(task.ID)
		if e != nil {
			return e
		}
		if !reflect.DeepEqual(before, after) {
			t.Fatal("snapshot changed")
		}
		return nil
	}))
	_, err := db.Transact(ctx, command("p", "swallow"), func(r TxRepository) error {
		_ = r.AppendChange(testChange("swallowed"))
		_ = r.ApplyBusiness(domain.BusinessMutation{})
		return nil
	})
	codeIs(t, err, domain.ErrInvalidRequest)
	wantScalar(t, db, "SELECT count(*) FROM changes WHERE id='swallowed'", "0")
	_, err = db.Transact(ctx, command("p", "foreign"), func(r TxRepository) error { rev := testRevision("foreign", 1, ""); return r.AppendRevision(rev) })
	if err == nil {
		t.Fatal("deferred FK committed")
	}
	wantScalar(t, db, "SELECT count(*) FROM revisions WHERE doc_id='foreign'", "0")
	var escaped ReadRepository
	must(t, db.View(ctx, func(r ReadRepository) error { escaped = r; return nil }))
	if _, err = escaped.Task(task.ID); err == nil {
		t.Fatal("escaped repository works")
	}
	_, err = db.Transact(ctx, domain.CommandContext{}, func(r TxRepository) error { return r.AppendChange(testChange("still-usable")) })
	must(t, err)
}
func TestExpectedVersions(t *testing.T) {
	db := p04DB(t)
	task := insertTask(t, db, "versions")
	ctx := context.Background()
	expected := []domain.VersionExpectation{{DocType: domain.DocTypeTask, DocID: string(task.ID), CurrentRevision: 1, SpecRevision: 1, RevisionID: task.CurrentRevisionID}, {DocType: domain.DocTypeProject, DocID: "P-inbox", CurrentRevision: 1}, {DocType: domain.DocTypeRole, DocID: "implementer", CurrentRevision: 1}, {Target: domain.VersionAssistantPolicy, Version: 1}}
	_, err := db.Transact(ctx, domain.CommandContext{ExpectedVersions: expected}, func(TxRepository) error { return nil })
	must(t, err)
	for i, e := range expected {
		if e.Target != "" {
			e.Version++
		} else {
			e.CurrentRevision++
		}
		_, err = db.Transact(ctx, domain.CommandContext{ExpectedVersions: []domain.VersionExpectation{e}}, func(TxRepository) error { t.Fatalf("callback on conflict %d", i); return nil })
		codeIs(t, err, domain.ErrVersionConflict)
	}
}
func fenceFixture(t *testing.T, db *DB) domain.Fence {
	work := t.TempDir()
	task := insertTask(t, db, "fence")
	now := time.Now().UTC()
	expires := now.Add(time.Hour)
	_, err := db.Transact(context.Background(), domain.CommandContext{}, func(r TxRepository) error {
		member := domain.Member{ID: "M", Name: "member", Harness: domain.HarnessCodex, Model: "model", Enabled: true, Version: 1, CanBeAssistant: true}
		if e := r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateMember, Member: &member}); e != nil {
			return e
		}
		task.OwnerMemberID = "M"
		task.AppointmentRevisionID = "REV-SEED-ROLE-implementer-1"
		if e := r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateTask, Task: &task}); e != nil {
			return e
		}
		b := domain.ProjectBinding{ProjectID: "P-inbox", LocalWorkdir: work, CanonicalWorkdir: work, Version: 1, UpdatedAt: now}
		if e := r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateProjectBinding, ProjectBinding: &b}); e != nil {
			return e
		}

		run := domain.Run{ID: "RUN", TaskID: task.ID, MemberID: "M", Purpose: domain.RunPurposeExecute, State: domain.RunRunning, AuthorizationChangeID: "CH-fence", AuthorizationKey: "authorize", TaskRevisionID: task.CurrentRevisionID, SpecRevision: 1, AppointmentRevisionID: task.AppointmentRevisionID, LeaseEpoch: 7, ServiceGeneration: 1, CreatedAt: now}
		if e := r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run}); e != nil {
			return e
		}
		l := domain.Lease{TaskID: task.ID, RunID: run.ID, MemberID: "M", Epoch: 7, ServiceGeneration: 1, ExpiresAt: &expires}
		if e := r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateLease, Lease: &l}); e != nil {
			return e
		}
		return nil
	})
	must(t, err)
	return domain.Fence{TaskID: task.ID, RunID: "RUN", MemberID: "M", TaskRevisionID: task.CurrentRevisionID, SpecRevision: 1, AppointmentRevisionID: task.AppointmentRevisionID, LeaseEpoch: 7, ServiceGeneration: 1, BindingVersion: 1}
}
func TestFenceTaskAndAssistant(t *testing.T) {
	db := p04DB(t)
	f := fenceFixture(t, db)
	ctx := context.Background()
	check := func(f domain.Fence) error {
		_, e := db.Transact(ctx, domain.CommandContext{}, func(r TxRepository) error { return r.CheckFence(f) })
		return e
	}
	must(t, check(f))
	tests := []struct {
		name   string
		change func(*domain.Fence)
		code   domain.ErrorCode
	}{
		{"old generation", func(f *domain.Fence) { f.ServiceGeneration = 2 }, domain.ErrLeaseLost},
		{"old epoch", func(f *domain.Fence) { f.LeaseEpoch-- }, domain.ErrLeaseLost},
		{"wrong member", func(f *domain.Fence) { f.MemberID = "other" }, domain.ErrLeaseLost},
		{"wrong run", func(f *domain.Fence) { f.RunID = "other" }, domain.ErrLeaseLost},
		{"spec", func(f *domain.Fence) { f.SpecRevision++ }, domain.ErrVersionConflict},
		{"appointment", func(f *domain.Fence) { f.AppointmentRevisionID = "other" }, domain.ErrVersionConflict},
		{"binding", func(f *domain.Fence) { f.BindingVersion++ }, domain.ErrInputChanged},
		{"target", func(f *domain.Fence) { f.TargetSubmissionID = "other" }, domain.ErrInputChanged},
		{"input", func(f *domain.Fence) { f.InputRefs = []domain.FixedRef{{ObjectHash: digest("input")}} }, domain.ErrInputChanged},
		{"missing task", func(f *domain.Fence) { f.TaskID = "absent" }, domain.ErrLeaseLost},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) { bad := f; tc.change(&bad); codeIs(t, check(bad), tc.code) })
	}
	execTest(t, db, "UPDATE task_leases SET expires_at=?", time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano))
	codeIs(t, check(f), domain.ErrLeaseLost)
	execTest(t, db, "UPDATE task_leases SET expires_at='2099-01-01T00:00:00Z',service_generation=2")
	codeIs(t, check(f), domain.ErrLeaseLost)
	execTest(t, db, "UPDATE task_leases SET service_generation=1")
	for _, state := range []string{"cancelled", "accepted"} {
		execTest(t, db, "UPDATE tasks SET business_state=? WHERE id='fence'", state)
		codeIs(t, check(f), domain.ErrInvalidTransition)
	}
	execTest(t, db, "UPDATE tasks SET business_state='published' WHERE id='fence'")
	_, err := db.Transact(ctx, domain.CommandContext{}, func(r TxRepository) error {
		run, e := r.Run("RUN")
		if e != nil {
			return e
		}
		appointment := domain.Appointment{ID: "draft-appointment", MemberID: run.MemberID, RoleID: "implementer",
			RoleRevisionID: f.AppointmentRevisionID, CurrentRevisionID: "REV-draft-appointment-1", CurrentRevision: 1}
		change := testChange("CH-draft-appointment")
		if e = r.AppendChange(change); e != nil {
			return e
		}
		rev := domain.Revision{ID: appointment.CurrentRevisionID, DocType: domain.DocTypeAppointment, DocID: string(appointment.ID),
			RevNum: 1, SpecRevision: 1, RawMarkdown: "# Draft appointment", ChangeID: change.ID, CreatedAt: change.CreatedAt,
			Structured: domain.RevisionContent{Appointment: &appointment}}
		rev.ContentSHA256 = digest(rev.RawMarkdown)
		if e = r.AppendRevision(rev); e != nil {
			return e
		}
		if e = r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateAppointment, Appointment: &appointment}); e != nil {
			return e
		}
		run.ID = "DRAFT"
		run.TaskID = ""
		run.Purpose = domain.RunPurposeDraft
		run.PolicyVersion = 2
		run.AppointmentRevisionID = appointment.CurrentRevisionID
		run.AuthorizationKey = "draft"
		if e = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run}); e != nil {
			return e
		}
		p := domain.AssistantPolicy{MemberID: "M", AppointmentRevisionID: appointment.CurrentRevisionID, Level: domain.AssistantL1DraftOnly, Version: 2, UpdatedAt: time.Now().UTC()}
		return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateAssistantPolicy, AssistantPolicy: &p})
	})
	must(t, err)
	af := domain.Fence{RunID: "DRAFT", MemberID: "M", PolicyVersion: 2, AuthorizationChangeID: "CH-fence", ServiceGeneration: 1}
	must(t, check(af))
	bad := af
	bad.PolicyVersion = 1
	codeIs(t, check(bad), domain.ErrVersionConflict)
	bad.PolicyVersion = 0
	codeIs(t, check(bad), domain.ErrInvalidRequest)
	bad.PolicyVersion = -1
	codeIs(t, check(bad), domain.ErrInvalidRequest)
	bad = af
	bad.AuthorizationChangeID = "old"
	codeIs(t, check(bad), domain.ErrLeaseLost)
	bad = af
	bad.ServiceGeneration = 2
	codeIs(t, check(bad), domain.ErrLeaseLost)
}
func TestRunEventReplayAndOutbox(t *testing.T) {
	db := p04DB(t)
	fenceFixture(t, db)
	ctx := context.Background()
	event := domain.RunEvent{RunID: "RUN", Seq: 1, Kind: domain.ReportProgress, TargetType: domain.TargetTypeAdmin, TargetID: "admin", ContentSHA256: digest("event"), ReceivedAt: time.Now().UTC()}
	save := func() error {
		_, e := db.Transact(ctx, domain.CommandContext{}, func(r TxRepository) error {
			return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRunEvent, RunEvent: &event})
		})
		return e
	}
	must(t, save())
	must(t, save())
	event.ContentSHA256 = digest("different")
	codeIs(t, save(), domain.ErrIdempotencyConflict)
	wantScalar(t, db, "SELECT count(*) FROM run_events", "1")
	topics := []domain.OutboxTopic{domain.OutboxTopicExportRevision, domain.OutboxTopicSSEBroadcast, domain.OutboxTopicRuntimeWakeup}
	_, err := db.Transact(ctx, domain.CommandContext{}, func(r TxRepository) error {
		for i := range 3 {
			for _, topic := range topics {
				if e := r.AppendOutbox(testEvent(fmt.Sprint(i), topic)); e != nil {
					return e
				}
			}
		}
		return nil
	})
	must(t, err)
	for _, c := range []domain.Consumer{domain.ConsumerExporter, domain.ConsumerSSE, domain.ConsumerRuntimeWakeup} {
		events, e := db.ReadAfter(ctx, c, 0, 2)
		must(t, e)
		if len(events) != 2 || events[1].Seq <= events[0].Seq {
			t.Fatal(events)
		}
		topic, _ := consumerTopic(c)
		for _, ev := range events {
			if ev.Topic != topic {
				t.Fatal(ev)
			}
		}
		next := events[1].Seq
		must(t, db.Ack(ctx, c, 0, next))
		codeIs(t, db.Ack(ctx, c, 0, next), domain.ErrVersionConflict)
		must(t, db.Ack(ctx, c, next, next))
		codeIs(t, db.Ack(ctx, c, next, next-1), domain.ErrInvalidRequest)
		rest, e := db.ReadAfter(ctx, c, next, 10)
		must(t, e)
		if len(rest) != 1 {
			t.Fatal(rest)
		}
		cursor, e := db.Cursor(ctx, c)
		must(t, e)
		if cursor != next {
			t.Fatal(cursor)
		}
	}
}
func TestRevisionAndSubmissionValidation(t *testing.T) {
	db := p04DB(t)
	ctx := context.Background()
	insertTask(t, db, "chain")
	rev := testRevision("chain", 2, "chain-1")
	_, err := db.Transact(ctx, domain.CommandContext{}, func(r TxRepository) error { return r.AppendRevision(rev) })
	must(t, err)
	for _, bad := range []domain.Revision{testRevision("chain", 4, "chain-2"), testRevision("chain", 3, "chain-1")} {
		_, err = db.Transact(ctx, domain.CommandContext{}, func(r TxRepository) error { return r.AppendRevision(bad) })
		codeIs(t, err, domain.ErrVersionConflict)
	}
	rev = testRevision("chain", 3, "chain-2")
	rev.RawMarkdown = "tampered"
	_, err = db.Transact(ctx, domain.CommandContext{}, func(r TxRepository) error { return r.AppendRevision(rev) })
	codeIs(t, err, domain.ErrIntegrityError)
	_, err = db.Transact(ctx, domain.CommandContext{}, func(r TxRepository) error {
		return r.AppendSubmission(domain.Submission{BaseSnapshotHash: digest("base")})
	})
	codeIs(t, err, domain.ErrInvalidSubmission)
}

func TestClosedMutationRoundTrips(t *testing.T) {
	db := p04DB(t)
	f := fenceFixture(t, db)
	ctx := context.Background()
	now := time.Now().UTC()
	zero := 0.0
	_, err := db.Transact(ctx, domain.CommandContext{}, func(r TxRepository) error {
		role := domain.Role{ID: "custom-role", Name: "role", CurrentRevisionID: "REV-round-role", CurrentRevision: 1}
		appointment := domain.Appointment{ID: "appointment", MemberID: "M", RoleID: "custom-role", CurrentRevisionID: "REV-round-appointment", CurrentRevision: 1}
		doc := domain.ProjectDoc{ID: "shared", ProjectID: "P-inbox", Name: "shared", CurrentRevisionID: "REV-round-doc", CurrentRevision: 1}
		if e := r.AppendChange(testChange("round-documents")); e != nil {
			return e
		}
		for _, v := range []domain.Revision{
			{ID: role.CurrentRevisionID, DocType: domain.DocTypeRole, DocID: string(role.ID), Structured: domain.RevisionContent{Role: &role}},
			{ID: appointment.CurrentRevisionID, DocType: domain.DocTypeAppointment, DocID: string(appointment.ID), Structured: domain.RevisionContent{Appointment: &appointment}},
			{ID: doc.CurrentRevisionID, DocType: domain.DocTypeProjectDoc, DocID: doc.ID, Structured: domain.RevisionContent{ProjectDoc: &doc}},
		} {
			v.RevNum = 1
			v.SpecRevision = 1
			v.ChangeID = "round-documents"
			v.CreatedAt = now
			v.RawMarkdown = "# fixture"
			v.ContentSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(v.RawMarkdown)))
			if e := r.AppendRevision(v); e != nil {
				return e
			}
		}

		pool := domain.QuotaPool{ID: "pool", Name: "pool", Provider: "provider", Kind: domain.QuotaPoolKindBudget, Unit: "token", UsedValue: &zero, Measurement: domain.QuotaMeasurementCalibrated, Version: 1}
		usage := domain.UsageRecord{ID: "usage", PoolID: "pool", MemberID: "M", RunID: "RUN", CauseID: "usage-cause", Kind: domain.UsageRecordKindReport, Amount: &zero, Unit: "token", CreatedAt: now}
		draft := domain.AssistantDraft{ID: "decision", TaskID: f.TaskID, RunID: "RUN", MemberID: "M", PolicyVersion: 1, Kind: domain.AssistantDraftKindNeedClarification, Status: domain.AssistantDraftStatusPendingConfirm, Action: domain.DirectiveSupplement, Questions: []string{"Question?"}, Version: 1, CreatedAt: now}
		message := domain.Message{ID: "message1", TaskID: f.TaskID, SenderType: domain.SenderTypeMember, SenderID: "M", TargetType: domain.TargetTypeAdmin, TargetID: "admin", Report: domain.ReportProgress, Body: "hello", CreatedAt: now}
		for _, m := range []domain.BusinessMutation{
			{Kind: domain.BusinessMutateRole, Role: &role}, {Kind: domain.BusinessMutateAppointment, Appointment: &appointment}, {Kind: domain.BusinessMutateProjectDoc, ProjectDoc: &doc}, {Kind: domain.BusinessMutateQuotaPool, QuotaPool: &pool}, {Kind: domain.BusinessMutateUsageRecord, UsageRecord: &usage}, {Kind: domain.BusinessMutateAssistantDraft, AssistantDraft: &draft}, {Kind: domain.BusinessMutateMessage, Message: &message},
		} {
			if e := r.ApplyBusiness(m); e != nil {
				return e
			}
		}
		message.ID = "message2"
		message.SenderType = domain.SenderTypeAdmin
		message.SenderID = "admin"
		message.TargetType = domain.TargetTypeMember
		message.TargetID = "M"
		message.Report = ""
		message.Directive = domain.DirectiveAssign
		if e := r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateMessage, Message: &message}); e != nil {
			return e
		}
		lock := domain.WorkdirLock{CanonicalWorkdir: "work", RunID: "RUN", Epoch: 7, ServiceGeneration: 1, AcquiredAt: &now}
		if e := r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateWorkdirLock, WorkdirLock: &lock}); e != nil {
			return e
		}
		audit := domain.RuntimeAudit{ID: "audit", RunID: "RUN", PrincipalID: "system", Action: "test", SubjectID: "RUN", Details: domain.RuntimeAuditDetails{Message: "detail"}, CreatedAt: now}
		if e := r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRuntimeAudit, RuntimeAudit: &audit}); e != nil {
			return e
		}
		run, e := r.Run("RUN")
		if e != nil {
			return e
		}
		exit := 0
		run.ExitCode = &exit
		if e = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run}); e != nil {
			return e
		}
		return nil
	})
	must(t, err)
	result, err := db.Transact(ctx, domain.CommandContext{}, func(r TxRepository) error {
		sub := domain.Submission{ID: "submission", TaskID: f.TaskID, TaskRevisionID: f.TaskRevisionID, SpecRevision: 1, AppointmentRevisionID: f.AppointmentRevisionID, RunID: "RUN", MemberID: "M", LeaseEpoch: 7, Outcome: domain.SubmissionOutcomeCompleted, ReportRevisionID: f.TaskRevisionID, BaseSnapshotHash: digest("base"), ResultSnapshotHash: digest("result"), SubmittedBy: "M", ChangeID: "CH-fence", CreatedAt: now}
		return r.AppendSubmission(sub)
	})
	must(t, err)
	if result.SubmissionID != "submission" {
		t.Fatal(result)
	}
	must(t, db.View(ctx, func(r ReadRepository) error {
		a, e := r.Authority(domain.AuthorityQuery{TaskID: f.TaskID, RunID: "RUN", MemberID: "M", AppointmentID: "appointment", DecisionID: "decision"})
		if e != nil {
			return e
		}
		if a.Decision.ID != "decision" || len(a.Decision.Questions) != 1 || a.Decision.Questions[0] != "Question?" || a.Appointment.MemberID != "M" || a.Run.ExitCode == nil || *a.Run.ExitCode != 0 {
			t.Fatalf("bad authority: %+v %+v", a.Decision, a.Run)
		}
		sub, e := r.Submission("submission")
		if e != nil {
			return e
		}
		if sub.BaseSnapshotHash != digest("base") || !sub.CreatedAt.Equal(now) {
			t.Fatal(sub)
		}
		for _, kind := range []domain.ListKind{domain.ListProjects, domain.ListTasks, domain.ListRevisions, domain.ListSubmissions, domain.ListRuns, domain.ListMembers, domain.ListMessages, domain.ListDecisions} {
			p, e := r.List(domain.ListQuery{Kind: kind, Limit: 100})
			if e != nil {
				return e
			}
			if kind == domain.ListMessages && (len(p.Messages) != 2 || p.Messages[0].Report != domain.ReportProgress || p.Messages[1].Directive != domain.DirectiveAssign) {
				t.Fatal(p)
			}
		}
		return nil
	}))
	// Full positive review-target fence and mismatched snapshot-pair rejection.
	execTest(t, db, "UPDATE tasks SET target_submission_id='submission' WHERE id='fence'")
	f.TargetSubmissionID = "submission"
	_, err = db.Transact(ctx, domain.CommandContext{}, func(r TxRepository) error { return r.CheckFence(f) })
	must(t, err)
	wantScalar(t, db, "SELECT used_value FROM quota_pools WHERE id='pool'", "0")
}
func TestListPaginationDoesNotAliasJSON(t *testing.T) {
	db := p04DB(t)
	ctx := context.Background()
	for _, id := range []string{"page-a", "page-b", "page-c"} {
		task := insertTask(t, db, id)
		task.FileScope = []string{id + "/**"}
		_, err := db.Transact(ctx, domain.CommandContext{}, func(r TxRepository) error {
			return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateTask, Task: &task})
		})
		must(t, err)
	}
	must(t, db.View(ctx, func(r ReadRepository) error {
		p, e := r.List(domain.ListQuery{Kind: domain.ListTasks, Limit: 2})
		if e != nil {
			return e
		}
		if p.NextCursor != "page-b" || len(p.Tasks) != 2 || p.Tasks[0].FileScope[0] != "page-a/**" || p.Tasks[1].FileScope[0] != "page-b/**" {
			t.Fatal(p)
		}
		next, e := r.List(domain.ListQuery{Kind: domain.ListTasks, Limit: 2, Cursor: p.NextCursor})
		if e != nil {
			return e
		}
		if len(next.Tasks) != 1 || next.Tasks[0].ID != "page-c" || next.NextCursor != "" {
			t.Fatal(next)
		}
		return nil
	}))
}
func TestCancelledAndPanickedTransactionsRollback(t *testing.T) {
	db := p04DB(t)
	ctx, cancel := context.WithCancel(context.Background())
	_, err := db.Transact(ctx, command("p", "cancel"), func(r TxRepository) error {
		if e := r.AppendChange(testChange("cancel")); e != nil {
			return e
		}
		cancel()
		return nil
	})
	if err == nil {
		t.Fatal("cancel committed")
	}
	wantScalar(t, db, "SELECT count(*) FROM changes WHERE id='cancel'", "0")
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("expected panic")
			}
		}()
		_, _ = db.Transact(context.Background(), command("p", "panic"), func(r TxRepository) error { must(t, r.AppendChange(testChange("panic"))); panic("test") })
	}()
	wantScalar(t, db, "SELECT count(*) FROM changes WHERE id='panic'", "0")
	_, err = db.Transact(context.Background(), command("p", "after-panic"), func(r TxRepository) error { return r.AppendChange(testChange("after-panic")) })
	must(t, err)
}

func TestExpectedEntityVersionsAndTaskBaselines(t *testing.T) {
	db := p04DB(t)
	f := fenceFixture(t, db)
	ctx := context.Background()
	expectations := []domain.VersionExpectation{{Target: domain.VersionMember, DocID: "M", Version: 1}, {Target: domain.VersionProjectBinding, DocID: "P-inbox", Version: 1}, {Target: domain.VersionAssistantPolicy, Version: 1}}
	_, err := db.Transact(ctx, domain.CommandContext{ExpectedVersions: expectations}, func(TxRepository) error { return nil })
	must(t, err)
	for _, e := range expectations {
		e.Version++
		_, err = db.Transact(ctx, domain.CommandContext{ExpectedVersions: []domain.VersionExpectation{e}}, func(TxRepository) error { t.Fatal("callback after version conflict"); return nil })
		codeIs(t, err, domain.ErrVersionConflict)
	}
	for _, e := range []domain.VersionExpectation{{DocType: domain.DocTypeTask, DocID: string(f.TaskID), RevisionID: "old"}, {DocType: domain.DocTypeTask, DocID: string(f.TaskID), SpecRevision: 2}, {DocType: domain.DocTypeTask, DocID: string(f.TaskID), SubmissionID: "old"}} {
		_, err = db.Transact(ctx, domain.CommandContext{ExpectedVersions: []domain.VersionExpectation{e}}, func(TxRepository) error { t.Fatal("callback after baseline conflict"); return nil })
		codeIs(t, err, domain.ErrVersionConflict)
	}
}
