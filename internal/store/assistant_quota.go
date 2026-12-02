package store

import "github.com/brianuuuu/xinghe/internal/domain"

func (r *readRepository) RuntimeAuditExists(id domain.AuditID) (bool, error) {
	var exists bool
	err := r.q.QueryRowContext(r.ctx, "SELECT EXISTS(SELECT 1 FROM runtime_audit WHERE id=?)", id).Scan(&exists)
	return exists, readError(err)
}

func (r *readRepository) QuotaPool(id domain.QuotaPoolID) (v domain.QuotaPool, err error) {
	err = r.load(quotaPoolRecord(&v), id)
	return
}

func (r *readRepository) ReservedQuota(id domain.QuotaPoolID) (float64, error) {
	var reserved float64
	// Runs authorized before migration 2 inherit their member's pool and default estimate.
	err := r.q.QueryRowContext(r.ctx, `SELECT coalesce(sum(coalesce(r.quota_estimate,1)),0)
        FROM runs r JOIN members m ON m.id=r.member_id
        WHERE r.state IN ('queued','starting','running')
          AND coalesce(r.quota_pool_id,CASE WHEN r.quota_estimate IS NULL THEN m.quota_pool_id END)=?`, id).Scan(&reserved)
	return reserved, readError(err)
}

func (r *readRepository) UsageByCause(cause string) (*domain.UsageRecord, error) {
	var usage domain.UsageRecord
	if err := r.q.QueryRowContext(r.ctx, "SELECT "+usageRecordRecord(&usage).names()+" FROM usage_records WHERE cause_id=?", cause).Scan(usageRecordRecord(&usage).destinations()...); err != nil {
		return nil, optionalRecord(readError(err))
	}
	return &usage, nil
}

func decisionProjectCondition() string {
	return "(task_id IN (SELECT id FROM tasks WHERE project_id=?) OR (task_id IS NULL AND coalesce(json_extract(payload_json,'$.Payload.project_id'),json_extract(payload_json,'$.Payload.spec.project_id'),json_extract(payload_json,'$.PartialFields.project_id'),'P-inbox')=?))"
}

func (r *readRepository) CountDecisions(project domain.ProjectID, task domain.TaskID, status domain.AssistantDraftStatus) (int, error) {
	query := "SELECT count(*) FROM assistant_action_drafts WHERE 1=1"
	var args []any
	if project != "" {
		query += " AND " + decisionProjectCondition()
		args = append(args, project, project)
	}
	if task != "" {
		query += " AND task_id=?"
		args = append(args, task)
	}
	if status != "" {
		query += " AND status=?"
		args = append(args, status)
	}
	var count int
	err := r.q.QueryRowContext(r.ctx, query, args...).Scan(&count)
	return count, readError(err)
}

func (r *repository) checkDraftFence(f domain.Fence, generation int64) error {
	if f.PolicyVersion <= 0 {
		return problem(domain.ErrInvalidRequest, "assistant policy version required")
	}
	run, err := r.Run(f.RunID)
	if err != nil {
		if optionalRecord(err) != nil {
			return err
		}
		return problem(domain.ErrLeaseLost, "assistant run is unavailable")
	}
	if run.Purpose != domain.RunPurposeDraft ||
		run.AuthorizationChangeID != f.AuthorizationChangeID || run.ServiceGeneration != generation ||
		f.MemberID == "" || run.MemberID != f.MemberID || run.TaskID != f.TaskID {
		return problem(domain.ErrLeaseLost, "assistant authorization changed")
	}
	a, err := r.Authority(domain.AuthorityQuery{MemberID: run.MemberID})
	if err != nil {
		if optionalRecord(err) == nil {
			return problem(domain.ErrLeaseLost, "assistant member is unavailable")
		}
		return err
	}
	policy := a.AssistantPolicy
	if policy.Version != f.PolicyVersion {
		return problem(domain.ErrVersionConflict, "assistant policy version changed")
	}
	if run.PolicyVersion != f.PolicyVersion || run.State.IsTerminal() || run.State == domain.RunUnknown ||
		run.State == domain.RunStopping || run.StopRequestedAt != nil || policy.MemberID != f.MemberID ||
		policy.AppointmentRevisionID != run.AppointmentRevisionID || !a.Member.Enabled || !a.Member.CanBeAssistant {
		return problem(domain.ErrLeaseLost, "assistant policy or member changed")
	}
	rev, err := r.Revision(run.AppointmentRevisionID)
	if err != nil {
		if optionalRecord(err) == nil {
			return problem(domain.ErrLeaseLost, "assistant appointment is unavailable")
		}
		return err
	}
	if rev.DocType != domain.DocTypeAppointment || rev.Structured.Appointment == nil || rev.Structured.Appointment.MemberID != run.MemberID {
		return problem(domain.ErrLeaseLost, "assistant appointment changed")
	}
	var appointment domain.Appointment
	if err = r.load(appointmentRecord(&appointment), rev.DocID); err != nil {
		if optionalRecord(err) == nil {
			return problem(domain.ErrLeaseLost, "assistant appointment is unavailable")
		}
		return err
	}
	if appointment.RevokedAt != nil || appointment.MemberID != run.MemberID || appointment.CurrentRevisionID != run.AppointmentRevisionID {
		return problem(domain.ErrLeaseLost, "assistant appointment changed")
	}
	return nil
}

func (r *repository) SetDecisionResult(d domain.AssistantDraft, conflict domain.ErrorCode) {
	r.result.Decision, r.result.DecisionConflict = &d, conflict
}

func (r *repository) SetAssistantPolicyResult(p domain.AssistantPolicy, stale int) {
	r.result.AssistantPolicy, r.result.StaleDecisions = &p, stale
}

func (r *repository) SetQuotaPoolResult(p domain.QuotaPool, usageID string) {
	r.result.QuotaPool, r.result.UsageRecordID = &p, usageID
}
