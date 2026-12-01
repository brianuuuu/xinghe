package docflow

import (
	"context"
	"errors"
	"fmt"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

// ValidateTaskDAG checks the complete project graph with the proposed task
// heads overlaid. New tasks must already have IDs allocated by the caller.
func ValidateTaskDAG(r store.ReadRepository, project domain.ProjectID, proposed ...domain.Task) error {
	tasks, err := taskPages(r, domain.ListQuery{ProjectID: project})
	if err != nil {
		return err
	}
	graph := make(map[domain.TaskID]domain.Task, len(tasks)+len(proposed))
	for _, t := range tasks {
		graph[t.ID] = t
	}
	for _, t := range proposed {
		if t.ID == "" || t.ProjectID != project {
			return invalid("DAG nodes require an ID and the same project")
		}
		graph[t.ID] = t
	}
	for _, t := range graph {
		if _, ok := graph[t.ParentTaskID]; t.ParentTaskID != "" && !ok {
			return invalid(fmt.Sprintf("parent %s of %s is missing or in another project", t.ParentTaskID, t.ID))
		}
		seen := make(map[domain.TaskID]bool, len(t.DependsOn))
		for _, dep := range t.DependsOn {
			if _, ok := graph[dep]; !ok {
				return invalid(fmt.Sprintf("dependency %s of %s is missing or in another project", dep, t.ID))
			}
			if seen[dep] {
				return invalid(fmt.Sprintf("duplicate dependency %s of %s", dep, t.ID))
			}
			seen[dep] = true
		}
	}
	if err = checkTaskCycles(graph, func(t domain.Task) []domain.TaskID {
		if t.ParentTaskID == "" {
			return nil
		}
		return []domain.TaskID{t.ParentTaskID}
	}, "parent"); err != nil {
		return err
	}
	if err = checkTaskCycles(graph, func(t domain.Task) []domain.TaskID { return t.DependsOn }, "dependency"); err != nil {
		return err
	}
	for _, t := range graph {
		if t.ParentTaskID == "" || len(t.DependsOn) == 0 {
			continue
		}
		ancestors := map[domain.TaskID]bool{}
		for id := t.ParentTaskID; id != ""; id = graph[id].ParentTaskID {
			ancestors[id] = true
		}
		seen := map[domain.TaskID]bool{}
		pending := append([]domain.TaskID(nil), t.DependsOn...)
		for len(pending) > 0 {
			id := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			if ancestors[id] {
				return invalid(fmt.Sprintf("task %s depends on ancestor %s", t.ID, id))
			}
			if !seen[id] {
				seen[id] = true
				pending = append(pending, graph[id].DependsOn...)
			}
		}
	}
	return nil
}

func checkTaskCycles(graph map[domain.TaskID]domain.Task, edges func(domain.Task) []domain.TaskID, name string) error {
	visiting, done := map[domain.TaskID]bool{}, map[domain.TaskID]bool{}
	var visit func(domain.TaskID) error
	visit = func(id domain.TaskID) error {
		if visiting[id] {
			return invalid(fmt.Sprintf("%s cycle at task %s", name, id))
		}
		if done[id] {
			return nil
		}
		visiting[id] = true
		for _, next := range edges(graph[id]) {
			if err := visit(next); err != nil {
				return err
			}
		}
		delete(visiting, id)
		done[id] = true
		return nil
	}
	for id := range graph {
		if err := visit(id); err != nil {
			return err
		}
	}
	return nil
}

func hasCode(err error, code domain.ErrorCode) bool {
	var app *domain.AppError
	return errors.As(err, &app) && app.Code == code
}

// taskDependencies returns the fixed review target when the dependency gate
// passes, allowing assignment to also enforce separation from the author.
func taskDependencies(r store.ReadRepository, t domain.Task) (domain.Submission, error) {
	unmet := deliveryError(domain.ErrDependencyUnmet, "task dependencies unmet")
	var target domain.Submission
	deps := t.DependsOn
	if t.Kind == domain.TaskKindReview {
		if t.TargetSubmissionID == "" {
			return target, unmet
		}
		var err error
		target, err = r.Submission(t.TargetSubmissionID)
		if hasCode(err, domain.ErrNotFound) {
			return target, unmet
		}
		if err != nil {
			return target, err
		}
		if len(deps) == 0 {
			deps = []domain.TaskID{target.TaskID}
		}
	}
	for _, id := range deps {
		upstream, err := r.Task(id)
		if hasCode(err, domain.ErrNotFound) {
			return target, unmet
		}
		if err != nil {
			return target, err
		}
		if upstream.ProjectID != t.ProjectID {
			return target, unmet
		}
		if t.Kind == domain.TaskKindReview {
			if !submittedState(upstream.BusinessState) || upstream.ActiveSubmissionID != target.ID ||
				target.TaskID != id || target.SpecRevision != upstream.SpecRevision || target.Outcome != domain.SubmissionOutcomeCompleted {
				return target, unmet
			}
		} else if upstream.BusinessState != domain.BusinessAccepted {
			return target, unmet
		}
	}
	return target, nil
}

type TaskReadiness struct {
	Assignable   bool     `json:"assignable"`
	Summarizable bool     `json:"summarizable"`
	Acceptable   bool     `json:"acceptable"`
	Reasons      []string `json:"reasons"`
	fixedInputs  *store.ReferenceClosure
}

func EvaluateTaskReadiness(r store.ReadRepository, t domain.Task) (TaskReadiness, error) {
	v := TaskReadiness{Reasons: []string{}}
	if t.Kind == domain.TaskKindGroup || t.Kind == domain.TaskKindAcceptance {
		v.Reasons = append(v.Reasons, "admin_only")
	}
	if t.BusinessState.IsTerminal() {
		v.Reasons = append(v.Reasons, "terminal")
		return v, nil
	}
	if t.ClarificationPending || t.BlockReason != "" {
		v.Reasons = append(v.Reasons, "blocked")
		return v, nil
	}
	if err := activeProject(r, t.ProjectID); err != nil {
		if !hasCode(err, domain.ErrInvalidTransition) {
			return v, err
		}
		v.Reasons = append(v.Reasons, "project_archived")
		return v, nil
	}
	switch t.Kind {
	case domain.TaskKindGroup:
		refs, err := childAggregate(r, t)
		if hasCode(err, domain.ErrInvalidTransition) {
			v.Reasons = append(v.Reasons, "children_pending")
		} else if err != nil {
			return v, err
		} else {
			v.Acceptable = t.BusinessState == domain.BusinessSubmitted && equalRefSet(refs, t.Inputs)
			v.Summarizable = t.BusinessState == domain.BusinessPublished || t.BusinessState == domain.BusinessNeedsRevision ||
				t.BusinessState == domain.BusinessSubmitted && !v.Acceptable
		}
	case domain.TaskKindAcceptance:
		inputs, err := checkAcceptanceInputs(r, t)
		switch {
		case hasCode(err, domain.ErrDependencyUnmet):
			v.Reasons = append(v.Reasons, "dependency_pending")
		case hasCode(err, domain.ErrInvalidRequest), hasCode(err, domain.ErrNotFound), hasCode(err, domain.ErrIntegrityError):
			v.Reasons = append(v.Reasons, "fixed_inputs_required")
		case err != nil:
			return v, err
		default:
			v.Acceptable = t.BusinessState == domain.BusinessPublished || t.BusinessState == domain.BusinessSubmitted || t.BusinessState == domain.BusinessAwaitingAcceptance
			v.fixedInputs = inputs
		}
	case domain.TaskKindExecution, domain.TaskKindReview:
		if t.BusinessState != domain.BusinessPublished && t.BusinessState != domain.BusinessNeedsRevision {
			v.Reasons = append(v.Reasons, "state")
			return v, nil
		}
		_, err := taskDependencies(r, t)
		if hasCode(err, domain.ErrDependencyUnmet) {
			v.Reasons = append(v.Reasons, "dependency_pending")
		} else if err != nil {
			return v, err
		}
		state, err := r.TaskOpenRunState(t.ID)
		if err != nil {
			return v, err
		}
		if state != "" {
			v.Reasons = append(v.Reasons, "active_run")
		}
		v.Assignable = len(v.Reasons) == 0
	}
	return v, nil
}

// VerifyReadinessInputs checks immutable object bytes after releasing the
// database snapshot from which the readiness and reference closure were read.
func (s *Service) VerifyReadinessInputs(ctx context.Context, v TaskReadiness) TaskReadiness {
	if v.Acceptable && v.fixedInputs != nil && v.fixedInputs.Verify(ctx, s.objects) != nil {
		v.Acceptable = false
		v.Reasons = append(v.Reasons, "fixed_inputs_unreadable")
	}
	return v
}

type TaskEdge struct {
	From domain.TaskID `json:"from"`
	To   domain.TaskID `json:"to"`
}

type ChildTaskNode struct {
	Task         domain.Task
	Presentation domain.TaskPresentation
}

type ChildrenGraph struct {
	Tasks     []ChildTaskNode
	Edges     []TaskEdge
	Readiness map[domain.TaskID]TaskReadiness
}

// taskSubtree returns parents before their children, including the root.
func taskSubtree(tasks []domain.Task, root domain.Task) ([]domain.Task, error) {
	children := map[domain.TaskID][]domain.Task{}
	for _, t := range tasks {
		children[t.ParentTaskID] = append(children[t.ParentTaskID], t)
	}
	seen := map[domain.TaskID]bool{}
	tree := []domain.Task{root}
	for i := 0; i < len(tree); i++ {
		t := tree[i]
		if seen[t.ID] || t.ProjectID != root.ProjectID {
			return nil, invalid("subtree has a parent cycle or spans projects")
		}
		seen[t.ID] = true
		tree = append(tree, children[t.ID]...)
	}
	return tree, nil
}

func BuildChildrenGraph(r store.ReadRepository, taskID domain.TaskID) (ChildrenGraph, error) {
	g := ChildrenGraph{Tasks: []ChildTaskNode{}, Edges: []TaskEdge{}, Readiness: map[domain.TaskID]TaskReadiness{}}
	root, err := r.Task(taskID)
	if err != nil {
		return g, err
	}
	tasks, err := taskPages(r, domain.ListQuery{ProjectID: root.ProjectID})
	if err != nil {
		return g, err
	}
	tree, err := taskSubtree(tasks, root)
	if err != nil {
		return g, err
	}
	for _, t := range tree[1:] {
		d, err := taskDocument(r, t)
		if err != nil {
			return g, err
		}
		ready, err := EvaluateTaskReadiness(r, t)
		if err != nil {
			return g, err
		}
		g.Tasks = append(g.Tasks, ChildTaskNode{Task: t, Presentation: d.Presentation})
		g.Readiness[t.ID] = ready
		for _, dep := range t.DependsOn {
			g.Edges = append(g.Edges, TaskEdge{From: dep, To: t.ID})
		}
	}
	return g, nil
}
