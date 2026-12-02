package docflow

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

func p25Member(t *testing.T, s *Service, name string, assistant bool, pool domain.QuotaPoolID) (domain.MemberID, domain.RevisionID) {
	t.Helper()
	ctx := t.Context()
	m, err := s.CreateMember(ctx, cmd("member-"+name), domain.Member{Name: name, Enabled: true,
		Harness: domain.HarnessCodex, Model: "fixed", CanBeAssistant: assistant, QuotaPoolID: pool})
	require(t, err)
	memberID := domain.MemberID(m.EntityID)
	appt, err := s.CreateAppointment(ctx, cmd("appointment-"+name), domain.Appointment{MemberID: memberID, RoleRevisionID: "REV-SEED-ROLE-implementer-1"})
	require(t, err)
	return memberID, appt.RevisionIDs[0]
}

func p25Policy(t *testing.T, s *Service, key string, version int64, member domain.MemberID, appointment domain.RevisionID) domain.CommitResult {
	t.Helper()
	res, err := s.UpdateAssistantPolicy(t.Context(), adminAction(key), UpdateAssistantPolicyRequest{
		ExpectedVersion: version, Level: domain.AssistantL1DraftOnly, MemberID: member, AppointmentRevisionID: appointment,
	})
	require(t, err)
	return res
}

func p25Decision(t *testing.T, s *Service, key string, req CreateDecisionRequest) domain.AssistantDraft {
	t.Helper()
	req.Mode = "manual"
	res, err := s.CreateDecision(t.Context(), adminAction(key), req)
	require(t, err)
	if res.Decision == nil || res.Decision.Status != domain.AssistantDraftStatusPendingConfirm {
		t.Fatalf("missing pending decision: %+v", res)
	}
	return *res.Decision
}

func p25Confirmation(d domain.AssistantDraft) ConfirmDecisionRequest {
	return ConfirmDecisionRequest{ExpectedVersion: d.Version, BaseRefs: d.BaseRefs, Confirmed: true}
}

func p25Run(t *testing.T, db *store.DB, id domain.RunID) (run domain.Run) {
	t.Helper()
	require(t, db.View(t.Context(), func(r store.ReadRepository) (err error) {
		run, err = r.Run(id)
		return err
	}))
	return run
}

func TestP25ClarificationAndExplicitConfirmation(t *testing.T) {
	s, db := fixture(t)
	ctx := t.Context()
	clarify := p25Decision(t, s, "clarification", CreateDecisionRequest{Kind: domain.AssistantDraftKindNeedClarification,
		Questions: []string{"Which file?"}, PartialFields: json.RawMessage(`{"title":"Editing only"}`)})
	proposal := p25Decision(t, s, "proposal", CreateDecisionRequest{Kind: domain.AssistantDraftKindActionProposal, Action: "create_task",
		Payload: json.RawMessage(`{"spec":{"title":"Formal task","goal":"Deliver work","acceptance_criteria":["Review evidence"]}}`)})
	unconfirmed := p25Confirmation(proposal)
	unconfirmed.Confirmed = false
	_, err := s.ConfirmDecision(ctx, adminAction("no-confirmation"), proposal.ID, unconfirmed)
	wantCode(t, err, domain.ErrAssistantConfirmationRequired)
	stillPending, err := s.GetDecision(ctx, proposal.ID)
	require(t, err)
	if !reflect.DeepEqual(stillPending, proposal) {
		t.Fatalf("unconfirmed proposal changed: %+v", stillPending)
	}
	old := p25Confirmation(clarify)
	answers := map[string]string{"Which file?": "notes.md"}
	edited, err := s.UpdateDecision(ctx, adminAction("edit-clarification"), clarify.ID, UpdateDecisionRequest{
		ExpectedVersion: clarify.Version, Answers: &answers,
	})
	require(t, err)
	if edited.Decision.Version != clarify.Version+1 {
		t.Fatalf("candidate edit did not increment version: %+v", edited.Decision)
	}
	_, err = s.ConfirmDecision(ctx, adminAction("confirm-old-version"), clarify.ID, old)
	wantCode(t, err, domain.ErrVersionConflict)
	drafts, err := s.List(ctx, domain.ListQuery{Kind: domain.ListTaskDrafts, Limit: 10})
	require(t, err)
	if len(drafts.TaskDrafts) != 0 {
		t.Fatalf("unconfirmed or outdated candidate created editing drafts: %+v", drafts.TaskDrafts)
	}
	res, err := s.ConfirmDecision(ctx, adminAction("confirm-clarification"), clarify.ID, p25Confirmation(*edited.Decision))
	require(t, err)
	if res.Decision.Status != domain.AssistantDraftStatusConfirmed || !reflect.DeepEqual(res.Decision.Answers, answers) ||
		len(res.DraftIDs) != 1 || len(res.RevisionIDs) != 0 || res.RunID != "" {
		t.Fatalf("unexpected clarification result: %+v", res)
	}
	draft, err := s.GetTaskDraft(ctx, res.DraftIDs[0])
	require(t, err)
	if draft.Status != domain.TaskDraftStatusEditing || draft.TaskID != "" || draft.Draft.Task.Title != "Editing only" {
		t.Fatalf("unexpected editing draft: %+v", draft)
	}
	wakes, err := db.ReadAfter(ctx, domain.ConsumerRuntimeWakeup, 0, 100)
	require(t, err)
	runs, err := s.List(ctx, domain.ListQuery{Kind: domain.ListRuns, Limit: 10})
	require(t, err)
	if taskCount(t, db) != 0 || len(wakes) != 0 || len(runs.Runs) != 0 {
		t.Fatalf("unconfirmed proposal or clarification caused formal work: wakes=%+v runs=%+v", wakes, runs.Runs)
	}
}

