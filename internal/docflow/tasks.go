package docflow

import (
	"context"
	"strings"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

func taskDocType(t domain.Task) domain.DocType {
	if t.Kind == domain.TaskKindReview {
		return domain.DocTypeReviewTask
	}
	return domain.DocTypeTask
}

func taskDocument(r store.ReadRepository, t domain.Task) (domain.TaskDocument, error) {
	v, err := readContent(r, t.CurrentRevisionID)
	if err != nil {
		return domain.TaskDocument{}, err
	}
	if v.Structured.Task == nil {
		return domain.TaskDocument{}, invalid("missing task document")
	}
	d := *v.Structured.Task
	d.Task = t
	return d, nil
}

func checkTaskParent(r store.ReadRepository, t domain.Task) error {
	if t.ParentTaskID == "" {
		return nil
	}
	parent, err := r.Task(t.ParentTaskID)
	if hasCode(err, domain.ErrNotFound) {
		return invalid("parent task does not exist")
	}
	if err != nil {
		return err
	}
	if parent.ProjectID != t.ProjectID {
		return invalid("parent must be in the same project")
	}
	if parent.BusinessState.IsTerminal() {
		return deliveryError(domain.ErrInvalidTransition, "parent is terminal")
	}
	return nil
}

func validateScopePatterns(scope []string) error {
	for _, pattern := range scope {
		if err := domain.ValidateFileScopePattern(pattern); err != nil {
			return err
		}
	}
	return nil
}

func validateTaskScope(r store.ReadRepository, t domain.Task) error {
	if len(t.FileScope) == 0 {
		return nil
	}
	if t.Kind == domain.TaskKindReview {
		return invalid("review requires empty file scope")
	}
	b, err := r.ProjectBinding(t.ProjectID)
	if err != nil {
		return err
	}
	if b == nil {
		return invalid("file scope requires a project workdir")
	}
	return validateScopePatterns(t.FileScope)
}

func validateTaskSpec(r store.ReadRepository, d domain.TaskDocument) error {
	t := d.Task
	if err := validateTaskScope(r, t); err != nil {
		return err
	}
	if t.Kind != domain.TaskKindReview {
		if t.TargetSubmissionID != "" {
			return invalid("only review tasks have a target submission")
		}
	} else {
		if t.TargetSubmissionID == "" {
			return invalid("review requires a fixed target submission")
		}
		target, err := r.Submission(t.TargetSubmissionID)
		if err != nil {
			return err
		}
		source, err := r.Task(target.TaskID)
		if err != nil {
			return err
		}
		if source.ProjectID != t.ProjectID || source.ID == t.ID {
			return invalid("review target must be another task in the same project")
		}
	}
	for _, ref := range t.Inputs {
		if ref.RevisionID != "" {
			if _, err := r.Revision(ref.RevisionID); err != nil {
				return err
			}
		}
		if ref.SubmissionID != "" {
			if _, err := r.Submission(ref.SubmissionID); err != nil {
				return err
			}
		}
	}
	return nil
}

func appendTaskOutbox(r store.TxRepository, v domain.Revision) error {
	for _, topic := range []domain.OutboxTopic{domain.OutboxTopicExportRevision, domain.OutboxTopicSSEBroadcast} {
		event := domain.OutboxEvent{CauseID: string(v.ChangeID) + "/" + string(topic) + "/" + v.DocID, Topic: topic, EventType: "task.updated", AggregateType: "task", AggregateID: v.DocID, Payload: domain.OutboxPayload{ChangeID: v.ChangeID, RevisionID: v.ID, Revision: v.RevNum}, CreatedAt: v.CreatedAt}
		if err := r.AppendOutbox(event); err != nil {
			return err
		}
	}
	return nil
}

func publicationNodes(d domain.TaskDocument, acceptance bool) ([]domain.TaskDocument, error) {
	if d.Task.ID == "" {
		id, err := newID("T-")
		if err != nil {
			return nil, err
		}
		d.Task.ID = domain.TaskID(id)
	}
	if !acceptance {
		return []domain.TaskDocument{d}, nil
	}
	if d.Task.Kind != domain.TaskKindExecution || d.Task.TargetSubmissionID != "" {
		return nil, invalid("acceptance node requires an execution specification")
	}
	executionID, err := newID("T-")
	if err != nil {
		return nil, err
	}
	acceptanceID, err := newID("T-")
	if err != nil {
		return nil, err
	}
	group, execution, judge := d, d, d
	group.Task.Kind = domain.TaskKindGroup
	group.Task.DependsOn, group.Task.FileScope, group.Task.Inputs = nil, nil, nil
	execution.Task.ID, execution.Task.ParentTaskID = domain.TaskID(executionID), group.Task.ID
	judge.Task.ID, judge.Task.ParentTaskID = domain.TaskID(acceptanceID), group.Task.ID
	judge.Task.Title += " · 验收"
	judge.Task.Kind = domain.TaskKindAcceptance
	judge.Task.DependsOn = []domain.TaskID{execution.Task.ID}
	// A future delivery cannot be pinned at publication time. The administrator
	// fixes the acceptance inputs through a specification revision.
	judge.Task.Inputs, judge.Task.FileScope = nil, nil
	return []domain.TaskDocument{group, execution, judge}, nil
}

type TaskBaseline struct {
	TaskID                                 domain.TaskID
	ExpectedRevision, ExpectedSpecRevision int64
}

type CreateChildTaskRequest struct {
	TaskBaseline
	Mode       string
	Document   domain.TaskDocument
	Assign     bool
	Assignment AssignTaskRequest
}

func (s *Service) CreateChildTask(ctx context.Context, cmd domain.CommandContext, req CreateChildTaskRequest) (domain.CommitResult, error) {
	if err := requireAdmin(cmd); err != nil {
		return domain.CommitResult{}, err
	}
	cmd, err := actionExpected(cmd, req.TaskID, req.ExpectedRevision, req.ExpectedSpecRevision)
	if err != nil {
		return domain.CommitResult{}, err
	}
	switch req.Mode {
	case "publish":
		return s.publishManualTask(ctx, cmd, PublishManualTaskRequest{Document: req.Document, Assign: req.Assign, Assignment: req.Assignment}, req.TaskID)
	case "draft":
		if req.Assign {
			return domain.CommitResult{}, invalid("draft mode cannot assign a task")
		}
		return s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
			parent, err := actionTask(r, cmd, req.TaskID)
			if err != nil {
				return err
			}
			d := req.Document
			if d.Task.ParentTaskID != "" && d.Task.ParentTaskID != req.TaskID {
				return invalid("spec parent differs from the requested parent")
			}
			d.Task.ID = ""
			d.Task.ParentTaskID, d.Task.ProjectID = parent.Task.ID, parent.Task.ProjectID
			id, err := newID("D-")
			if err != nil {
				return err
			}
			draft := newChildDraft(cmd, domain.TaskDraftID(id), parent.Task, d, time.Now().UTC())
			return saveDraftChange(r, cmd, draft, "save_task_draft")
		})
	default:
		return domain.CommitResult{}, invalid("child mode must be draft or publish")
	}
}

