package docflow

import (
	"context"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

type PutProjectBindingRequest struct {
	ProjectID       domain.ProjectID
	ExpectedVersion int64
	LocalWorkdir    string
	ExcludeRules    []string
}

func (s *Service) GetProjectBinding(ctx context.Context, id domain.ProjectID) (b *domain.ProjectBinding, err error) {
	err = s.transactions.View(ctx, func(r store.ReadRepository) error {
		if _, e := projectHead(r, id); e != nil {
			return e
		}
		var e error
		b, e = r.ProjectBinding(id)
		return e
	})
	return
}
func (s *Service) PutProjectBinding(ctx context.Context, cmd domain.CommandContext, req PutProjectBindingRequest) (domain.CommitResult, error) {
	if req.ExpectedVersion < 0 {
		return domain.CommitResult{}, invalid("invalid binding version")
	}
	canonical, err := store.ResolveProjectWorkdir(req.LocalWorkdir, s.dataDir)
	if err != nil {
		return domain.CommitResult{}, err
	}
	cmd.ExpectedVersions = append(append([]domain.VersionExpectation(nil), cmd.ExpectedVersions...), domain.VersionExpectation{Target: domain.VersionProjectBinding, DocID: string(req.ProjectID), Version: req.ExpectedVersion})
	return s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		if err := authorize(r, cmd); err != nil {
			return err
		}
		if err := activeProject(r, req.ProjectID); err != nil {
			return err
		}
		if err := idleProject(r, req.ProjectID); err != nil {
			return err
		}
		b := domain.ProjectBinding{ProjectID: req.ProjectID, LocalWorkdir: req.LocalWorkdir, CanonicalWorkdir: canonical, ExcludeRules: req.ExcludeRules, Version: req.ExpectedVersion + 1, UpdatedAt: time.Now().UTC()}
		if err := r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateProjectBinding, ProjectBinding: &b}); err != nil {
			return err
		}
		return bindingChange(r, cmd, req.ProjectID, b.Version, "update_project_binding", "")
	})
}
func (s *Service) DeleteProjectBinding(ctx context.Context, cmd domain.CommandContext, d domain.ProjectBindingDeletion) (domain.CommitResult, error) {
	// Approval is checked before CAS so malformed approvals always produce 403.
	if err := d.ValidateApproval(); err != nil {
		return domain.CommitResult{}, err
	}
	return s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		if err := authorize(r, cmd); err != nil {
			return err
		}
		if err := idleProject(r, d.ProjectID); err != nil {
			return err
		}
		if err := r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessDeleteProjectBinding, ProjectBindingDeletion: &d}); err != nil {
			return err
		}
		return bindingChange(r, cmd, d.ProjectID, d.ExpectedVersion, "delete_project_binding", d.Reason)
	})
}
func bindingChange(r store.TxRepository, cmd domain.CommandContext, id domain.ProjectID, version int64, action, reason string) error {
	cid, err := newID("CH-")
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	c := domain.Change{ID: domain.ChangeID(cid), PrincipalID: cmd.PrincipalID, Action: action, EntityType: domain.DocTypeProject, EntityID: string(id), Reason: reason, RequestSHA256: cmd.RequestSHA256, CreatedAt: now}
	if err = r.AppendChange(c); err != nil {
		return err
	}
	return r.AppendOutbox(domain.OutboxEvent{CauseID: cid + "/sse_broadcast/" + string(id), Topic: domain.OutboxTopicSSEBroadcast, EventType: "project.binding.updated", AggregateType: "project_binding", AggregateID: string(id), Payload: domain.OutboxPayload{ChangeID: c.ID, Revision: version}, CreatedAt: now})
}
