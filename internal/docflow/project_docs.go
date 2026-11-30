package docflow

import (
	"context"
	"strings"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

func (s *Service) ListProjectDocs(ctx context.Context, q domain.ListQuery) (domain.Page, error) {
	q.Kind = domain.ListProjectDocs
	if q.Limit == 0 {
		q.Limit = 50
	}
	return s.List(ctx, q)
}
func readProjectDoc(r store.ReadRepository, id string) (d domain.ProjectDocDocument, err error) {
	if id == "" {
		return d, invalid("document ID required")
	}
	p, err := r.List(domain.ListQuery{Kind: domain.ListProjectDocs, EntityID: id, Limit: 1})
	if err != nil {
		return d, err
	}
	if len(p.ProjectDocs) != 1 {
		return d, &domain.AppError{Code: domain.ErrNotFound, Message: "document not found"}
	}
	v, err := readContent(r, p.ProjectDocs[0].CurrentRevisionID)
	if err != nil {
		return d, err
	}
	if v.Structured.ProjectDoc == nil {
		return d, invalid("document content missing")
	}
	return *v.Structured.ProjectDoc, nil
}
func (s *Service) GetProjectDoc(ctx context.Context, id string) (d domain.ProjectDocDocument, err error) {
	err = s.transactions.View(ctx, func(r store.ReadRepository) error { var e error; d, e = readProjectDoc(r, id); return e })
	return
}
func (s *Service) AddProjectDoc(ctx context.Context, cmd domain.CommandContext, d domain.ProjectDocDocument) (domain.CommitResult, error) {
	return s.saveProjectDoc(ctx, cmd, d, 0, true)
}
func (s *Service) UpdateProjectDoc(ctx context.Context, cmd domain.CommandContext, d domain.ProjectDocDocument, version int64) (domain.CommitResult, error) {
	return s.saveProjectDoc(ctx, cmd, d, version, false)
}
func (s *Service) saveProjectDoc(ctx context.Context, cmd domain.CommandContext, d domain.ProjectDocDocument, version int64, create bool) (domain.CommitResult, error) {
	if err := s.verifyObjects(ctx, nil, d.ArtifactRefs); err != nil {
		return domain.CommitResult{}, err
	}
	if strings.TrimSpace(d.Name) == "" {
		return domain.CommitResult{}, invalid("name required")
	}
	var err error
	if !create {
		cmd, err = expected(cmd, domain.DocTypeProjectDoc, string(d.ID), version)
		if err != nil {
			return domain.CommitResult{}, err
		}
	}
	return s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		if err := authorize(r, cmd); err != nil {
			return err
		}
		if err := activeProject(r, d.ProjectID); err != nil {
			return err
		}
		var parent domain.RevisionID
		if create {
			id, e := newID("PD-")
			if e != nil {
				return e
			}
			d.ID = id
			d.CurrentRevision = 1
			d.Archived = false
		} else {
			old, e := readProjectDoc(r, string(d.ID))
			if e != nil {
				return e
			}
			if d.ProjectID != old.ProjectID {
				return invalid("project identity cannot change")
			}
			parent = old.CurrentRevisionID
			d.CurrentRevision = old.CurrentRevision + 1
		}
		return publishDocument(r, cmd, domain.DocTypeProjectDoc, string(d.ID), d.CurrentRevision, parent, "", func(rid domain.RevisionID, _ time.Time) domain.RevisionContent {
			d.CurrentRevisionID = rid
			return domain.RevisionContent{ProjectDoc: &d}
		}, func() domain.BusinessMutation {
			return domain.BusinessMutation{Kind: domain.BusinessMutateProjectDoc, ProjectDoc: &d}
		})
	})
}
func (s *Service) ArchiveProjectDoc(ctx context.Context, cmd domain.CommandContext, id string, version int64) (domain.CommitResult, error) {
	d, err := s.GetProjectDoc(ctx, id)
	if err != nil {
		return domain.CommitResult{}, err
	}
	d.Archived = true
	return s.UpdateProjectDoc(ctx, cmd, d, version)
}