func newChildDraft(cmd domain.CommandContext, id domain.TaskDraftID, parent domain.Task, d domain.TaskDocument, now time.Time) domain.TaskDraft {
	return domain.TaskDraft{ID: id, ProjectID: parent.ProjectID, ParentTaskID: parent.ID, BaseRevisionID: parent.CurrentRevisionID, Draft: d, Version: 1, Status: domain.TaskDraftStatusEditing, CreatedBy: cmd.PrincipalID, UpdatedAt: now}
}

type DecomposeChild struct {
	LocalKey      string
	Document      domain.TaskDocument
	DependsOn     []domain.TaskID
	DependsOnKeys []string
}

type DecomposeTaskRequest struct {
	TaskBaseline
	Mode     string
	Intent   string
	Children []DecomposeChild
}

type NewTaskDraft struct {
	DraftID domain.TaskDraftID `json:"draft_id"`
	Version int64              `json:"version"`
}

type DecomposeTaskResult struct {
	Drafts     []NewTaskDraft    `json:"drafts,omitempty"`
	DecisionID domain.DecisionID `json:"decision_id,omitempty"`
}

func (s *Service) DecomposeTask(ctx context.Context, cmd domain.CommandContext, req DecomposeTaskRequest) (DecomposeTaskResult, error) {
	var result DecomposeTaskResult
	if err := requireAdmin(cmd); err != nil {
		return result, err
	}
	cmd, err := actionExpected(cmd, req.TaskID, req.ExpectedRevision, req.ExpectedSpecRevision)
	if err != nil {
		return result, err
	}
	switch req.Mode {
	case "manual":
		if len(req.Children) == 0 || strings.TrimSpace(req.Intent) != "" {
			return result, invalid("manual decomposition requires children")
		}
	case "assistant":
		if len(req.Children) != 0 || strings.TrimSpace(req.Intent) == "" {
			return result, invalid("assistant decomposition requires an intent")
		}
	default:
		return result, invalid("decomposition mode must be manual or assistant")
	}
	commit, err := s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		parent, err := actionTask(r, cmd, req.TaskID)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		if req.Mode == "assistant" {
			return proposeDecomposition(r, cmd, parent.Task, req.Intent, now)
		}
		return saveDecomposition(r, cmd, parent.Task, req.Children, now)
	})
	if err != nil {
		return DecomposeTaskResult{}, err
	}
	if req.Mode == "assistant" {
		result.DecisionID = domain.DecisionID(commit.EntityID)
	}
	for _, id := range commit.DraftIDs {
		result.Drafts = append(result.Drafts, NewTaskDraft{DraftID: id, Version: 1})
	}
	return result, nil
}

