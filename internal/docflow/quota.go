package docflow

import (
	"context"
	"strings"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/member"
	"github.com/brianuuuu/xinghe/internal/store"
)

type QuotaPoolPatch = member.QuotaPoolPatch
type CalibrationInput = member.CalibrationInput

type QuotaPoolDetail struct {
	Pool             domain.QuotaPool
	UsageRecords     []domain.UsageRecord
	ReservedEstimate float64
	ObservedAt       *time.Time
	NextCursor       string
	ReadAtSeq        int64
}

func (s *Service) ListQuotaPools(ctx context.Context, q domain.ListQuery) (page domain.Page, err error) {
	q.Kind = domain.ListQuotaPools
	err = s.transactions.View(ctx, func(r store.ReadRepository) error {
		page, err = r.List(q)
		return err
	})
	return
}

func (s *Service) GetQuotaPool(ctx context.Context, id domain.QuotaPoolID, queries ...domain.ListQuery) (detail QuotaPoolDetail, err error) {
	q := domain.ListQuery{Limit: 50}
	if len(queries) > 0 {
		q = queries[0]
	}
	err = s.transactions.View(ctx, func(r store.ReadRepository) error {
		detail, err = ReadQuotaPool(r, id, q)
		return err
	})
	return
}

func ReadQuotaPool(r store.ReadRepository, id domain.QuotaPoolID, q domain.ListQuery) (detail QuotaPoolDetail, err error) {
	detail.Pool, err = r.QuotaPool(id)
	if err != nil {
		return
	}
	detail.ReservedEstimate, err = r.ReservedQuota(id)
	if err != nil {
		return
	}
	q.Kind, q.PoolID = domain.ListUsageRecords, id
	page, err := r.List(q)
	if err != nil {
		return detail, err
	}
	detail.UsageRecords, detail.NextCursor, detail.ReadAtSeq = page.UsageRecords, page.NextCursor, page.ReadAtSeq
	if detail.UsageRecords == nil {
		detail.UsageRecords = []domain.UsageRecord{}
	}
	detail.ObservedAt = detail.Pool.CalibratedAt
	latest, err := r.List(domain.ListQuery{Kind: domain.ListUsageRecords, PoolID: id, Limit: 1, Latest: true})
	if err != nil {
		return detail, err
	}
	if len(latest.UsageRecords) > 0 {
		createdAt := latest.UsageRecords[0].CreatedAt
		if detail.ObservedAt == nil || createdAt.After(*detail.ObservedAt) {
			detail.ObservedAt = &createdAt
		}
	}
	return detail, nil
}

func (s *Service) CreateQuotaPool(ctx context.Context, cmd domain.CommandContext, pool domain.QuotaPool) (domain.CommitResult, error) {
	if err := adminWrite(cmd); err != nil {
		return domain.CommitResult{}, err
	}
	if pool.Measurement == "" {
		pool.Measurement = domain.QuotaMeasurementUnknown
	}
	if err := member.ValidateNewQuotaPool(pool); err != nil {
		return domain.CommitResult{}, err
	}
	return s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		if err := authorize(r, cmd); err != nil {
			return err
		}
		id, err := newID("POOL-")
		if err != nil {
			return err
		}
		pool.ID, pool.Version, pool.CalibratedAt = domain.QuotaPoolID(id), 1, nil
		return saveQuotaChange(r, cmd, pool, nil, "create_quota_pool", time.Now().UTC())
	})
}

func (s *Service) UpdateQuotaPool(ctx context.Context, cmd domain.CommandContext, id domain.QuotaPoolID, expectedVersion int64, patch QuotaPoolPatch) (domain.CommitResult, error) {
	return s.changeQuotaPool(ctx, cmd, id, expectedVersion, "update_quota_pool", func(p domain.QuotaPool, _ time.Time) (domain.QuotaPool, *domain.UsageRecord, error) {
		updated, err := member.ApplyQuotaPoolPatch(p, patch)
		return updated, nil, err
	})
}

func (s *Service) CalibrateQuotaPool(ctx context.Context, cmd domain.CommandContext, id domain.QuotaPoolID, expectedVersion int64, req CalibrationInput) (domain.CommitResult, error) {
	if err := adminWrite(cmd); err != nil {
		return domain.CommitResult{}, err
	}
	if err := s.verifyActionRefs(ctx, req.Evidence); err != nil {
		return domain.CommitResult{}, err
	}
	return s.changeQuotaPool(ctx, cmd, id, expectedVersion, "calibrate_quota_pool", func(p domain.QuotaPool, now time.Time) (domain.QuotaPool, *domain.UsageRecord, error) {
		updated, usage, err := member.BuildCalibration(p, req, now)
		return updated, &usage, err
	})
}

