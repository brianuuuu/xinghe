package docflow

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

func baseline(t domain.Task) TaskBaseline {
	return TaskBaseline{TaskID: t.ID, ExpectedRevision: t.CurrentRevision, ExpectedSpecRevision: t.SpecRevision}
}

func TestTaskDAGRejectsInvalidGraphs(t *testing.T) {
	s, db := fixture(t)
	foreign := createProject(t, s, "foreign", "")
	req := request()
	req.Document.Task.ProjectID = foreign.ID
	v, err := s.PublishManualTask(t.Context(), cmd("foreign-task"), req)
	require(t, err)
	node := func(id domain.TaskID, parent domain.TaskID, deps ...domain.TaskID) domain.Task {
		return domain.Task{ID: id, ProjectID: "P-inbox", ParentTaskID: parent, DependsOn: deps}
	}
	for _, tt := range []struct {
		name  string
		nodes []domain.Task
	}{
		{"self", []domain.Task{node("A", "", "A")}},
		{"two-hop", []domain.Task{node("A", "", "B"), node("B", "", "A")}},
		{"three-hop", []domain.Task{node("A", "", "B"), node("B", "", "C"), node("C", "", "A")}},
		{"ancestor", []domain.Task{node("A", ""), node("B", "A", "A")}},
		{"indirect-ancestor", []domain.Task{node("A", ""), node("B", "A"), node("C", "B", "D"), node("D", "", "A")}},
		{"duplicate", []domain.Task{node("A", "", "B", "B"), node("B", "")}},
		{"parent-cycle", []domain.Task{node("A", "B"), node("B", "A")}},
		{"parent-across-projects", []domain.Task{node("A", domain.TaskID(v.EntityID))}},
		{"cross-project", []domain.Task{node("A", "", domain.TaskID(v.EntityID))}},
		{"missing", []domain.Task{node("A", "", "B")}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := db.View(t.Context(), func(r store.ReadRepository) error {
				return ValidateTaskDAG(r, "P-inbox", tt.nodes...)
			})
			wantCode(t, err, domain.ErrInvalidRequest)
		})
	}
	// Editing an existing intermediary can create an ancestor dependency in
	// another task even if the edited task has no parent.
	parent := childTask(t, s, "", domain.TaskKindGroup, nil, "")
	middle := childTask(t, s, "", domain.TaskKindExecution, nil, "")
	middle = actionHead(t, s, middle.ID)
	d := request()
	d.Document.Task.ParentTaskID = parent.ID
	d.Document.Task.DependsOn = []domain.TaskID{middle.ID}
	_, err = s.PublishManualTask(t.Context(), cmd("dependent"), d)
	require(t, err)
	deps := []domain.TaskID{parent.ID}
	_, err = s.SupplementTask(t.Context(), adminAction("create-ancestor"), SupplementTaskRequest{
		TaskID: middle.ID, ExpectedRevision: middle.CurrentRevision, ExpectedSpecRevision: middle.SpecRevision, SpecPatch: &TaskSpecPatch{DependsOn: &deps},
	})
	wantCode(t, err, domain.ErrInvalidRequest)
	if got := actionHead(t, s, middle.ID); !reflect.DeepEqual(got, middle) {
		t.Fatal("rejected edit changed the task", got)
	}
}

