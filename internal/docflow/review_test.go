package docflow

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/member"
	"github.com/brianuuuu/xinghe/internal/store"
)

func newReviewRequest(t *testing.T, s *Service, source domain.Task) CreateReviewTaskRequest {
	t.Helper()
	member, err := s.CreateMember(t.Context(), cmd("new-reviewer"), domain.Member{Name: "reviewer", Harness: domain.HarnessAntigravity, Model: "fixed", Enabled: true})
	require(t, err)
	roles, err := s.List(t.Context(), domain.ListQuery{Kind: domain.ListRoles, Limit: 10})
	require(t, err)
	appt, err := s.CreateAppointment(t.Context(), cmd("reviewer-appointment"), domain.Appointment{MemberID: domain.MemberID(member.EntityID), RoleRevisionID: roles.Roles[0].CurrentRevisionID})
	require(t, err)
	return CreateReviewTaskRequest{TaskID: source.ID, ExpectedRevision: source.CurrentRevision, ExpectedSpecRevision: source.SpecRevision,
		SubmissionID: source.ActiveSubmissionID, ReviewerID: domain.MemberID(member.EntityID), AppointmentRevisionID: appt.RevisionIDs[0]}
}

func completeReviewCandidate(t *testing.T, s *Service, db *store.DB, id domain.RunID, author domain.Candidate) domain.Candidate {
	t.Helper()
	var run domain.Run
	deliveryMutate(t, db, func(r store.TxRepository) error {
		var err error
		run, err = r.Run(id)
		if err != nil {
			return err
		}
		run.State = domain.RunRunning
		run.FilterPolicy = domain.FilterPolicy{Mode: "none"}
		return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run})
	})
	task := actionHead(t, s, run.TaskID)
	return domain.Candidate{SchemaVersion: 1, RunID: run.ID, TaskID: run.TaskID, MemberID: run.MemberID, TaskRevisionID: run.TaskRevisionID, SpecRevision: run.SpecRevision,
		AppointmentRevisionID: run.AppointmentRevisionID, LeaseEpoch: run.LeaseEpoch, ServiceGeneration: run.ServiceGeneration, InputRefs: task.Inputs,
		TargetSubmissionID: task.TargetSubmissionID, FilterPolicy: run.FilterPolicy, Outcome: domain.SubmissionOutcomeCompleted, Report: author.Report,
		Summary: "reviewed", ProcessTreeStopped: true, ExitCode: author.ExitCode}
}

func TestCreateFixedReviewAndAccept(t *testing.T) {
	s, db, author := deliveryFixture(t, false)
	ctx := t.Context()
	delivered, err := s.SubmitCandidate(ctx, author)
	require(t, err)
	source := actionHead(t, s, author.TaskID)
	req := newReviewRequest(t, s, source)
	poolID := domain.QuotaPoolID("review-pool")
	deliveryMutate(t, db, func(r store.TxRepository) error {
		pool := domain.QuotaPool{ID: poolID, Name: "review pool", Provider: "fixture", Kind: domain.QuotaPoolKindWindow,
			Unit: "tokens", Measurement: domain.QuotaMeasurementUnknown, Version: 1}
		return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateQuotaPool, QuotaPool: &pool})
	})
	_, err = s.UpdateMember(ctx, cmd("reviewer-pool"), req.ReviewerID, member.MemberPatch{QuotaPoolID: &poolID}, 1)
	require(t, err)
	self := req
	self.ReviewerID, self.AppointmentRevisionID = author.MemberID, author.AppointmentRevisionID
	_, err = s.CreateReviewTask(ctx, adminAction("self-review"), self)
	wantCode(t, err, domain.ErrInvalidRequest)
	req.AssignReview = true
	_, err = s.CreateReviewTask(ctx, adminAction("quota"), req)
	wantCode(t, err, domain.ErrQuotaUnknown)
	if got := actionHead(t, s, source.ID); !reflect.DeepEqual(got, source) {
		t.Fatal("failed creation changed source", got)
	}
	req.AssignReview = false
	manual, err := s.CreateReviewTask(ctx, adminAction("manual-review"), req)
	require(t, err)
	replay, err := s.CreateReviewTask(ctx, adminAction("manual-review"), req)
	require(t, err)
	if manual != replay || manual.RunID != "" || manual.CurrentRevision != source.CurrentRevision+1 {
		t.Fatal(manual, replay)
	}
	review, rev, err := s.ReadTask(ctx, manual.ReviewTaskID)
	require(t, err)
	if review.ParentTaskID != source.ID || len(review.DependsOn) != 0 || rev.Structured.Task.Task.DependsOn != nil ||
		review.FileScope == nil || len(review.FileScope) != 0 ||
		review.TargetSubmissionID != delivered.SubmissionID || review.OwnerMemberID != req.ReviewerID || rev.DocType != domain.DocTypeReviewTask ||
		len(review.Inputs) != 2 || review.Inputs[0].SubmissionID != delivered.SubmissionID || review.Inputs[1].RevisionID == "" {
		t.Fatal(review, rev)
	}
	page, err := s.List(ctx, domain.ListQuery{Kind: domain.ListRuns, TaskID: review.ID, Limit: 100})
	require(t, err)
	if len(page.Runs) != 0 {
		t.Fatal("unassigned review created a run", page.Runs)
	}
	wakes, err := db.ReadAfter(ctx, domain.ConsumerRuntimeWakeup, 0, 100)
	require(t, err)
	for _, wake := range wakes {
		if wake.AggregateID == string(review.ID) {
			t.Fatal("unassigned review emitted a wakeup", wake)
		}
	}
	req.AssignReview, req.UnknownQuotaAck, req.ExpectedRevision = true, true, manual.CurrentRevision
	assigned, err := s.CreateReviewTask(ctx, adminAction("assigned-review"), req)
	require(t, err)
	if assigned.RunID == "" || assigned.ReviewTaskID == review.ID {
		t.Fatal(assigned)
	}
	reviewCandidate := completeReviewCandidate(t, s, db, assigned.RunID, author)
	result, err := s.SubmitCandidate(ctx, reviewCandidate)
	require(t, err)
	head := actionHead(t, s, source.ID)
	if head.BusinessState != domain.BusinessAwaitingAcceptance || head.ActiveSubmissionID != delivered.SubmissionID ||
		actionHead(t, s, assigned.ReviewTaskID).BusinessState != domain.BusinessSubmitted {
		t.Fatal(head)
	}
	accept := acceptReq(head)
	accept.ReviewSubmissionID = result.SubmissionID
	_, err = s.AcceptTask(ctx, adminAction("accept-reviewed"), accept)
	require(t, err)
	if got := actionHead(t, s, head.ID); got.BusinessState != domain.BusinessAccepted {
		t.Fatal(got)
	}
}