func saveDecomposition(r store.TxRepository, cmd domain.CommandContext, parent domain.Task, children []DecomposeChild, now time.Time) error {
	drafts := make([]domain.TaskDraft, len(children))
	tasks := make([]domain.Task, len(children))
	keys := map[string]domain.TaskID{}
	for i, child := range children {
		d := child.Document
		if d.Task.ParentTaskID != "" && d.Task.ParentTaskID != parent.ID {
			return invalid("decomposition child has a different parent")
		}
		d.Task.ProjectID, d.Task.ParentTaskID = parent.ProjectID, parent.ID
		id, err := newID("D-")
		if err != nil {
			return err
		}
		d.Task.ID = domain.TaskID("T-" + strings.TrimPrefix(id, "D-"))
		if child.LocalKey != "" {
			if keys[child.LocalKey] != "" {
				return invalid("duplicate local key")
			}
			keys[child.LocalKey] = d.Task.ID
		}
		drafts[i] = newChildDraft(cmd, domain.TaskDraftID(id), parent, d, now)
	}
	for i, child := range children {
		t := &drafts[i].Draft.Task
		deps := append(append([]domain.TaskID(nil), t.DependsOn...), child.DependsOn...)
		for j, dep := range deps {
			if id := keys[string(dep)]; id != "" {
				deps[j] = id
			}
		}
		for _, key := range child.DependsOnKeys {
			id := keys[key]
			if id == "" {
				return invalid("unknown decomposition dependency key")
			}
			deps = append(deps, id)
		}
		t.DependsOn = deps
		tasks[i] = *t
	}
	if err := ValidateTaskDAG(r, parent.ProjectID, tasks...); err != nil {
		return err
	}
	for _, draft := range drafts {
		if err := saveDraftChange(r, cmd, draft, "decompose"); err != nil {
			return err
		}
	}
	return nil
}