func TestP25PolicySwitchStalesDecisionsAndStopsOnlyDraftRuns(t *testing.T) {
	s, db, business := deliveryFixture(t, false)
	ctx := t.Context()
	first, firstAppt := p25Member(t, s, "assistant-a", true, "")
	next, nextAppt := p25Member(t, s, "assistant-b", true, "")
	p25Policy(t, s, "enable-first", 1, first, firstAppt)
	pending := []domain.AssistantDraft{
		p25Decision(t, s, "pending-a", CreateDecisionRequest{Questions: []string{"Which approach?"}}),
		p25Decision(t, s, "pending-b", CreateDecisionRequest{Action: "cancel",
			Payload:  json.RawMessage(fmt.Sprintf(`{"task_id":%q,"reason":"obsolete"}`, business.TaskID)),
			BaseRefs: []domain.VersionExpectation{taskBaseRef(actionHead(t, s, business.TaskID))}}),
	}
	requestDraft := func(key string) domain.RunID {
		result, err := s.CreateDecision(ctx, adminAction(key), CreateDecisionRequest{Mode: "assistant", Intent: "Review the brief"})
		require(t, err)
		if result.RunID == "" {
			t.Fatal("missing draft run")
		}
		return result.RunID
	}
	running, queued := requestDraft("running-draft"), requestDraft("queued-draft")
	deliveryMutate(t, db, func(r store.TxRepository) error {
		run, err := r.Run(running)
		if err != nil {
			return err
		}
		run.State = domain.RunRunning
		return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run})
	})
	businessBefore := p25Run(t, db, business.RunID)
	result := p25Policy(t, s, "switch-assistant", 2, next, nextAppt)
	if result.StaleDecisions != len(pending) || result.AssistantPolicy.Version != 3 || result.AssistantPolicy.MemberID != next {
		t.Fatalf("unexpected switch result: %+v", result)
	}
	for _, before := range pending {
		got, err := s.GetDecision(ctx, before.ID)
		require(t, err)
		if got.Status != domain.AssistantDraftStatusStale || got.Version != before.Version+1 || got.ResolvedAt == nil {
			t.Fatalf("decision survived switch: %+v", got)
		}
		_, err = s.ConfirmDecision(ctx, adminAction("confirm-"+string(before.ID)), before.ID, p25Confirmation(before))
		wantCode(t, err, domain.ErrVersionConflict)
	}
	for id, state := range map[domain.RunID]domain.RunState{running: domain.RunStopping, queued: domain.RunExited} {
		run := p25Run(t, db, id)
		if run.State != state || run.StopRequestedAt == nil {
			t.Fatalf("old assistant run was not stopped: %+v", run)
		}
	}
	if businessBefore.State != domain.RunRunning || !reflect.DeepEqual(businessBefore, p25Run(t, db, business.RunID)) {
		t.Fatal("switch changed a running business run")
	}
	newRun := p25Run(t, db, requestDraft("new-assistant-draft"))
	if newRun.MemberID != next || newRun.PolicyVersion != 3 || newRun.Purpose != domain.RunPurposeDraft {
		t.Fatalf("new request did not use switched assistant: %+v", newRun)
	}
}

