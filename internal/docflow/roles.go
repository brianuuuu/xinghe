package docflow

import (
	"context"
	"strings"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

func (s *Service) ListRoles(ctx context.Context, q domain.ListQuery) (domain.Page, error) {
	q.Kind = domain.ListRoles
	if q.Limit == 0 {
		q.Limit = 50
	}
	return s.List(ctx, q)
}
func readRole(r store.ReadRepository, id string) (d domain.RoleDocument, err error) {
	if id == "" {
		return d, invalid("document ID required")
	}
	p, err := r.List(domain.ListQuery{Kind: domain.ListRoles, EntityID: id, Limit: 1})
	if err != nil {
		return d, err
	}
	if len(p.Roles) != 1 {
		return d, &domain.AppError{Code: domain.ErrNotFound, Message: "document not found"}
	}
	v, err := readContent(r, p.Roles[0].CurrentRevisionID)
	if err != nil {
		return d, err
	}
	if v.Structured.Role == nil {
		return d, invalid("document content missing")
	}
	return *v.Structured.Role, nil
}
func (s *Service) GetRole(ctx context.Context, id string) (d domain.RoleDocument, err error) {
	err = s.transactions.View(ctx, func(r store.ReadRepository) error { var e error; d, e = readRole(r, id); return e })
	return
}
func (s *Service) CreateRole(ctx context.Context, cmd domain.CommandContext, d domain.RoleDocument) (domain.CommitResult, error) {
	return s.saveRole(ctx, cmd, d, 0, true)
}
func (s *Service) UpdateRole(ctx context.Context, cmd domain.CommandContext, d domain.RoleDocument, version int64) (domain.CommitResult, error) {
	return s.saveRole(ctx, cmd, d, version, false)
}
func (s *Service) saveRole(ctx context.Context, cmd domain.CommandContext, d domain.RoleDocument, version int64, create bool) (domain.CommitResult, error) {
	if strings.TrimSpace(d.Name) == "" {
		return domain.CommitResult{}, invalid("name required")
	}
	var err error
	if !create {
		cmd, err = expected(cmd, domain.DocTypeRole, string(d.ID), version)
		if err != nil {
			return domain.CommitResult{}, err
		}
	}
	return s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		if err := authorize(r, cmd); err != nil {
			return err
		}
		var parent domain.RevisionID
		if create {
			id, e := newID("R-")
			if e != nil {
				return e
			}
			d.ID = domain.RoleID(id)
			d.CurrentRevision = 1
			d.Archived = false
		} else {
			old, e := readRole(r, string(d.ID))
			if e != nil {
				return e
			}
			parent = old.CurrentRevisionID
			d.CurrentRevision = old.CurrentRevision + 1
		}
		return publishDocument(r, cmd, domain.DocTypeRole, string(d.ID), d.CurrentRevision, parent, "", func(rid domain.RevisionID, _ time.Time) domain.RevisionContent {
			d.CurrentRevisionID = rid
			return domain.RevisionContent{Role: &d}
		}, func() domain.BusinessMutation {
			return domain.BusinessMutation{Kind: domain.BusinessMutateRole, Role: &d}
		})
	})
}