func proposeDecomposition(r store.TxRepository, cmd domain.CommandContext, parent domain.Task, intent string, now time.Time) error {
	a, err := r.Authority(domain.AuthorityQuery{})
	if err != nil {
		return err
	}
	id, err := newID("DEC-")
	if err != nil {
		return err
	}
	cid, err := newID("CH-")
	if err != nil {
		return err
	}
	d := domain.AssistantDraft{
		ID: domain.DecisionID(id), TaskID: parent.ID, MemberID: a.AssistantPolicy.MemberID, PolicyVersion: a.AssistantPolicy.Version,
		Kind: domain.AssistantDraftKindActionProposal, Status: domain.AssistantDraftStatusPendingConfirm, Action: "decompose", Intent: intent,
		BaseRefs: []domain.VersionExpectation{{DocType: taskDocType(parent), DocID: string(parent.ID), RevisionID: parent.CurrentRevisionID, CurrentRevision: parent.CurrentRevision, SpecRevision: parent.SpecRevision, SubmissionID: parent.ActiveSubmissionID}},
		Version:  1, CreatedAt: now,
	}
	change := domain.Change{ID: domain.ChangeID(cid), PrincipalID: cmd.PrincipalID, Action: "propose_decompose", EntityType: domain.DocTypeTask, EntityID: id, BeforeRefs: []domain.FixedRef{{RevisionID: parent.CurrentRevisionID}}, RequestSHA256: cmd.RequestSHA256, CreatedAt: now}
	if err = r.AppendChange(change); err != nil {
		return err
	}
	if err = r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateAssistantDraft, AssistantDraft: &d}); err != nil {
		return err
	}
	return r.AppendOutbox(domain.OutboxEvent{CauseID: cid + "/sse_broadcast/" + id, Topic: domain.OutboxTopicSSEBroadcast, EventType: "decision.updated", AggregateType: "decision", AggregateID: id, Payload: domain.OutboxPayload{ChangeID: change.ID, Revision: 1}, CreatedAt: now})
}

func childAggregate(r store.ReadRepository, t domain.Task) ([]domain.FixedRef, error) {
	children, err := taskPages(r, domain.ListQuery{ParentTaskID: t.ID})
	if err != nil {
		return nil, err
	}
	var refs []domain.FixedRef
	for _, child := range children {
		if child.BusinessState == domain.BusinessCancelled || t.Kind == domain.TaskKindExecution && child.Kind == domain.TaskKindReview {
			continue
		}
		if child.ProjectID != t.ProjectID || child.BusinessState != domain.BusinessAccepted {
			return nil, deliveryError(domain.ErrInvalidTransition, "required child is not accepted in the same project")
		}
		refs = append(refs, domain.FixedRef{RevisionID: child.CurrentRevisionID})
		if child.ActiveSubmissionID != "" || child.Kind == domain.TaskKindExecution || child.Kind == domain.TaskKindReview {
			if _, err = activeSubmission(r, child, child.ActiveSubmissionID); err != nil {
				return nil, deliveryError(domain.ErrInvalidTransition, "required child has no valid active submission")
			}
			refs = append(refs, domain.FixedRef{SubmissionID: child.ActiveSubmissionID})
		}
	}
	if t.Kind == domain.TaskKindGroup && len(refs) == 0 {
		return nil, deliveryError(domain.ErrInvalidTransition, "group requires at least one non-cancelled child")
	}
	return refs, nil
}

type SummarizeGroupTaskRequest struct {
	TaskBaseline
	Summary       string
	AggregateRefs []domain.FixedRef
}