func (s *Service) changeQuotaPool(ctx context.Context, cmd domain.CommandContext, id domain.QuotaPoolID, version int64, action string, update func(domain.QuotaPool, time.Time) (domain.QuotaPool, *domain.UsageRecord, error)) (domain.CommitResult, error) {
	if err := adminWrite(cmd); err != nil {
		return domain.CommitResult{}, err
	}
	if version < 1 {
		return domain.CommitResult{}, deliveryError(domain.ErrPreconditionRequired, "expected quota version required")
	}
	return s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		if err := authorize(r, cmd); err != nil {
			return err
		}
		pool, err := r.QuotaPool(id)
		if err != nil {
			return err
		}
		if pool.Version != version {
			return deliveryError(domain.ErrVersionConflict, "quota pool version changed")
		}
		now := time.Now().UTC()
		updated, usage, err := update(pool, now)
		if err != nil {
			return err
		}
		return saveQuotaChange(r, cmd, updated, usage, action, now)
	})
}

func (s *Service) RecordRunUsage(ctx context.Context, usage domain.UsageRecord) error {
	if strings.TrimSpace(usage.CauseID) == "" || usage.RunID == "" {
		return invalid("run and usage cause required")
	}
	cmd := domain.CommandContext{PrincipalID: "runtime"}
	_, err := s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		prior, err := r.UsageByCause(usage.CauseID)
		if err != nil || prior != nil {
			return err
		}
		run, err := r.Run(usage.RunID)
		if err != nil {
			return err
		}
		poolID := run.QuotaPoolID
		if run.QuotaEstimate == nil {
			a, err := r.Authority(domain.AuthorityQuery{MemberID: run.MemberID})
			if err != nil {
				return err
			}
			poolID = a.Member.QuotaPoolID
		}
		if poolID == "" || (usage.PoolID != "" && usage.PoolID != poolID) || (usage.MemberID != "" && usage.MemberID != run.MemberID) {
			return invalid("usage does not belong to the authorized pool and member")
		}
		pool, err := r.QuotaPool(poolID)
		if err != nil {
			return err
		}
		usage.PoolID, usage.MemberID = poolID, run.MemberID
		pool, err = member.ApplyUsageRecord(pool, usage)
		if err != nil {
			return err
		}
		return saveQuotaChange(r, cmd, pool, &usage, "record_run_usage", time.Now().UTC())
	})
	return err
}

func saveQuotaChange(r store.TxRepository, cmd domain.CommandContext, pool domain.QuotaPool, usage *domain.UsageRecord, action string, now time.Time) error {
	cid, err := controlChange(r, cmd, "quota_pool", string(pool.ID), action, "", now)
	if err != nil {
		return err
	}
	var usageID string
	if usage != nil {
		usageID = "USE-" + string(cid)
		usage.ID, usage.CreatedAt = usageID, now
		if usage.CauseID == "" {
			usage.CauseID = string(cid)
		}
		if err = r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateUsageRecord, UsageRecord: usage}); err != nil {
			return err
		}
	}
	if err = r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateQuotaPool, QuotaPool: &pool}); err != nil {
		return err
	}
	r.SetQuotaPoolResult(pool, usageID)
	return controlEvent(r, cid, domain.OutboxTopicSSEBroadcast, "quota.updated", "quota_pool", string(pool.ID), domain.OutboxPayload{Revision: pool.Version}, now)
}

func reserveQuota(r store.ReadRepository, pool *domain.QuotaPool, estimate *float64, ack bool) (domain.QuotaPoolID, *float64, error) {
	amount := member.DefaultRunEstimate
	if estimate != nil {
		amount = *estimate
	}
	if !member.ValidQuotaValue(amount) {
		return "", nil, invalid("invalid run quota estimate")
	}
	if pool == nil {
		return "", &amount, nil
	}
	reserved, err := r.ReservedQuota(pool.ID)
	if err != nil {
		return "", nil, err
	}
	if err = member.CheckPoolEligibility(*pool, reserved, amount, ack); err != nil {
		return "", nil, err
	}
	return pool.ID, &amount, nil
}