func TestP25TargetDriftCommitsStaleDecision(t *testing.T) {
	for _, drift := range []string{"spec_revision", "active_submission"} {
		t.Run(drift, func(t *testing.T) {
			s, db, candidate := deliveryFixture(t, false)
			ctx := t.Context()
			_, err := s.SubmitCandidate(ctx, candidate)
			require(t, err)
			task := actionHead(t, s, candidate.TaskID)
			if task.ActiveSubmissionID == "" {
				t.Fatal("fixture has no active delivery")
			}
			d := p25Decision(t, s, "cancel-proposal", CreateDecisionRequest{Action: "cancel",
				Payload:  json.RawMessage(fmt.Sprintf(`{"task_id":%q,"reason":"obsolete"}`, task.ID)),
				BaseRefs: []domain.VersionExpectation{taskBaseRef(task)}})
			code := domain.ErrVersionConflict
			if drift == "spec_revision" {
				goal := "New scope"
				_, err = s.SupplementTask(ctx, adminAction("new-spec"), SupplementTaskRequest{TaskID: task.ID,
					ExpectedRevision: task.CurrentRevision, ExpectedSpecRevision: task.SpecRevision, SpecPatch: &TaskSpecPatch{Goal: &goal}})
				require(t, err)
			} else {
				// Isolate the active-submission comparison from the revision CAS and eager invalidation.
				setActionState(t, db, task.ID, func(v *domain.Task) { v.ActiveSubmissionID = "" })
				stillPending, err := s.GetDecision(ctx, d.ID)
				require(t, err)
				if stillPending.Status != domain.AssistantDraftStatusPendingConfirm {
					t.Fatalf("fixture did not exercise confirm-time invalidation: %+v", stillPending)
				}
				code = domain.ErrInputChanged
			}
			afterDrift := actionHead(t, s, task.ID)
			if drift == "spec_revision" && afterDrift.SpecRevision != task.SpecRevision+1 ||
				drift == "active_submission" && (afterDrift.ActiveSubmissionID != "" || afterDrift.CurrentRevisionID != task.CurrentRevisionID) {
				t.Fatalf("fixture did not change requested baseline: %+v", afterDrift)
			}
			wakesBefore, err := db.ReadAfter(ctx, domain.ConsumerRuntimeWakeup, 0, 100)
			require(t, err)
			for range 2 {
				_, err = s.ConfirmDecision(ctx, adminAction("confirm-after-drift"), d.ID, p25Confirmation(d))
				wantCode(t, err, code)
			}
			got, err := s.GetDecision(ctx, d.ID)
			require(t, err)
			if code.HTTPStatus() != 409 || got.Status != domain.AssistantDraftStatusStale || got.Version != d.Version+1 ||
				got.ResolvedAt == nil || got.ConfirmedChangeID != "" {
				t.Fatalf("conflict did not persist exactly one stale resolution: %+v", got)
			}
			wakes, err := db.ReadAfter(ctx, domain.ConsumerRuntimeWakeup, 0, 100)
			require(t, err)
			if !reflect.DeepEqual(afterDrift, actionHead(t, s, task.ID)) || !reflect.DeepEqual(wakesBefore, wakes) ||
				p25Run(t, db, candidate.RunID).State != domain.RunExited {
				t.Fatal("drifted proposal altered task or wakeups")
			}
		})
	}
}