func (s *Service) SummarizeGroupTask(ctx context.Context, cmd domain.CommandContext, req SummarizeGroupTaskRequest) (domain.CommitResult, error) {
	cmd, err := actionExpected(cmd, req.TaskID, req.ExpectedRevision, req.ExpectedSpecRevision)
	if err != nil {
		return domain.CommitResult{}, err
	}
	if err = requireAdmin(cmd); err != nil {
		return domain.CommitResult{}, err
	}
	if err = s.verifyActionRefs(ctx, req.AggregateRefs); err != nil {
		return domain.CommitResult{}, err
	}
	return s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		d, err := actionTask(r, cmd, req.TaskID)
		if err != nil {
			return err
		}
		t := &d.Task
		if t.Kind != domain.TaskKindGroup || t.ClarificationPending || t.BlockReason != "" ||
			(t.BusinessState != domain.BusinessPublished && t.BusinessState != domain.BusinessNeedsRevision && t.BusinessState != domain.BusinessSubmitted) {
			return deliveryError(domain.ErrInvalidTransition, "group cannot be summarized in this state")
		}
		refs, err := childAggregate(r, *t)
		if err != nil {
			return err
		}
		if !equalRefSet(refs, req.AggregateRefs) {
			return deliveryError(domain.ErrInputChanged, "aggregate references do not match all current required children")
		}
		now := time.Now().UTC()
		cid, err := actionChange(r, cmd, d, "summarize_group", req.Summary, now)
		if err != nil {
			return err
		}
		t.Inputs = refs
		t.BusinessState = domain.BusinessSubmitted
		d.Summary = req.Summary
		if strings.TrimSpace(d.Summary) == "" {
			d.Summary = "已汇总全部必需子任务的固定版本与交付。"
		}
		if err = staleDrafts(r, map[domain.TaskID]bool{t.ID: true}, nil, now); err != nil {
			return err
		}
		return persistAction(r, cmd, d, cid, "summarize_group", "", nil, "", now)
	})
}

func checkAcceptanceInputs(r store.ReadRepository, t domain.Task) (*store.ReferenceClosure, error) {
	if _, err := taskDependencies(r, t); err != nil {
		return nil, err
	}
	if len(t.Inputs) == 0 || !equalRefSet(t.Inputs, t.Inputs) {
		return nil, invalid("acceptance requires distinct fixed inputs")
	}
	for _, ref := range t.Inputs {
		if ref.SubmissionID == "" {
			continue
		}
		s, err := r.Submission(ref.SubmissionID)
		if err != nil {
			return nil, err
		}
		if s.Outcome != domain.SubmissionOutcomeCompleted {
			return nil, invalid("acceptance inputs require completed submissions")
		}
	}
	inputs := store.NewReferenceClosure()
	return inputs, inputs.Collect(r, t.Inputs)
}

type MoveTaskSubtreeRequest struct {
	TaskBaseline
	ProjectID domain.ProjectID
}

