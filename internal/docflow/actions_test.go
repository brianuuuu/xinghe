package docflow

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func adminAction(key string) domain.CommandContext {
	c := cmd(key)
	c.Permissions = domain.PermissionSnapshot{PrincipalID: "admin", IsAdmin: true}
	return c
}
func actionHead(t *testing.T, s *Service, id domain.TaskID) domain.Task {
	t.Helper()
	v, _, e := s.ReadTask(context.Background(), id)
	require(t, e)
	return v
}
func setActionState(t *testing.T, db *store.DB, id domain.TaskID, fn func(*domain.Task)) {
	t.Helper()
	deliveryMutate(t, db, func(r store.TxRepository) error {
		v, e := r.Task(id)
		if e != nil {
			return e
		}
		fn(&v)
		return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateTask, Task: &v})
	})
}
func cancelReq(t domain.Task) CancelTaskRequest {
	return CancelTaskRequest{TaskID: t.ID, ExpectedRevision: t.CurrentRevision, ExpectedSpecRevision: t.SpecRevision, Reason: "停止任务"}
}
func acceptReq(t domain.Task) AcceptTaskRequest {
	return AcceptTaskRequest{TaskID: t.ID, ExpectedRevision: t.CurrentRevision, ExpectedSpecRevision: t.SpecRevision, SubmissionID: t.ActiveSubmissionID}
}
func childTask(t *testing.T, s *Service, parent domain.TaskID, kind domain.TaskKind, inputs []domain.FixedRef, target domain.SubmissionID) domain.Task {
	t.Helper()
	req := request()
	req.Document.Task.FileScope = nil
	req.Document.Task.ParentTaskID = parent
	req.Document.Task.Kind = kind
	req.Document.Task.Inputs = inputs
	req.Document.Task.TargetSubmissionID = target
	id, e := newID("publish-")
	require(t, e)
	res, e := s.PublishManualTask(context.Background(), cmd(id), req)
	require(t, e)
	rev, e := s.ReadRevision(context.Background(), res.RevisionIDs[0])
	require(t, e)
	return rev.Structured.Task.Task
}
func TestSupplementFencesAndBlockEvidence(t *testing.T) {
	ctx := context.Background()
	s, db, c := deliveryFixture(t, true)
	before := actionHead(t, s, c.TaskID)
	setActionState(t, db, c.TaskID, func(v *domain.Task) {
		v.ClarificationPending = true
		v.BlockReason = "blocked"
		v.BlockEvidenceRefs = c.InputRefs
	})
	title := "新规格"
	scope := []string{"src/**"}
	req := SupplementTaskRequest{TaskID: c.TaskID, ExpectedRevision: before.CurrentRevision, ExpectedSpecRevision: before.SpecRevision, SpecPatch: &TaskSpecPatch{Title: &title, FileScope: &scope}, Body: "补充"}
	res, e := s.SupplementTask(ctx, adminAction("supplement"), req)
	require(t, e)
	after := actionHead(t, s, c.TaskID)
	if after.SpecRevision != before.SpecRevision+1 || !after.ClarificationPending || after.BlockReason != "blocked" || !equalRefs(after.BlockEvidenceRefs, c.InputRefs) || res.RunStopStatus != "stopping" {
		t.Fatal(after, res)
	}
	require(t, db.View(ctx, func(r store.ReadRepository) error {
		a, e := r.Authority(domain.AuthorityQuery{TaskID: c.TaskID})
		if e != nil {
			return e
		}
		run, e := r.Run(c.RunID)
		if a.Lease.RunID != "" || a.Lease.Epoch != c.LeaseEpoch+1 || run.State != domain.RunStopping || run.StopRequestedAt == nil {
			t.Fatal(a, run)
		}
		return e
	}))
	if _, e = s.SubmitCandidate(ctx, c); e == nil {
		t.Fatal("old delivery accepted")
	}
	req = SupplementTaskRequest{TaskID: c.TaskID, ExpectedRevision: after.CurrentRevision, ExpectedSpecRevision: after.SpecRevision, ResolveBlock: true}
	if _, e = s.SupplementTask(ctx, adminAction("empty-evidence"), req); e == nil {
		t.Fatal("empty evidence accepted")
	}
	if !actionHead(t, s, c.TaskID).ClarificationPending {
		t.Fatal("block cleared")
	}
	req.EvidenceRefs = []domain.FixedRef{{ObjectHash: strings.Repeat("a", 64)}}
	if _, e = s.SupplementTask(ctx, adminAction("missing-evidence"), req); e == nil {
		t.Fatal("missing object accepted")
	}
	req.EvidenceRefs = c.InputRefs
	_, e = s.SupplementTask(ctx, adminAction("resolve"), req)
	require(t, e)
	after = actionHead(t, s, c.TaskID)
	if after.ClarificationPending || after.BlockReason != "" || len(after.BlockEvidenceRefs) != 0 {
		t.Fatal(after)
	}
}
func TestSupplementClearsSubmissionAndInvalidatesDraft(t *testing.T) {
	ctx := context.Background()
	s, db, c := deliveryFixture(t, true)
	res, e := s.SubmitCandidate(ctx, c)
	require(t, e)
	before := actionHead(t, s, c.TaskID)
	deliveryMutate(t, db, func(r store.TxRepository) error {
		d := domain.AssistantDraft{ID: "decision", TaskID: c.TaskID, PolicyVersion: 1, Kind: domain.AssistantDraftKindActionProposal, Status: domain.AssistantDraftStatusPendingConfirm, Action: domain.DirectiveSupplement, Version: 1, CreatedAt: time.Now()}
		return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateAssistantDraft, AssistantDraft: &d})
	})
	title := "changed"
	_, e = s.SupplementTask(ctx, adminAction("spec"), SupplementTaskRequest{TaskID: c.TaskID, ExpectedRevision: before.CurrentRevision, ExpectedSpecRevision: before.SpecRevision, SpecPatch: &TaskSpecPatch{Title: &title}})
	require(t, e)
	after := actionHead(t, s, c.TaskID)
	if after.ActiveSubmissionID != "" || after.BusinessState != domain.BusinessPublished {
		t.Fatal(after)
	}
	require(t, db.View(ctx, func(r store.ReadRepository) error {
		if _, e := r.Submission(res.SubmissionID); e != nil {
			return e
		}
		a, e := r.Authority(domain.AuthorityQuery{DecisionID: "decision"})
		if a.Decision.Status != domain.AssistantDraftStatusStale {
			t.Fatal(a.Decision)
		}
		return e
	}))
}
func TestReturnPreservesHistoryAndStopsReview(t *testing.T) {
	ctx := context.Background()
	s, db, c := deliveryFixture(t, false)
	res, e := s.SubmitCandidate(ctx, c)
	require(t, e)
	before := actionHead(t, s, c.TaskID)
	review := childTask(t, s, c.TaskID, domain.TaskKindReview, []domain.FixedRef{{SubmissionID: res.SubmissionID}}, res.SubmissionID)
	deliveryMutate(t, db, func(r store.TxRepository) error {
		run, e := r.Run(c.RunID)
		if e != nil {
			return e
		}
		run.ID = "review-run"
		run.TaskID = review.ID
		run.TaskRevisionID = review.CurrentRevisionID
		run.AuthorizationKey = "review-run"
		run.Purpose = domain.RunPurposeReview
		run.State = domain.RunRunning
		run.EndedAt = nil
		return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run})
	})
	_, e = s.ReturnTask(ctx, adminAction("return"), ReturnTaskRequest{TaskID: c.TaskID, ExpectedRevision: before.CurrentRevision, ExpectedSpecRevision: before.SpecRevision, SubmissionID: res.SubmissionID, Reason: "补齐验证"})
	require(t, e)
	after := actionHead(t, s, c.TaskID)
	if after.BusinessState != domain.BusinessNeedsRevision || after.ActiveSubmissionID != "" {
		t.Fatal(after)
	}
	require(t, db.View(ctx, func(r store.ReadRepository) error {
		if _, e := r.Submission(res.SubmissionID); e != nil {
			return e
		}
		if _, e := r.Revision(before.CurrentRevisionID); e != nil {
			return e
		}
		run, e := r.Run("review-run")
		if run.State != domain.RunStopping {
			t.Fatal(run)
		}
		p, e := r.List(domain.ListQuery{Kind: domain.ListRuns, Limit: 100})
		if len(p.Runs) != 2 {
			t.Fatal("automatic assignment")
		}
		return e
	}))
}
func TestAcceptGates(t *testing.T) {
	for _, state := range []domain.BusinessState{domain.BusinessSubmitted, domain.BusinessAwaitingAcceptance, domain.BusinessReviewing} {
		t.Run(string(state), func(t *testing.T) {
			ctx := context.Background()
			s, db, c := deliveryFixture(t, false)
			_, e := s.SubmitCandidate(ctx, c)
			require(t, e)
			setActionState(t, db, c.TaskID, func(v *domain.Task) { v.BusinessState = state })
			head := actionHead(t, s, c.TaskID)
			req := acceptReq(head)
			if state == domain.BusinessReviewing || state == domain.BusinessAwaitingAcceptance {
				if _, e = s.AcceptTask(ctx, adminAction("no-override"), req); e == nil {
					t.Fatal("implicit override")
				}
				req.Override = true
				if _, e = s.AcceptTask(ctx, adminAction("no-reason"), req); e == nil {
					t.Fatal("empty override reason")
				}
				req.Reason = "管理员核验"
			}
			accepted, e := s.AcceptTask(ctx, adminAction("accept"), req)
			require(t, e)
			if state == domain.BusinessReviewing || state == domain.BusinessAwaitingAcceptance {
				x, e := store.NewRevisionExporter(db, db.DataDir())
				require(t, e)
				_, e = x.SyncOnce(ctx, 1000)
				require(t, e)
				b, e := os.ReadFile(filepath.Join(db.DataDir(), "exports", "changes", string(accepted.ChangeID)+".json"))
				require(t, e)
				var change domain.Change
				require(t, json.Unmarshal(b, &change))
				if !strings.Contains(change.Reason, "override=true") || !strings.Contains(change.Reason, req.Reason) {
					t.Fatal("override evidence missing", change)
				}
			}
			if actionHead(t, s, c.TaskID).BusinessState != domain.BusinessAccepted {
				t.Fatal("not accepted")
			}
		})
	}
	for _, fault := range []string{"missing", "corrupt", "block", "child", "no-submission"} {
		t.Run(fault, func(t *testing.T) {
			ctx := context.Background()
			s, db, c := deliveryFixture(t, true)
			c.Artifacts = []domain.ArtifactRef{c.Report}
			_, e := s.SubmitCandidate(ctx, c)
			require(t, e)
			switch fault {
			case "missing":
				require(t, os.Rename(filepath.Join(db.DataDir(), "objects", c.Report.Object.SHA256), filepath.Join(db.DataDir(), "objects", "retained-missing")))
			case "corrupt":
				require(t, os.WriteFile(filepath.Join(db.DataDir(), "objects", c.Report.Object.SHA256), []byte("corrupt"), 0600))
			case "block":
				setActionState(t, db, c.TaskID, func(v *domain.Task) { v.ClarificationPending = true })
			case "child":
				childTask(t, s, c.TaskID, domain.TaskKindExecution, nil, "")
			}
			req := acceptReq(actionHead(t, s, c.TaskID))
			if fault == "no-submission" {
				req.SubmissionID = ""
			}
			if _, e = s.AcceptTask(ctx, adminAction("accept"), req); e == nil {
				t.Fatal("gate bypassed")
			}
			if actionHead(t, s, c.TaskID).BusinessState == domain.BusinessAccepted {
				t.Fatal("accepted despite fault")
			}
		})
	}
}
func TestAcceptanceAndGroup(t *testing.T) {
	ctx := context.Background()
	s, db := fixture(t)
	inputs := []domain.FixedRef{{RevisionID: "REV-SEED-PROJECT-INBOX-1"}}
	a := childTask(t, s, "", domain.TaskKindAcceptance, inputs, "")
	_, e := s.AcceptTask(ctx, adminAction("acceptance"), acceptReq(a))
	require(t, e)
	execution := childTask(t, s, "", domain.TaskKindExecution, inputs, "")
	req := acceptReq(execution)
	req.AggregateRefs = inputs
	if _, e = s.AcceptTask(ctx, adminAction("execution"), req); e == nil {
		t.Fatal("execution bypass")
	}
	group := childTask(t, s, "", domain.TaskKindGroup, nil, "")
	child := childTask(t, s, group.ID, domain.TaskKindAcceptance, inputs, "")
	_, e = s.AcceptTask(ctx, adminAction("child"), acceptReq(child))
	require(t, e)
	child = actionHead(t, s, child.ID)
	refs := []domain.FixedRef{{RevisionID: child.CurrentRevisionID}}
	setActionState(t, db, group.ID, func(v *domain.Task) { v.BusinessState = domain.BusinessSubmitted; v.Inputs = refs })
	req = acceptReq(actionHead(t, s, group.ID))
	if _, e = s.AcceptTask(ctx, adminAction("bad-aggregate"), req); e == nil {
		t.Fatal("missing aggregate")
	}
	req.AggregateRefs = refs
	_, e = s.AcceptTask(ctx, adminAction("group"), req)
	require(t, e)
}
func TestCancelExplicitChildrenAndUnknownLock(t *testing.T) {
	ctx := context.Background()
	s, db, c := deliveryFixture(t, true)
	child := childTask(t, s, c.TaskID, domain.TaskKindExecution, nil, "")
	other := childTask(t, s, "", domain.TaskKindExecution, nil, "")
	deliveryMutate(t, db, func(r store.TxRepository) error {
		run, e := r.Run(c.RunID)
		if e != nil {
			return e
		}
		run.State = domain.RunUnknown
		return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run})
	})
	head := actionHead(t, s, c.TaskID)
	req := cancelReq(head)
	req.CancelChildren = []CancelChildRequest{{TaskID: other.ID, ExpectedRevision: other.CurrentRevision, ExpectedSpecRevision: other.SpecRevision}}
	if _, e := s.CancelTask(ctx, adminAction("non-child"), req); e == nil {
		t.Fatal("non-descendant allowed")
	}
	if actionHead(t, s, c.TaskID).BusinessState == domain.BusinessCancelled {
		t.Fatal("partial cancellation")
	}
	req.CancelChildren = []CancelChildRequest{{TaskID: child.ID, ExpectedRevision: child.CurrentRevision + 1, ExpectedSpecRevision: child.SpecRevision}}
	if _, e := s.CancelTask(ctx, adminAction("bad-version"), req); e == nil {
		t.Fatal("stale child version allowed")
	}
	req.CancelChildren = nil
	res, e := s.CancelTask(ctx, adminAction("cancel"), req)
	require(t, e)
	replayed, e := s.CancelTask(ctx, adminAction("cancel"), req)
	require(t, e)
	if replayed.ChangeID != res.ChangeID || replayed.RunStopStatus != res.RunStopStatus || len(replayed.StopRunIDs) != len(res.StopRunIDs) {
		t.Fatal("cancel replay lost stop result", res, replayed)
	}
	if res.RunStopStatus != "unknown" || actionHead(t, s, child.ID).BusinessState == domain.BusinessCancelled {
		t.Fatal(res)
	}
	require(t, db.View(ctx, func(r store.ReadRepository) error {
		a, e := r.Authority(domain.AuthorityQuery{TaskID: c.TaskID})
		if e != nil {
			return e
		}
		lock, e := r.WorkdirLock(a.Binding.CanonicalWorkdir)
		if lock.RunID != c.RunID || lock.ReleasedAt != nil {
			t.Fatal("unknown lock released")
		}
		return e
	}))
	// Explicit descendants cancel atomically in a separate tree.
	root := childTask(t, s, "", domain.TaskKindGroup, nil, "")
	kid := childTask(t, s, root.ID, domain.TaskKindExecution, nil, "")
	req = cancelReq(root)
	req.CancelChildren = []CancelChildRequest{{TaskID: kid.ID, ExpectedRevision: kid.CurrentRevision, ExpectedSpecRevision: kid.SpecRevision}}
	_, e = s.CancelTask(ctx, adminAction("tree"), req)
	require(t, e)
	if actionHead(t, s, kid.ID).BusinessState != domain.BusinessCancelled {
		t.Fatal("child not cancelled")
	}
}

