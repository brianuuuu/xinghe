package docflow

import (
	"context"
	"sort"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

func (s *Service) ListAppointments(ctx context.Context, q domain.ListQuery) (domain.Page, error) {
	q.Kind = domain.ListAppointments
	if q.Limit == 0 {
		q.Limit = 50
	}
	return s.List(ctx, q)
}
func readAppointment(r store.ReadRepository, id domain.AppointmentID) (domain.Appointment, error) {
	if id == "" {
		return domain.Appointment{}, invalid("appointment ID required")
	}
	a, err := r.Authority(domain.AuthorityQuery{AppointmentID: id})
	if err != nil {
		return domain.Appointment{}, err
	}
	v, err := readContent(r, a.Appointment.CurrentRevisionID)
	if err != nil {
		return domain.Appointment{}, err
	}
	if v.Structured.Appointment == nil {
		return domain.Appointment{}, invalid("appointment content missing")
	}
	return *v.Structured.Appointment, nil
}
func (s *Service) GetAppointment(ctx context.Context, id domain.AppointmentID) (d domain.Appointment, versions []domain.Revision, err error) {
	err = s.transactions.View(ctx, func(r store.ReadRepository) error {
		var e error
		d, e = readAppointment(r, id)
		if e != nil {
			return e
		}
		cursor := ""
		for {
			p, e := r.List(domain.ListQuery{Kind: domain.ListRevisions, DocType: domain.DocTypeAppointment, DocID: string(id), Limit: 200, Cursor: cursor})
			if e != nil {
				return e
			}
			versions = append(versions, p.Revisions...)
			if p.NextCursor == "" {
				break
			}
			cursor = p.NextCursor
		}
		return nil
	})
	sort.Slice(versions, func(i, j int) bool { return versions[i].RevNum < versions[j].RevNum })
	return
}
func (s *Service) CreateAppointment(ctx context.Context, cmd domain.CommandContext, d domain.Appointment) (domain.CommitResult, error) {
	return s.saveAppointment(ctx, cmd, d, 0, true)
}
func (s *Service) UpdateAppointment(ctx context.Context, cmd domain.CommandContext, d domain.Appointment, version int64) (domain.CommitResult, error) {
	return s.saveAppointment(ctx, cmd, d, version, false)
}
func (s *Service) saveAppointment(ctx context.Context, cmd domain.CommandContext, d domain.Appointment, version int64, create bool) (domain.CommitResult, error) {
	var err error
	if !create {
		cmd, err = expected(cmd, domain.DocTypeAppointment, string(d.ID), version)
		if err != nil {
			return domain.CommitResult{}, err
		}
	}
	return s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		if err := authorize(r, cmd); err != nil {
			return err
		}
		if d.MemberID == "" || d.RoleRevisionID == "" {
			return invalid("member and fixed role revision required")
		}
		if _, err := r.Authority(domain.AuthorityQuery{MemberID: d.MemberID}); err != nil {
			return err
		}
		role, err := readContent(r, d.RoleRevisionID)
		if err != nil {
			return err
		}
		if role.DocType != domain.DocTypeRole || role.Structured.Role == nil {
			return invalid("role revision type mismatch")
		}
		if d.RoleID != "" && string(d.RoleID) != role.DocID {
			return invalid("role revision identity mismatch")
		}
		d.RoleID = domain.RoleID(role.DocID)
		var parent domain.RevisionID
		if create {
			id, e := newID("A-")
			if e != nil {
				return e
			}
			d.ID = domain.AppointmentID(id)
			d.CurrentRevision = 1
			d.IssuedBy = cmd.PrincipalID
			d.RevokedAt = nil
		} else {
			old, e := readAppointment(r, d.ID)
			if e != nil {
				return e
			}
			if old.MemberID != d.MemberID || old.RoleID != d.RoleID {
				return invalid("appointment member and role are immutable")
			}
			if old.RevokedAt != nil {
				return &domain.AppError{Code: domain.ErrInvalidTransition, Message: "appointment revoked"}
			}
			d.IssuedBy = old.IssuedBy
			d.CurrentRevision = old.CurrentRevision + 1
			parent = old.CurrentRevisionID
		}
		return publishDocument(r, cmd, domain.DocTypeAppointment, string(d.ID), d.CurrentRevision, parent, "", func(rid domain.RevisionID, _ time.Time) domain.RevisionContent {
			d.CurrentRevisionID = rid
			return domain.RevisionContent{Appointment: &d}
		}, func() domain.BusinessMutation {
			return domain.BusinessMutation{Kind: domain.BusinessMutateAppointment, Appointment: &d}
		})
	})
}