func TestDecomposeDraftsValidateAndPublishInDependencyOrder(t *testing.T) {
	s, db := fixture(t)
	parent := childTask(t, s, "", domain.TaskKindGroup, nil, "")
	spec := request().Document
	spec.Presentation = domain.TaskPresentation{"lane": "engine", "stage": "draft", "order": 1, "Extras": map[string]any{"PhaseID": "01", "sequence": json.Number("9007199254740993")}}
	req := DecomposeTaskRequest{TaskBaseline: baseline(parent), Mode: "manual", Children: []DecomposeChild{
		{LocalKey: "a", Document: spec},
		{LocalKey: "b", Document: spec, DependsOnKeys: []string{"a"}},
		{LocalKey: "c", Document: spec, DependsOn: []domain.TaskID{"b"}},
	}}
	taskDrafts := func() []domain.TaskDraft {
		t.Helper()
		p, err := s.List(t.Context(), domain.ListQuery{Kind: domain.ListTaskDrafts, Limit: 25})
		require(t, err)
		return p.TaskDrafts
	}
	for _, tt := range []struct {
		name string
		deps []domain.TaskID
	}{
		{"batch-cycle", []domain.TaskID{"c"}},
		{"batch-ancestor", []domain.TaskID{parent.ID}},
		{"batch-dangling", []domain.TaskID{"missing"}},
	} {
		req.Children[0].DependsOn = tt.deps
		_, err := s.DecomposeTask(t.Context(), adminAction(tt.name), req)
		wantCode(t, err, domain.ErrInvalidRequest)
		if len(taskDrafts()) != 0 || taskCount(t, db) != 1 {
			t.Fatal("invalid batch left partial data")
		}
	}
	req.Children[0].DependsOn = nil
	first, err := s.DecomposeTask(t.Context(), adminAction("batch"), req)
	require(t, err)
	replayed, err := s.DecomposeTask(t.Context(), adminAction("batch"), req)
	require(t, err)
	if !reflect.DeepEqual(first, replayed) || len(first.Drafts) != 3 || len(taskDrafts()) != 3 || taskCount(t, db) != 1 {
		t.Fatal(first, replayed)
	}
	publish := func(index int, key string) (domain.CommitResult, error) {
		d, err := s.GetTaskDraft(t.Context(), first.Drafts[index].DraftID)
		require(t, err)
		if d.ParentTaskID != parent.ID || d.TaskID != "" || d.Draft.Task.ID == "" {
			t.Fatal(d)
		}
		return s.PublishManualTask(t.Context(), adminAction(key), PublishManualTaskRequest{Document: d.Draft, DraftID: d.ID, DraftVersion: d.Version})
	}
	_, err = publish(2, "too-early")
	wantCode(t, err, domain.ErrInvalidRequest)
	var ids []domain.TaskID
	for i := range first.Drafts {
		res, err := publish(i, "publish-"+string(rune('a'+i)))
		require(t, err)
		ids = append(ids, domain.TaskID(res.EntityID))
		v, err := s.ReadRevision(t.Context(), res.RevisionIDs[0])
		require(t, err)
		m, _, err := ParseFrontmatter(v.RawMarkdown)
		require(t, err)
		extras := m.Presentation["Extras"].(map[string]any)
		if m.Presentation["lane"] != "engine" || m.Presentation["order"] != 1 || extras["PhaseID"] != "01" || extras["sequence"] != 9007199254740993 {
			t.Fatal(m.Presentation)
		}
	}
	require(t, db.View(t.Context(), func(r store.ReadRepository) error {
		g, err := BuildChildrenGraph(r, parent.ID)
		if err == nil && (len(g.Tasks) != 3 || len(g.Edges) != 2 || !g.Readiness[ids[0]].Assignable || g.Readiness[ids[2]].Assignable) {
			t.Fatal(g)
		}
		return err
	}))
}