func TestP25ManualWorkflowAfterClearingAssistant(t *testing.T) {
	s, db := fixture(t)
	ctx := t.Context()
	assistant, appt := p25Member(t, s, "assistant", true, "")
	p25Policy(t, s, "enable-assistant", 1, assistant, appt)
	cleared := p25Policy(t, s, "clear-assistant", 2, "", "")
	if p := cleared.AssistantPolicy; p.Version != 3 || p.MemberID != "" || p.AppointmentRevisionID != "" {
		t.Fatalf("policy was not cleared: %+v", p)
	}
	_, err := s.CreateDecision(ctx, adminAction("draft-when-cleared"), CreateDecisionRequest{Mode: "assistant", Intent: "Draft work"})
	wantCode(t, err, domain.ErrInvalidTransition)
	publishReq := request()
	d := domain.TaskDraft{ID: "manual-draft", Version: 1, Draft: publishReq.Document, RawMarkdown: publishReq.RawMarkdown}
	_, err = s.SaveTaskDraft(ctx, adminAction("manual-save"), d)
	require(t, err)
	publishReq.DraftID, publishReq.DraftVersion = d.ID, d.Version
	pub, err := s.PublishManualTask(ctx, adminAction("manual-publish"), publishReq)
	require(t, err)
	source := actionHead(t, s, domain.TaskID(pub.EntityID))
	d, err = s.GetTaskDraft(ctx, d.ID)
	require(t, err)
	if d.Status != domain.TaskDraftStatusPublished || source.BusinessState != domain.BusinessPublished || pub.RunID != "" {
		t.Fatalf("manual publication did not close editing draft: %+v %+v", d, source)
	}
	author, authorAppt := p25Member(t, s, "author", false, "")
	assigned, err := s.AssignTask(ctx, adminAction("manual-assign"), AssignTaskRequest{TaskID: source.ID, MemberID: author,
		AppointmentRevisionID: authorAppt, ExpectedRevision: source.CurrentRevision, ExpectedSpecRevision: source.SpecRevision})
	require(t, err)
	source = deliverDAGTask(t, s, db, assigned.RunID)
	review := newReviewRequest(t, s, source)
	review.AssignReview = true
	reviewed, err := s.CreateReviewTask(ctx, adminAction("manual-review"), review)
	require(t, err)
	report, err := s.objects.PutVerified(ctx, strings.NewReader("reviewed"), domain.ObjectExpectation{MediaType: "text/markdown"})
	require(t, err)
	zero := 0
	reviewCandidate := completeReviewCandidate(t, s, db, reviewed.RunID, domain.Candidate{
		Report: domain.ArtifactRef{Path: "review.md", Object: report}, ExitCode: &zero,
	})
	reviewDelivery, err := s.SubmitCandidate(ctx, reviewCandidate)
	require(t, err)
	source = actionHead(t, s, source.ID)
	accept := acceptReq(source)
	accept.ReviewSubmissionID = reviewDelivery.SubmissionID
	_, err = s.AcceptTask(ctx, adminAction("manual-accept"), accept)
	require(t, err)
	draftRuns, err := s.List(ctx, domain.ListQuery{Kind: domain.ListRuns, RunPurpose: domain.RunPurposeDraft, Limit: 10})
	require(t, err)
	if got := actionHead(t, s, source.ID); got.BusinessState != domain.BusinessAccepted || accept.ReviewSubmissionID == "" || len(draftRuns.Runs) != 0 {
		t.Fatalf("manual workflow did not close: %+v review=%+v draft runs=%+v", got, reviewDelivery, draftRuns.Runs)
	}
}

