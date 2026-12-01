package docflow

import (
	"context"
	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
	"strings"
	"time"
)

func (s *Service) StopRun(ctx context.Context, cmd domain.CommandContext, id domain.RunID, reason string) (domain.CommitResult, error) {
	if strings.TrimSpace(reason) == "" {
		return domain.CommitResult{}, invalid("reason required")
	}
	result, e := s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		if e := authorize(r, cmd); e != nil {
			return e
		}
		run, e := r.Run(id)
		if e != nil {
			return e
		}
		if run.State.IsTerminal() {
			return nil
		}
		if run.TaskID != "" {
			a, e := r.Authority(domain.AuthorityQuery{TaskID: run.TaskID})
			if e != nil {
				return e
			}
			if a.Lease != nil && a.Lease.RunID == id {
				l := *a.Lease
				l.Epoch++
				l.RunID = ""
				l.MemberID = ""
				l.ExpiresAt = nil
				if e = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateLease, Lease: &l}); e != nil {
					return e
				}
			}
		}
		now := time.Now().UTC()
		run.StopRequestedAt = &now
		switch run.State {
		case domain.RunQueued:
			run.State = domain.RunExited
			run.EndedAt = &now
		case domain.RunUnknown:
		default:
			run.State = domain.RunStopping
		}
		if e = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run}); e != nil {
			return e
		}
		aid, e := newID("AUD-")
		if e != nil {
			return e
		}
		return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRuntimeAudit, RuntimeAudit: &domain.RuntimeAudit{ID: domain.AuditID(aid), RunID: id, PrincipalID: cmd.PrincipalID, Action: "stop_requested", SubjectID: string(id), Details: domain.RuntimeAuditDetails{Message: reason}, CreatedAt: now}})
	})
	if e == nil && s.stopper != nil {
		_ = s.stopper.StopRun(ctx, id)
	}
	return result, e
}