func TestAcceptedDependencyOnlyChangesReadiness(t *testing.T) {
	s, db := fixture(t)
	refs := request().Document.Task.Inputs
	upstream := childTask(t, s, "", domain.TaskKindAcceptance, refs, "")
	req := request()
	req.Document.Task.DependsOn = []domain.TaskID{upstream.ID}
	v, err := s.PublishManualTask(t.Context(), cmd("downstream"), req)
	require(t, err)
	downstream := actionHead(t, s, domain.TaskID(v.EntityID))
	assign := AssignTaskRequest{TaskID: downstream.ID, ExpectedRevision: downstream.CurrentRevision, ExpectedSpecRevision: downstream.SpecRevision, MemberID: "unused", AppointmentRevisionID: "unused"}
	_, err = s.AssignTask(t.Context(), adminAction("blocked-assign"), assign)
	wantCode(t, err, domain.ErrDependencyUnmet)
	check := func(want bool) {
		t.Helper()
		require(t, db.View(t.Context(), func(r store.ReadRepository) error {
			v, err := EvaluateTaskReadiness(r, downstream)
			if err == nil && v.Assignable != want {
				t.Fatal(v)
			}
			runs, e := r.List(domain.ListQuery{Kind: domain.ListRuns, Limit: 10})
			require(t, e)
			if len(runs.Runs) != 0 {
				t.Fatal("acceptance authorized a run")
			}
			return err
		}))
	}
	check(false)
	_, err = s.AcceptTask(t.Context(), adminAction("accept-upstream"), acceptReq(upstream))
	require(t, err)
	check(true)
	if got := actionHead(t, s, downstream.ID); !reflect.DeepEqual(got, downstream) {
		t.Fatal("dependency completion rewrote downstream state", got)
	}
}

func deliverDAGTask(t *testing.T, s *Service, db *store.DB, id domain.RunID) domain.Task {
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
	obj, err := s.objects.PutVerified(t.Context(), strings.NewReader("done"), domain.ObjectExpectation{SHA256: hash("done"), Size: 4, MediaType: "text/markdown"})
	require(t, err)
	zero := 0
	_, err = s.SubmitCandidate(t.Context(), domain.Candidate{
		SchemaVersion: 1, TaskID: task.ID, RunID: id, MemberID: run.MemberID, TaskRevisionID: run.TaskRevisionID, SpecRevision: run.SpecRevision,
		AppointmentRevisionID: run.AppointmentRevisionID, LeaseEpoch: run.LeaseEpoch, ServiceGeneration: run.ServiceGeneration, InputRefs: task.Inputs,
		Outcome: domain.SubmissionOutcomeCompleted, FilterPolicy: run.FilterPolicy, Report: domain.ArtifactRef{Path: "report.md", Object: obj},
		Summary: "done", ExitCode: &zero, ProcessTreeStopped: true,
	})
	require(t, err)
	return actionHead(t, s, task.ID)
}

func TestReviewReadinessUsesCurrentFixedDelivery(t *testing.T) {
	s, db := fixture(t)
	m, appointment := assignedMember(t, s)
	req := request()
	req.Assign = true
	req.Assignment = AssignTaskRequest{MemberID: m.ID, AppointmentRevisionID: appointment}
	pub, err := s.PublishManualTask(t.Context(), cmd("source"), req)
	require(t, err)
	source := deliverDAGTask(t, s, db, pub.RunID)
	reviewSpec := request().Document
	reviewSpec.Task.Kind = domain.TaskKindReview
	reviewSpec.Task.TargetSubmissionID = source.ActiveSubmissionID
	review, err := s.CreateChildTask(t.Context(), adminAction("review"), CreateChildTaskRequest{TaskBaseline: baseline(source), Mode: "publish", Document: reviewSpec})
	require(t, err)
	reviewTask := actionHead(t, s, domain.TaskID(review.EntityID))
	isReady := func(want bool) {
		t.Helper()
		require(t, db.View(t.Context(), func(r store.ReadRepository) error {
			got, err := EvaluateTaskReadiness(r, reviewTask)
			if err == nil && got.Assignable != want {
				t.Fatal(got)
			}
			return err
		}))
	}
	isReady(true)
	_, err = s.AssignTask(t.Context(), adminAction("author-review"), AssignTaskRequest{TaskID: reviewTask.ID, ExpectedRevision: 1, ExpectedSpecRevision: 1, MemberID: m.ID, AppointmentRevisionID: appointment})
	wantCode(t, err, domain.ErrInvalidRequest)
	title := "new specification"
	_, err = s.SupplementTask(t.Context(), adminAction("revise-source"), SupplementTaskRequest{TaskID: source.ID, ExpectedRevision: source.CurrentRevision, ExpectedSpecRevision: source.SpecRevision, SpecPatch: &TaskSpecPatch{Title: &title}})
	require(t, err)
	isReady(false)
}