func TestP25SharedPoolReservationsUsageAndCalibration(t *testing.T) {
	s, db := fixture(t)
	ctx := t.Context()
	used, limit := 0.0, 3.0
	res, err := s.CreateQuotaPool(ctx, adminAction("create-pool"), domain.QuotaPool{
		Name: "shared", Kind: domain.QuotaPoolKindBudget, Unit: "token", UsedValue: &used, LimitValue: &limit, Measurement: domain.QuotaMeasurementReported,
	})
	require(t, err)
	pool := res.QuotaPool.ID
	a, aAppt := p25Member(t, s, "worker-a", false, pool)
	b, bAppt := p25Member(t, s, "worker-b", false, pool)
	assistant, assistantAppt := p25Member(t, s, "assistant", true, pool)
	p25Policy(t, s, "enable-assistant", 1, assistant, assistantAppt)
	publish := func(key string) domain.Task {
		result, err := s.PublishManualTask(ctx, adminAction(key), request())
		require(t, err)
		return actionHead(t, s, domain.TaskID(result.EntityID))
	}
	inquiryTask := publish("inquiry-task")
	inquire := func(task domain.Task) InquireTaskRequest {
		return InquireTaskRequest{TaskID: task.ID, Mode: "wake", MemberID: a, AppointmentRevisionID: aAppt,
			Body: "How will you approach this?", ExpectedRevision: task.CurrentRevision, ExpectedSpecRevision: task.SpecRevision}
	}
	inquiry, err := s.InquireTask(ctx, adminAction("inquiry"), inquire(inquiryTask))
	require(t, err)
	draftRequest := CreateDecisionRequest{Mode: "assistant", Intent: "Draft a response"}
	draft, err := s.CreateDecision(ctx, adminAction("assistant-draft"), draftRequest)
	require(t, err)
	if inquiry.RunID == "" || draft.RunID == "" {
		t.Fatalf("missing run: inquiry=%+v draft=%+v", inquiry, draft)
	}
	type assignment struct {
		result domain.CommitResult
		err    error
	}
	results := make(chan assignment, 2)
	start := make(chan struct{})
	tasks := []domain.Task{publish("assign-task-a"), publish("assign-task-b")}
	for i, req := range []AssignTaskRequest{
		{TaskID: tasks[0].ID, MemberID: a, AppointmentRevisionID: aAppt, ExpectedRevision: tasks[0].CurrentRevision, ExpectedSpecRevision: tasks[0].SpecRevision},
		{TaskID: tasks[1].ID, MemberID: b, AppointmentRevisionID: bAppt, ExpectedRevision: tasks[1].CurrentRevision, ExpectedSpecRevision: tasks[1].SpecRevision},
	} {
		go func() {
			<-start
			res, err := s.AssignTask(ctx, adminAction(fmt.Sprintf("assign-%d", i)), req)
			results <- assignment{res, err}
		}()
	}
	close(start)
	var assigned domain.RunID
	denied := 0
	for range tasks {
		outcome := <-results
		if outcome.err != nil {
			wantCode(t, outcome.err, domain.ErrQuotaExceeded)
			denied++
		} else {
			assigned = outcome.result.RunID
		}
	}
	if denied != 1 || assigned == "" {
		t.Fatalf("expected one admitted assignment and one quota failure, got run %q and %d failures", assigned, denied)
	}
	_, err = s.InquireTask(ctx, adminAction("over-quota-inquiry"), inquire(publish("second-inquiry")))
	wantCode(t, err, domain.ErrQuotaExceeded)
	_, err = s.CreateDecision(ctx, adminAction("over-quota-assistant"), draftRequest)
	wantCode(t, err, domain.ErrQuotaExceeded)
	for id, purpose := range map[domain.RunID]domain.RunPurpose{assigned: domain.RunPurposeExecute, inquiry.RunID: domain.RunPurposeInquire, draft.RunID: domain.RunPurposeDraft} {
		run := p25Run(t, db, id)
		if run.Purpose != purpose || run.QuotaPoolID != pool || run.QuotaEstimate == nil || *run.QuotaEstimate != 1 {
			t.Fatalf("run did not reserve from the same pool: %+v", run)
		}
	}
	detail, err := s.GetQuotaPool(ctx, pool)
	require(t, err)
	if detail.ReservedEstimate != 3 || detail.ObservedAt != nil || len(detail.UsageRecords) != 0 {
		t.Fatalf("unexpected initial pool detail: %+v", detail)
	}
	amount := 0.5
	usage := domain.UsageRecord{RunID: assigned, CauseID: "run-usage", Kind: domain.UsageRecordKindReport, Amount: &amount, Unit: "token"}
	require(t, s.RecordRunUsage(ctx, usage))
	measured, err := s.GetQuotaPool(ctx, pool)
	require(t, err)
	if measured.Pool.UsedValue == nil || *measured.Pool.UsedValue != amount || len(measured.UsageRecords) != 1 ||
		measured.ObservedAt == nil || !measured.ObservedAt.Equal(measured.UsageRecords[0].CreatedAt) || measured.ReservedEstimate != 3 {
		t.Fatalf("usage was not metered once: %+v", measured)
	}
	otherAmount := 2.0
	usage.Amount = &otherAmount
	require(t, s.RecordRunUsage(ctx, usage))
	afterReplay, err := s.GetQuotaPool(ctx, pool)
	require(t, err)
	if !reflect.DeepEqual(measured, afterReplay) {
		t.Fatalf("duplicate cause changed the pool or ledger: %+v", afterReplay)
	}
	calibrated, err := s.CalibrateQuotaPool(ctx, adminAction("calibration"), pool, measured.Pool.Version, CalibrationInput{
		UsedValue: &otherAmount, Unit: "token", Evidence: []domain.FixedRef{{RevisionID: "REV-SEED-PROJECT-INBOX-1"}},
	})
	require(t, err)
	after, err := s.GetQuotaPool(ctx, pool)
	require(t, err)
	if len(after.UsageRecords) != 2 || after.Pool.UsedValue == nil || *after.Pool.UsedValue != otherAmount ||
		after.Pool.CalibratedAt == nil || after.ObservedAt == nil || !after.ObservedAt.Equal(*after.Pool.CalibratedAt) ||
		after.ReservedEstimate != 3 {
		t.Fatalf("unexpected calibrated detail: %+v", after)
	}
	for _, row := range after.UsageRecords {
		if row.ID == measured.UsageRecords[0].ID {
			if !reflect.DeepEqual(row, measured.UsageRecords[0]) {
				t.Fatalf("historical Run ledger changed: %+v", row)
			}
		} else if row.ID != calibrated.UsageRecordID || row.RunID != "" || row.MemberID != "" ||
			row.Kind != domain.UsageRecordKindCalibration || row.Amount == nil || *row.Amount != otherAmount || len(row.Evidence) != 1 {
			t.Fatalf("unexpected calibration ledger row: %+v", row)
		}
	}
	// A new observation can lie outside the requested ledger page and later than calibration.
	later := after.Pool.CalibratedAt.Add(time.Minute)
	runMember := p25Run(t, db, assigned).MemberID
	deliveryMutate(t, db, func(r store.TxRepository) error {
		row := domain.UsageRecord{ID: "YY-later", PoolID: pool, RunID: assigned, MemberID: runMember,
			CauseID: "later-observation", Unit: "token", Kind: domain.UsageRecordKindReport, Amount: &amount, CreatedAt: later}
		if err := r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateUsageRecord, UsageRecord: &row}); err != nil {
			return err
		}
		row.ID, row.CauseID, row.CreatedAt = "ZZ-older", "older-observation", later.Add(-time.Second)
		return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateUsageRecord, UsageRecord: &row})
	})
	page, err := s.GetQuotaPool(ctx, pool, domain.ListQuery{Limit: 1})
	require(t, err)
	if page.ObservedAt == nil || !page.ObservedAt.Equal(later) || len(page.UsageRecords) != 1 ||
		page.UsageRecords[0].ID == "YY-later" || page.NextCursor == "" {
		t.Fatalf("observation depended on ledger pagination: %+v", page)
	}
	newerCalibration := later.Add(time.Minute)
	deliveryMutate(t, db, func(r store.TxRepository) error {
		p := after.Pool
		p.CalibratedAt = &newerCalibration
		return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateQuotaPool, QuotaPool: &p})
	})
	page, err = s.GetQuotaPool(ctx, pool, domain.ListQuery{Limit: 1})
	require(t, err)
	if page.ObservedAt == nil || !page.ObservedAt.Equal(newerCalibration) {
		t.Fatalf("latest usage hid newer calibration: %+v", page)
	}
}