type failedStopper struct{ calls int }

func (f *failedStopper) StopRun(context.Context, domain.RunID) error {
	f.calls++
	return errors.New("stop failed")
}

// Both commands reach the transaction boundary before either is allowed to
// commit. The gate deterministically exercises both serializations of the race.
type actionRaceStore struct {
	store.TxStore
	first     string
	arrived   chan struct{}
	committed chan struct{}
}

func (s *actionRaceStore) Transact(ctx context.Context, cmd domain.CommandContext, fn func(store.TxRepository) error) (domain.CommitResult, error) {
	name := "cancel"
	if cmd.PrincipalID == "runtime" {
		name = "delivery"
	}
	if name == s.first {
		<-s.arrived
		v, e := s.TxStore.Transact(ctx, cmd, fn)
		close(s.committed)
		return v, e
	}
	close(s.arrived)
	<-s.committed
	return s.TxStore.Transact(ctx, cmd, fn)
}
func TestCancelDeliveryRace(t *testing.T) {
	for _, first := range []string{"cancel", "delivery"} {
		t.Run(first, func(t *testing.T) {
			ctx := context.Background()
			s, db, c := deliveryFixture(t, false)
			stop := &failedStopper{}
			s.stopper = stop
			head := actionHead(t, s, c.TaskID)
			s.transactions = &actionRaceStore{TxStore: db, first: first, arrived: make(chan struct{}), committed: make(chan struct{})}
			cancelDone := make(chan error, 1)
			deliveryDone := make(chan error, 1)
			go func() { _, e := s.CancelTask(ctx, adminAction("cancel"), cancelReq(head)); cancelDone <- e }()
			go func() { _, e := s.SubmitCandidate(ctx, c); deliveryDone <- e }()
			cancelErr, deliveryErr := <-cancelDone, <-deliveryDone
			s.transactions = db
			if first == "cancel" {
				require(t, cancelErr)
				if deliveryErr == nil {
					t.Fatal("late delivery committed")
				}
			} else {
				require(t, deliveryErr)
				wantCode(t, cancelErr, domain.ErrVersionConflict)
				// After observing the committed delivery, the administrator cancels its new
				// revision. The original submission must remain immutable and readable.
				_, e := s.CancelTask(ctx, adminAction("cancel-new-revision"), cancelReq(actionHead(t, s, c.TaskID)))
				require(t, e)
			}
			if actionHead(t, s, c.TaskID).BusinessState != domain.BusinessCancelled {
				t.Fatal("cancel lost")
			}
			require(t, db.View(ctx, func(r store.ReadRepository) error {
				p, e := r.List(domain.ListQuery{Kind: domain.ListSubmissions, TaskID: c.TaskID, Limit: 100})
				want := 0
				if first == "delivery" {
					want = 1
				}
				if len(p.Submissions) != want {
					t.Fatal("history mismatch", p)
				}
				return e
			}))
			if first == "cancel" && stop.calls != 1 {
				t.Fatal("stop notification missing")
			}
		})
	}
}