func TestAcceptanceNodeAndExplicitGroupSummary(t *testing.T) {
	s, db := fixture(t)
	member, appointment := assignedMember(t, s)
	req := request()
	req.AcceptanceNode, req.Assign = true, true
	req.Assignment = AssignTaskRequest{MemberID: member.ID, AppointmentRevisionID: "bad-appointment"}
	_, err := s.PublishManualTask(t.Context(), adminAction("bad-group"), req)
	wantCode(t, err, domain.ErrNotFound)
	if taskCount(t, db) != 0 {
		t.Fatal("assignment failure committed partial group")
	}
	req.Assignment.AppointmentRevisionID = appointment
	pub, err := s.PublishManualTask(t.Context(), adminAction("group"), req)
	require(t, err)
	group := actionHead(t, s, domain.TaskID(pub.EntityID))
	tasks, err := s.List(t.Context(), domain.ListQuery{Kind: domain.ListTasks, ParentTaskID: group.ID, Limit: 10})
	require(t, err)
	if group.Kind != domain.TaskKindGroup || len(tasks.Tasks) != 2 || pub.RunID == "" {
		t.Fatal(group, tasks, pub)
	}
	var execution, judge domain.Task
	for _, task := range tasks.Tasks {
		switch task.Kind {
		case domain.TaskKindExecution:
			execution = task
		case domain.TaskKindAcceptance:
			judge = task
		}
	}
	runs, err := s.List(t.Context(), domain.ListQuery{Kind: domain.ListRuns, Limit: 10})
	require(t, err)
	if !reflect.DeepEqual(judge.DependsOn, []domain.TaskID{execution.ID}) || judge.OwnerMemberID != "" || len(runs.Runs) != 1 || runs.Runs[0].TaskID != execution.ID {
		t.Fatal(execution, judge, runs)
	}
	_, err = s.AssignTask(t.Context(), adminAction("assign-group"), AssignTaskRequest{TaskID: group.ID, ExpectedRevision: 1, ExpectedSpecRevision: 1, MemberID: member.ID, AppointmentRevisionID: appointment})
	wantCode(t, err, domain.ErrInvalidTransition)
	_, err = s.AcceptTask(t.Context(), adminAction("direct-execution"), acceptReq(execution))
	wantCode(t, err, domain.ErrInvalidTransition)
	_, err = s.AcceptTask(t.Context(), adminAction("judge-dependency"), acceptReq(judge))
	wantCode(t, err, domain.ErrDependencyUnmet)
	execution = deliverDAGTask(t, s, db, pub.RunID)
	_, err = s.AcceptTask(t.Context(), adminAction("accept-execution"), acceptReq(execution))
	require(t, err)
	execution = actionHead(t, s, execution.ID)
	_, err = s.AcceptTask(t.Context(), adminAction("judge-without-input"), acceptReq(judge))
	wantCode(t, err, domain.ErrInvalidRequest)
	fixed := []domain.FixedRef{{SubmissionID: execution.ActiveSubmissionID}}
	_, err = s.SupplementTask(t.Context(), adminAction("pin-delivery"), SupplementTaskRequest{TaskID: judge.ID, ExpectedRevision: judge.CurrentRevision, ExpectedSpecRevision: judge.SpecRevision, SpecPatch: &TaskSpecPatch{Inputs: &fixed}})
	require(t, err)
	judge = actionHead(t, s, judge.ID)
	verdict := acceptReq(judge)
	verdict.AggregateRefs = fixed
	_, err = s.AcceptTask(t.Context(), adminAction("judge-with-delivery"), verdict)
	require(t, err)
	judge = actionHead(t, s, judge.ID)
	if judge.BusinessState != domain.BusinessAccepted || judge.ActiveSubmissionID != "" || actionHead(t, s, group.ID).BusinessState != domain.BusinessPublished {
		t.Fatal("child verdict changed the group", judge)
	}
	require(t, db.View(t.Context(), func(r store.ReadRepository) error {
		ready, err := EvaluateTaskReadiness(r, group)
		if err == nil && (!ready.Summarizable || ready.Assignable) {
			t.Fatal(ready)
		}
		return err
	}))
	summary := SummarizeGroupTaskRequest{TaskBaseline: baseline(group), Summary: "fixed delivery"}
	_, err = s.SummarizeGroupTask(t.Context(), adminAction("missing-aggregate"), summary)
	wantCode(t, err, domain.ErrInputChanged)
	summary.AggregateRefs = []domain.FixedRef{{RevisionID: execution.CurrentRevisionID}, {SubmissionID: execution.ActiveSubmissionID}, {RevisionID: judge.CurrentRevisionID}}
	_, err = s.AcceptTask(t.Context(), adminAction("premature-group"), acceptReq(group))
	wantCode(t, err, domain.ErrInvalidTransition)
	stale := summary
	stale.AggregateRefs = append([]domain.FixedRef(nil), summary.AggregateRefs...)
	stale.AggregateRefs[2] = domain.FixedRef{RevisionID: group.CurrentRevisionID}
	_, err = s.SummarizeGroupTask(t.Context(), adminAction("stale-aggregate"), stale)
	wantCode(t, err, domain.ErrInputChanged)
	_, err = s.SummarizeGroupTask(t.Context(), adminAction("summarize"), summary)
	require(t, err)
	group, original, err := s.ReadTask(t.Context(), group.ID)
	require(t, err)
	if group.BusinessState != domain.BusinessSubmitted || !equalRefSet(group.Inputs, summary.AggregateRefs) || original.Structured.Task.Summary != summary.Summary {
		t.Fatal(group, original)
	}
	verdict = acceptReq(group)
	_, err = s.AcceptTask(t.Context(), adminAction("missing-verdict-refs"), verdict)
	wantCode(t, err, domain.ErrInvalidRequest)
	extra := childTask(t, s, group.ID, domain.TaskKindAcceptance, fixed, "")
	_, err = s.AcceptTask(t.Context(), adminAction("new-child"), acceptReq(extra))
	require(t, err)
	verdict.AggregateRefs = summary.AggregateRefs
	_, err = s.AcceptTask(t.Context(), adminAction("stale-verdict"), verdict)
	wantCode(t, err, domain.ErrInputChanged)
	summary.TaskBaseline = baseline(group)
	summary.AggregateRefs = append(summary.AggregateRefs, domain.FixedRef{RevisionID: actionHead(t, s, extra.ID).CurrentRevisionID})
	_, err = s.SummarizeGroupTask(t.Context(), adminAction("resummarize"), summary)
	require(t, err)
	verdict = acceptReq(actionHead(t, s, group.ID))
	verdict.AggregateRefs = summary.AggregateRefs
	_, err = s.AcceptTask(t.Context(), adminAction("group-verdict"), verdict)
	require(t, err)
	if actionHead(t, s, group.ID).BusinessState != domain.BusinessAccepted {
		t.Fatal("group was not accepted")
	}
}

