package docflow

import (
	"context"
	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
	"time"
)

func (s *Service) ProbeMember(ctx context.Context, cmd domain.CommandContext, id domain.MemberID, version int64, probe func(context.Context, domain.Harness, domain.CLIConfig) (domain.CLICapabilities, error)) (domain.CommitResult, error) {
	if version < 1 {
		return domain.CommitResult{}, &domain.AppError{Code: domain.ErrPreconditionRequired}
	}
	if cached, ok := s.transactions.(interface {
		ReadCommandResult(context.Context, domain.CommandContext) (domain.CommitResult, bool, error)
	}); ok {
		v, found, e := cached.ReadCommandResult(ctx, cmd)
		if e != nil || found {
			return v, e
		}
	}
	m, e := s.GetMember(ctx, id)
	if e != nil {
		return domain.CommitResult{}, e
	}
	if m.Version != version {
		return domain.CommitResult{}, &domain.AppError{Code: domain.ErrVersionConflict}
	}
	caps, e := probe(ctx, m.Harness, m.CLIConfig)
	if e != nil {
		return domain.CommitResult{}, e
	}
	cmd.ExpectedVersions = append(cmd.ExpectedVersions, domain.VersionExpectation{Target: domain.VersionMember, DocID: string(id), Version: version})
	return s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		if e := authorize(r, cmd); e != nil {
			return e
		}
		aid, e := newID("PROBE-")
		if e != nil {
			return e
		}
		return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRuntimeAudit, RuntimeAudit: &domain.RuntimeAudit{ID: domain.AuditID(aid), PrincipalID: cmd.PrincipalID, SubjectID: string(id), Action: "member_probe", Details: domain.RuntimeAuditDetails{Probe: &caps}, CreatedAt: time.Now().UTC()}})
	})
}