func TestReviewOverrideRevokesRunningReview(t *testing.T) {
	s, db, author := deliveryFixture(t, false)
	ctx := t.Context()
	stopper := &failedStopper{}
	s.stopper = stopper
	_, err := s.SubmitCandidate(ctx, author)
	require(t, err)
	req := newReviewRequest(t, s, actionHead(t, s, author.TaskID))
	req.AssignReview = true
	review, err := s.CreateReviewTask(ctx, adminAction("start-review"), req)
	require(t, err)
	candidate := completeReviewCandidate(t, s, db, review.RunID, author)
	accept := acceptReq(actionHead(t, s, author.TaskID))
	accept.Override, accept.Reason = true, "管理员核验了交付"
	accepted, err := s.AcceptTask(ctx, adminAction("override-running-review"), accept)
	require(t, err)
	if stopper.calls != 1 || !reflect.DeepEqual(accepted.StopRunIDs, []domain.RunID{review.RunID}) {
		t.Fatal("running review did not receive a stop request", stopper.calls, accepted)
	}
	require(t, db.View(ctx, func(r store.ReadRepository) error {
		run, err := r.Run(review.RunID)
		if err == nil && (run.State != domain.RunStopping || run.StopRequestedAt == nil) {
			t.Fatal(run)
		}
		return err
	}))
	_, err = s.SubmitCandidate(ctx, candidate)
	wantCode(t, err, domain.ErrLeaseLost)
}