func TestMoveTaskSubtreePreservesHistoryAndMigratesWork(t *testing.T) {
	s, db := fixture(t)
	dst := createProject(t, s, "destination", "")
	root := childTask(t, s, "", domain.TaskKindGroup, nil, "")
	mid := childTask(t, s, root.ID, domain.TaskKindGroup, nil, "")
	member, appointment := assignedMember(t, s)
	req := CreateChildTaskRequest{TaskBaseline: baseline(mid), Mode: "publish", Document: request().Document, Assign: true, Assignment: AssignTaskRequest{MemberID: member.ID, AppointmentRevisionID: appointment}}
	pub, err := s.CreateChildTask(t.Context(), adminAction("leaf"), req)
	require(t, err)
	leaf := deliverDAGTask(t, s, db, pub.RunID)
	internal := []domain.TaskID{leaf.ID}
	_, err = s.SupplementTask(t.Context(), adminAction("internal-edge"), SupplementTaskRequest{TaskID: root.ID, ExpectedRevision: root.CurrentRevision, ExpectedSpecRevision: root.SpecRevision, SpecPatch: &TaskSpecPatch{DependsOn: &internal}})
	require(t, err)
	root = actionHead(t, s, root.ID)
	draft, err := s.CreateChildTask(t.Context(), adminAction("child-draft"), CreateChildTaskRequest{TaskBaseline: baseline(leaf), Mode: "draft"})
	require(t, err)
	proposal, err := s.DecomposeTask(t.Context(), adminAction("assistant"), DecomposeTaskRequest{TaskBaseline: baseline(mid), Mode: "assistant", Intent: "prepare decomposition"})
	require(t, err)
	exporter, err := store.NewRevisionExporter(db, db.DataDir())
	require(t, err)
	_, err = exporter.SyncOnce(t.Context(), 1000)
	require(t, err)
	var epoch int64
	require(t, db.View(t.Context(), func(r store.ReadRepository) error {
		a, err := r.Authority(domain.AuthorityQuery{TaskID: leaf.ID})
		if err == nil {
			epoch = a.Lease.Epoch
		}
		return err
	}))
	move := MoveTaskSubtreeRequest{TaskBaseline: baseline(root), ProjectID: dst.ID}
	v, err := s.MoveTaskSubtree(t.Context(), adminAction("move"), move)
	require(t, err)
	replay, err := s.MoveTaskSubtree(t.Context(), adminAction("move"), move)
	require(t, err)
	if len(v.RevisionIDs) != 3 || !reflect.DeepEqual(v, replay) || v.EntityID != string(root.ID) {
		t.Fatal(v, replay)
	}
	_, err = exporter.SyncOnce(t.Context(), 1000)
	require(t, err)
	for _, prior := range []domain.Task{root, mid, leaf} {
		cur, rev, err := s.ReadTask(t.Context(), prior.ID)
		require(t, err)
		old, err := s.ReadRevision(t.Context(), prior.CurrentRevisionID)
		require(t, err)
		if cur.ProjectID != dst.ID || cur.ParentTaskID != prior.ParentTaskID || cur.SpecRevision != prior.SpecRevision+1 || cur.CurrentRevision != prior.CurrentRevision+1 ||
			cur.ActiveSubmissionID != "" || cur.BusinessState != domain.BusinessPublished || rev.ParentRevisionID != old.ID ||
			old.Structured.Task.Task.ProjectID != prior.ProjectID || rev.Structured.Task.Task.ProjectID != dst.ID {
			t.Fatal(cur, rev.ParentRevisionID, old)
		}
		for _, revision := range []domain.Revision{old, rev} {
			project := revision.Structured.Task.Task.ProjectID
			path := filepath.Join(db.DataDir(), "exports", "projects", string(project), "tasks", string(cur.ID), "revisions", fmt.Sprintf("%04d.md", revision.RevNum))
			raw, err := os.ReadFile(path)
			require(t, err)
			if string(raw) != revision.RawMarkdown {
				t.Fatal("export did not preserve the revision bytes", path)
			}
		}
	}
	edited, err := s.GetTaskDraft(t.Context(), domain.TaskDraftID(draft.EntityID))
	require(t, err)
	if edited.ProjectID != dst.ID || edited.Draft.Task.ProjectID != dst.ID || edited.Version != 2 || edited.ParentTaskID != leaf.ID {
		t.Fatal(edited)
	}
	require(t, db.View(t.Context(), func(r store.ReadRepository) error {
		a, err := r.Authority(domain.AuthorityQuery{TaskID: leaf.ID})
		if err != nil {
			return err
		}
		if a.Lease == nil || a.Lease.Epoch != epoch+1 || a.Lease.RunID != "" || a.Lease.MemberID != "" || a.Lease.ExpiresAt != nil {
			t.Fatal(a.Lease)
		}
		p, err := r.List(domain.ListQuery{Kind: domain.ListDecisions, EntityID: string(proposal.DecisionID), Limit: 1})
		if err == nil && (len(p.Decisions) != 1 || p.Decisions[0].Status != domain.AssistantDraftStatusStale || p.Decisions[0].PolicyVersion != a.AssistantPolicy.Version ||
			len(p.Decisions[0].BaseRefs) != 2 || p.Decisions[0].BaseRefs[0].Target != domain.VersionAssistantPolicy || p.Decisions[0].BaseRefs[1].RevisionID != mid.CurrentRevisionID) {
			t.Fatal(p.Decisions)
		}
		return err
	}))
}

