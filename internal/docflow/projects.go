package docflow

import (
	"context"
	"strings"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

type CreateProjectRequest struct {
	Document     domain.ProjectDocument
	LocalWorkdir string
	ExcludeRules []string
}

func (s *Service) CreateProject(ctx context.Context, cmd domain.CommandContext, req CreateProjectRequest) (domain.CommitResult, error) {
	d := req.Document
	if err := s.verifyObjects(ctx, d.SharedDocs, nil); err != nil {
		return domain.CommitResult{}, err
	}
	if strings.TrimSpace(d.Name) == "" {
		return domain.CommitResult{}, invalid("project name required")
	}
	var canonical string
	var err error
	if req.LocalWorkdir != "" {
		canonical, err = store.ResolveProjectWorkdir(req.LocalWorkdir, s.dataDir)
		if err != nil {
			return domain.CommitResult{}, err
		}
	}
	return s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		if err := authorize(r, cmd); err != nil {
			return err
		}
		id, err := newID("P-")
		if err != nil {
			return err
		}
		d.ID = domain.ProjectID(id)
		d.Archived = false
		d.IsInbox = false
		d.CurrentRevision = 1
		if err = validateFixedRefs(r, d.SharedDocs); err != nil {
			return err
		}
		err = publishDocument(r, cmd, domain.DocTypeProject, id, 1, "", "", func(rid domain.RevisionID, now time.Time) domain.RevisionContent {
			d.CurrentRevisionID = rid
			d.CreatedAt = now
			d.UpdatedAt = now
			return domain.RevisionContent{Project: &d}
		}, func() domain.BusinessMutation {
			return domain.BusinessMutation{Kind: domain.BusinessMutateProject, Project: &d}
		})
		if err != nil {
			return err
		}
		if canonical != "" {
			return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateProjectBinding, ProjectBinding: &domain.ProjectBinding{ProjectID: d.ID, LocalWorkdir: req.LocalWorkdir, CanonicalWorkdir: canonical, ExcludeRules: req.ExcludeRules, Version: 1, UpdatedAt: d.UpdatedAt}})
		}
		return nil
	})
}
func validateFixedRefs(r store.ReadRepository, refs []domain.FixedRef) error {
	for _, ref := range refs {
		if err := validateRef(ref); err != nil {
			return err
		}
		if ref.RevisionID != "" {
			if _, err := readContent(r, ref.RevisionID); err != nil {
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
func (s *Service) GetProject(ctx context.Context, id domain.ProjectID) (d domain.ProjectDocument, err error) {
	err = s.transactions.View(ctx, func(r store.ReadRepository) error {
		p, e := projectHead(r, id)
		if e != nil {
			return e
		}
		v, e := readContent(r, p.CurrentRevisionID)
		if e != nil {
			return e
		}
		if v.Structured.Project == nil {
			return invalid("missing project content")
		}
		d = *v.Structured.Project
		return nil
	})
	return
}
func (s *Service) ListProjects(ctx context.Context, q domain.ListQuery) (domain.Page, error) {
	q.Kind = domain.ListProjects
	if q.Limit == 0 {
		q.Limit = 50
	}
	return s.List(ctx, q)
}
func (s *Service) UpdateProject(ctx context.Context, cmd domain.CommandContext, d domain.ProjectDocument, version int64) (domain.CommitResult, error) {
	if err := s.verifyObjects(ctx, d.SharedDocs, nil); err != nil {
		return domain.CommitResult{}, err
	}
	if strings.TrimSpace(d.Name) == "" {
		return domain.CommitResult{}, invalid("project name required")
	}
	var err error
	cmd, err = expected(cmd, domain.DocTypeProject, string(d.ID), version)
	if err != nil {
		return domain.CommitResult{}, err
	}
	return s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		if err := authorize(r, cmd); err != nil {
			return err
		}
		old, err := projectHead(r, d.ID)
		if err != nil {
			return err
		}
		if d.Archived && (old.IsInbox || d.ID == "P-inbox") {
			return &domain.AppError{Code: domain.ErrForbidden, Message: "inbox cannot be archived"}
		}
		if d.Archived {
			if err = idleProject(r, d.ID); err != nil {
				return err
			}
		}
		if err = validateFixedRefs(r, d.SharedDocs); err != nil {
			return err
		}
		d.IsInbox = old.IsInbox
		d.CreatedAt = old.CreatedAt
		d.CurrentRevision = old.CurrentRevision + 1
		return publishDocument(r, cmd, domain.DocTypeProject, string(d.ID), d.CurrentRevision, old.CurrentRevisionID, d.ArchiveReason, func(rid domain.RevisionID, now time.Time) domain.RevisionContent {
			d.CurrentRevisionID = rid
			d.UpdatedAt = now
			return domain.RevisionContent{Project: &d}
		}, func() domain.BusinessMutation {
			return domain.BusinessMutation{Kind: domain.BusinessMutateProject, Project: &d}
		})
	})
}
func (s *Service) ArchiveProject(ctx context.Context, cmd domain.CommandContext, id domain.ProjectID, version int64, reason string) (domain.CommitResult, error) {
	if id == "P-inbox" {
		return domain.CommitResult{}, &domain.AppError{Code: domain.ErrForbidden, Message: "inbox cannot be archived"}
	}
	d, err := s.GetProject(ctx, id)
	if err != nil {
		return domain.CommitResult{}, err
	}
	d.Archived = true
	d.ArchiveReason = reason
	return s.UpdateProject(ctx, cmd, d, version)
}