func TestReviewTargetSpecChangeStopsRunsAndFencesSource(t *testing.T) {
	for _, staleLease := range []bool{false, true} {
		name := "supplement_stops_review"
		if staleLease {
			name = "late_review_cannot_advance_changed_spec"
		}
		t.Run(name, func(t *testing.T) {
			s, db, author := deliveryFixture(t, false)
			ctx := t.Context()
			_, err := s.SubmitCandidate(ctx, author)
			require(t, err)
			req := newReviewRequest(t, s, actionHead(t, s, author.TaskID))
			req.AssignReview, req.UnknownQuotaAck = true, true
			review, err := s.CreateReviewTask(ctx, adminAction("review"), req)
			require(t, err)
			candidate := completeReviewCandidate(t, s, db, review.RunID, author)
			if staleLease {
				// Simulate a still-authorized child whose source baseline changed.
				deliveryMutate(t, db, func(r store.TxRepository) error {
					task, err := r.Task(author.TaskID)
					if err != nil {
						return err
					}
					doc, err := taskDocument(r, task)
					if err != nil {
						return err
					}
					doc.Task.SpecRevision++
					now := time.Now().UTC()
					cmd := adminAction("simulate-changed-spec")
					cid, err := actionChange(r, cmd, doc, "supplement", "", now)
					if err != nil {
						return err
					}
					return persistAction(r, cmd, doc, cid, "supplement", "", nil, "", now)
				})
				result, err := s.SubmitCandidate(ctx, candidate)
				require(t, err)
				head := actionHead(t, s, author.TaskID)
				if head.BusinessState != domain.BusinessReviewing || head.CurrentRevision != review.CurrentRevision+1 {
					t.Fatal("old review advanced the changed source", head)
				}
				accept := acceptReq(head)
				accept.ReviewSubmissionID = result.SubmissionID
				_, err = s.AcceptTask(ctx, adminAction("accept-stale-review"), accept)
				wantCode(t, err, domain.ErrInputChanged)
				return
			}
			title := "revised specifications"
			updated, err := s.SupplementTask(ctx, adminAction("change-spec"), SupplementTaskRequest{TaskID: author.TaskID,
				ExpectedRevision: review.CurrentRevision, ExpectedSpecRevision: review.SpecRevision, SpecPatch: &TaskSpecPatch{Title: &title}})
			require(t, err)
			if !reflect.DeepEqual(updated.StopRunIDs, []domain.RunID{review.RunID}) {
				t.Fatal(updated)
			}
			_, err = s.SubmitCandidate(ctx, candidate)
			wantCode(t, err, domain.ErrLeaseLost)
			head := actionHead(t, s, author.TaskID)
			if head.BusinessState != domain.BusinessPublished || head.ActiveSubmissionID != "" || head.SpecRevision != req.ExpectedSpecRevision+1 {
				t.Fatal(head)
			}
		})
	}
}

func TestCreateReviewVerifiesFrozenSnapshotClosure(t *testing.T) {
	s, db, author := deliveryFixture(t, true)
	ctx := t.Context()
	contents := `{"sha256":"application data, not an object reference"}`
	file, err := s.objects.PutVerified(ctx, strings.NewReader(contents), domain.ObjectExpectation{})
	require(t, err)
	author.FilterPolicy.PolicyHash = hash("policy")
	raw, err := json.Marshal(map[string]any{"schema_version": 1, "policy_hash": author.FilterPolicy.PolicyHash, "entries": []any{
		map[string]any{"path": "src/config.json", "type": "file", "sha256": file.SHA256, "size": file.Size},
	}, "excluded_fingerprints": []any{map[string]any{"path": "ignored", "sha256": hash("not persisted"), "size": 13}}})
	require(t, err)
	w1, err := s.objects.PutVerified(ctx, strings.NewReader(string(raw)), domain.ObjectExpectation{})
	require(t, err)
	author.BaseSnapshotHash, author.ResultSnapshotHash = w1.SHA256, w1.SHA256
	deliveryMutate(t, db, func(r store.TxRepository) error {
		run, err := r.Run(author.RunID)
		if err != nil {
			return err
		}
		run.FilterPolicy, run.BaseSnapshotHash = author.FilterPolicy, w1.SHA256
		return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run})
	})
	_, err = s.SubmitCandidate(ctx, author)
	require(t, err)
	req := newReviewRequest(t, s, actionHead(t, s, author.TaskID))
	require(t, os.Remove(filepath.Join(db.DataDir(), "objects", author.Report.Object.SHA256)))
	_, err = s.CreateReviewTask(ctx, adminAction("missing-report"), req)
	wantCode(t, err, domain.ErrObjectMissing)
	_, err = s.objects.PutVerified(ctx, strings.NewReader("hello\n"), domain.ObjectExpectation{})
	require(t, err)
	require(t, os.Remove(filepath.Join(db.DataDir(), "objects", file.SHA256)))
	_, err = s.CreateReviewTask(ctx, adminAction("missing-object"), req)
	wantCode(t, err, domain.ErrObjectMissing)
	_, err = s.objects.PutVerified(ctx, strings.NewReader(contents), domain.ObjectExpectation{})
	require(t, err)
	req.AssignReview = true
	review, err := s.CreateReviewTask(ctx, adminAction("restored-object"), req)
	require(t, err)
	_, err = s.SubmitCandidate(ctx, completeReviewCandidate(t, s, db, review.RunID, author))
	require(t, err)
	source := actionHead(t, s, author.TaskID)
	if source.BusinessState != domain.BusinessAwaitingAcceptance {
		t.Fatal(source)
	}
	_, err = s.AcceptTask(ctx, adminAction("accept-current-review"), acceptReq(source))
	require(t, err)
}