func TestMoveTaskSubtreeRejectsSplitDependenciesRunsAndScope(t *testing.T) {
	for _, tt := range []struct {
		name string
		code domain.ErrorCode
	}{
		{"child-only", domain.ErrInvalidRequest},
		{"live", domain.ErrInvalidTransition},
		{"unknown", domain.ErrRunUnknown},
		{"terminal", domain.ErrInvalidTransition},
		{"outbound", domain.ErrDependencyUnmet},
		{"inbound", domain.ErrDependencyUnmet},
		{"file-scope", domain.ErrInputChanged},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, db := fixture(t)
			dst := createProject(t, s, "destination", "")
			root := childTask(t, s, "", domain.TaskKindGroup, nil, "")
			root = actionHead(t, s, root.ID)
			spec := request().Document
			if tt.name == "outbound" {
				other := childTask(t, s, "", domain.TaskKindExecution, nil, "")
				spec.Task.DependsOn = []domain.TaskID{other.ID}
			}
			if tt.name == "file-scope" {
				_, err := s.PutProjectBinding(t.Context(), cmd("scope-binding"), PutProjectBindingRequest{ProjectID: "P-inbox", LocalWorkdir: t.TempDir()})
				require(t, err)
				spec.Task.FileScope = []string{"src/**"}
			}
			child := CreateChildTaskRequest{TaskBaseline: baseline(root), Mode: "publish", Document: spec}
			if tt.name == "unknown" || tt.name == "live" {
				m, a := assignedMember(t, s)
				child.Assign = true
				child.Assignment = AssignTaskRequest{MemberID: m.ID, AppointmentRevisionID: a}
			}
			res, err := s.CreateChildTask(t.Context(), adminAction("child"), child)
			require(t, err)
			leaf := actionHead(t, s, domain.TaskID(res.EntityID))
			switch tt.name {
			case "unknown":
				deliveryMutate(t, db, func(r store.TxRepository) error {
					run, err := r.Run(res.RunID)
					if err != nil {
						return err
					}
					run.State = domain.RunUnknown
					return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run})
				})
			case "terminal":
				_, err = s.CancelTask(t.Context(), adminAction("cancel-leaf"), cancelReq(leaf))
				require(t, err)
				leaf = actionHead(t, s, leaf.ID)
			case "inbound":
				external := request()
				external.Document.Task.DependsOn = []domain.TaskID{leaf.ID}
				_, err = s.PublishManualTask(t.Context(), cmd("inbound"), external)
				require(t, err)
			}
			move := MoveTaskSubtreeRequest{TaskBaseline: baseline(root), ProjectID: dst.ID}
			if tt.name == "child-only" {
				move.TaskBaseline = baseline(leaf)
			}
			_, err = s.MoveTaskSubtree(t.Context(), adminAction("move"), move)
			wantCode(t, err, tt.code)
			for _, before := range []domain.Task{root, leaf} {
				if got := actionHead(t, s, before.ID); !reflect.DeepEqual(got, before) {
					t.Fatal("rejected move partially changed the subtree", got)
				}
			}
		})
	}
}