func (s *Service) MoveTaskSubtree(ctx context.Context, cmd domain.CommandContext, req MoveTaskSubtreeRequest) (domain.CommitResult, error) {
	if err := requireAdmin(cmd); err != nil {
		return domain.CommitResult{}, err
	}
	cmd, err := actionExpected(cmd, req.TaskID, req.ExpectedRevision, req.ExpectedSpecRevision)
	if err != nil {
		return domain.CommitResult{}, err
	}
	return s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		if err := authorize(r, cmd); err != nil {
			return err
		}
		root, err := r.Task(req.TaskID)
		if err != nil {
			return err
		}
		if root.ParentTaskID != "" || root.ProjectID == req.ProjectID {
			return invalid("move requires a root task and a different project")
		}
		if err = activeProject(r, req.ProjectID); err != nil {
			return err
		}
		tasks, err := taskPages(r, domain.ListQuery{})
		if err != nil {
			return err
		}
		tree, err := taskSubtree(tasks, root)
		if err != nil {
			return err
		}
		binding, err := r.ProjectBinding(req.ProjectID)
		if err != nil {
			return err
		}
		moved := make(map[domain.TaskID]bool, len(tree))
		submissions := map[domain.SubmissionID]bool{}
		for _, t := range tree {
			if t.BusinessState.IsTerminal() {
				return deliveryError(domain.ErrInvalidTransition, "subtree contains a terminal task")
			}
			if err = requireIdleTask(r, t.ID); err != nil {
				return err
			}
			if binding == nil && len(t.FileScope) != 0 {
				return deliveryError(domain.ErrInputChanged, "target project has no workdir for the subtree file scope")
			}
			moved[t.ID] = true
			if t.ActiveSubmissionID != "" {
				submissions[t.ActiveSubmissionID] = true
			}
		}
		if err = checkMoveDependencies(r, tasks, moved); err != nil {
			return err
		}
		proposed := append([]domain.Task(nil), tree...)
		for i := range proposed {
			proposed[i].ProjectID = req.ProjectID
		}
		if err = ValidateTaskDAG(r, req.ProjectID, proposed...); err != nil {
			return err
		}
		now := time.Now().UTC()
		revisions := map[domain.RevisionID]domain.RevisionID{}
		for _, t := range tree {
			d, err := taskDocument(r, t)
			if err != nil {
				return err
			}
			old := t.CurrentRevisionID
			d.Task.ProjectID = req.ProjectID
			d.Task.SpecRevision++
			d.Task.ActiveSubmissionID = ""
			if submittedState(d.Task.BusinessState) {
				d.Task.BusinessState = domain.BusinessPublished
				d.Summary = ""
			}
			if err = releaseTaskLease(r, t.ID); err != nil {
				return err
			}
			cid, err := actionChange(r, cmd, d, "move_project", string(req.ProjectID), now)
			if err != nil {
				return err
			}
			if err = persistAction(r, cmd, d, cid, "move_project", "", nil, "", now); err != nil {
				return err
			}
			head, err := r.Task(t.ID)
			if err != nil {
				return err
			}
			revisions[old] = head.CurrentRevisionID
		}
		if err = moveEditingDrafts(r, cmd, root.ProjectID, req.ProjectID, moved, revisions, now); err != nil {
			return err
		}
		return staleDrafts(r, moved, submissions, now)
	})
}

func checkMoveDependencies(r store.ReadRepository, tasks []domain.Task, moved map[domain.TaskID]bool) error {
	for _, t := range tasks {
		deps := t.DependsOn
		if t.Kind == domain.TaskKindReview && t.TargetSubmissionID != "" {
			target, err := r.Submission(t.TargetSubmissionID)
			if err != nil {
				return err
			}
			deps = append(append([]domain.TaskID(nil), deps...), target.TaskID)
		}
		for _, dep := range deps {
			if moved[t.ID] != moved[dep] {
				return deliveryError(domain.ErrDependencyUnmet, "dependency crosses the subtree boundary")
			}
		}
	}
	return nil
}

func moveEditingDrafts(r store.TxRepository, cmd domain.CommandContext, source, target domain.ProjectID, moved map[domain.TaskID]bool, revisions map[domain.RevisionID]domain.RevisionID, now time.Time) error {
	q := domain.ListQuery{Kind: domain.ListTaskDrafts, ProjectID: source, DraftStatus: domain.TaskDraftStatusEditing, Limit: 1000}
	for {
		page, err := r.List(q)
		if err != nil {
			return err
		}
		for _, draft := range page.TaskDrafts {
			normalizeDraft(&draft)
			if !moved[draft.TaskID] && !moved[draft.ParentTaskID] {
				continue
			}
			draft.ProjectID = target
			draft.Draft.Task.ProjectID = target
			if head := revisions[draft.BaseRevisionID]; head != "" {
				draft.BaseRevisionID = head
			}
			draft.Version++
			draft.UpdatedAt = now
			if err = saveDraftChange(r, cmd, draft, "move_project"); err != nil {
				return err
			}
		}
		if page.NextCursor == "" {
			return nil
		}
		q.Cursor = page.NextCursor
	}
}