func TestActionAuthorizationVersionsAndQueuedStop(t *testing.T) {
	ctx := context.Background()
	s, db, c := deliveryFixture(t, false)
	head := actionHead(t, s, c.TaskID)
	req := cancelReq(head)
	if _, e := s.CancelTask(ctx, cmd("not-admin"), req); e == nil {
		t.Fatal("unauthorized cancel")
	}
	req.ExpectedSpecRevision++
	if _, e := s.CancelTask(ctx, adminAction("stale-spec"), req); e == nil {
		t.Fatal("stale specification")
	}
	req.ExpectedSpecRevision = head.SpecRevision
	deliveryMutate(t, db, func(r store.TxRepository) error {
		run, e := r.Run(c.RunID)
		if e != nil {
			return e
		}
		run.State = domain.RunQueued
		return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run})
	})
	setActionState(t, db, c.TaskID, func(v *domain.Task) {
		v.ClarificationPending = true
		v.BlockReason = "blocked"
		v.BlockEvidenceRefs = c.InputRefs
	})
	res, e := s.CancelTask(ctx, adminAction("cancel-queued"), req)
	require(t, e)
	if res.RunStopStatus != "stopped" {
		t.Fatal(res)
	}
	after := actionHead(t, s, c.TaskID)
	if !after.ClarificationPending || after.BlockReason != "blocked" || !equalRefs(after.BlockEvidenceRefs, c.InputRefs) {
		t.Fatal("cancel erased block")
	}
	require(t, db.View(ctx, func(r store.ReadRepository) error {
		run, e := r.Run(c.RunID)
		if run.State != domain.RunExited || run.EndedAt == nil || run.StopRequestedAt == nil {
			t.Fatal(run)
		}
		return e
	}))
}
func TestSupplementValidatesCompleteSpec(t *testing.T) {
	for _, fault := range []string{"scope", "input", "self", "missing-dependency", "empty-goal"} {
		t.Run(fault, func(t *testing.T) {
			ctx := context.Background()
			s, _, c := deliveryFixture(t, false)
			head := actionHead(t, s, c.TaskID)
			scope := []string{}
			patch := TaskSpecPatch{FileScope: &scope}
			switch fault {
			case "scope":
				scope = []string{"src/**"}
			case "input":
				refs := []domain.FixedRef{{RevisionID: "missing"}}
				patch.Inputs = &refs
			case "self":
				deps := []domain.TaskID{c.TaskID}
				patch.DependsOn = &deps
			case "missing-dependency":
				deps := []domain.TaskID{"missing"}
				patch.DependsOn = &deps
			case "empty-goal":
				goal := " "
				patch.Goal = &goal
			}
			_, e := s.SupplementTask(ctx, adminAction("invalid-spec"), SupplementTaskRequest{TaskID: c.TaskID, ExpectedRevision: head.CurrentRevision, ExpectedSpecRevision: head.SpecRevision, SpecPatch: &patch})
			if e == nil {
				t.Fatal("invalid specification accepted")
			}
			if actionHead(t, s, c.TaskID).CurrentRevision != head.CurrentRevision {
				t.Fatal("failed spec changed history")
			}
		})
	}
}
