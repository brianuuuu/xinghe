package docflow

import (
	"context"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/member"
	"github.com/brianuuuu/xinghe/internal/store"
)

// MemberPatch keeps the HTTP boundary dependent on the command service only.
type MemberPatch = member.MemberPatch

func (s *Service) CreateMember(ctx context.Context, cmd domain.CommandContext, m domain.Member) (domain.CommitResult, error) {
	return s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		if e := authorize(r, cmd); e != nil {
			return e
		}
		if e := member.ValidateNewMember(m); e != nil {
			return e
		}
		id, e := newID("M-")
		if e != nil {
			return e
		}
		m.ID = domain.MemberID(id)
		m.Version = 1
		return saveMember(r, cmd, m)
	})
}
func (s *Service) GetMember(ctx context.Context, id domain.MemberID) (m domain.Member, err error) {
	if id == "" {
		return m, invalid("member ID required")
	}
	err = s.transactions.View(ctx, func(r store.ReadRepository) error {
		a, e := r.Authority(domain.AuthorityQuery{MemberID: id})
		if e == nil {
			m = *a.Member
		}
		return e
	})
	return
}
func (s *Service) ListMembers(ctx context.Context, q domain.ListQuery) (domain.Page, error) {
	if q.Limit == 0 {
		q.Limit = 100
	}
	q.Kind = domain.ListMembers
	return s.List(ctx, q)
}
func (s *Service) UpdateMember(ctx context.Context, cmd domain.CommandContext, id domain.MemberID, p member.MemberPatch, version int64) (domain.CommitResult, error) {
	if version < 1 {
		return domain.CommitResult{}, &domain.AppError{Code: domain.ErrPreconditionRequired, Message: "expected_version required"}
	}
	cmd.ExpectedVersions = append(append([]domain.VersionExpectation(nil), cmd.ExpectedVersions...), domain.VersionExpectation{Target: domain.VersionMember, DocID: string(id), Version: version})
	return s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		if e := authorize(r, cmd); e != nil {
			return e
		}
		a, e := r.Authority(domain.AuthorityQuery{MemberID: id})
		if e != nil {
			return e
		}
		m, e := member.ApplyMemberPatch(*a.Member, p)
		if e != nil {
			return e
		}
		return saveMember(r, cmd, m)
	})
}
func saveMember(r store.TxRepository, cmd domain.CommandContext, m domain.Member) error {
	m.CLIConfig.Harness = m.Harness
	m.CLIConfig.Model = m.Model
	id, e := newID("CH-")
	if e != nil {
		return e
	}
	now := time.Now().UTC()
	if e = r.AppendChange(domain.Change{ID: domain.ChangeID(id), PrincipalID: cmd.PrincipalID, Action: "member.updated", EntityID: string(m.ID), RequestSHA256: cmd.RequestSHA256, CreatedAt: now}); e != nil {
		return e
	}
	if e = r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateMember, Member: &m}); e != nil {
		return e
	}
	return r.AppendOutbox(domain.OutboxEvent{CauseID: id + "/sse_broadcast/" + string(m.ID), Topic: domain.OutboxTopicSSEBroadcast, EventType: "member.updated", AggregateType: "member", AggregateID: string(m.ID), Payload: domain.OutboxPayload{ChangeID: domain.ChangeID(id), Revision: m.Version}, CreatedAt: now})
}
