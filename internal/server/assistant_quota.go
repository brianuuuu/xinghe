package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"time"

	"github.com/brianuuuu/xinghe/internal/docflow"
	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

func strictCommand(w http.ResponseWriter, r *http.Request, session store.AdminSession, dst any) (domain.CommandContext, error) {
	var raw json.RawMessage
	if err := decode(w, r, &raw); err != nil {
		return domain.CommandContext{}, err
	}
	if len(bytes.TrimSpace(raw)) == 0 || bytes.TrimSpace(raw)[0] != '{' || domain.DecodeStrictJSON(raw, dst) != nil {
		return domain.CommandContext{}, failure(domain.ErrInvalidRequest)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var canonical map[string]any
	if err := dec.Decode(&canonical); err != nil {
		return domain.CommandContext{}, failure(domain.ErrInvalidRequest)
	}
	return command(r, session, canonical), nil
}

func policyDTO(p domain.AssistantPolicy) map[string]any {
	m := wire(p).(map[string]any)
	if p.MemberID == "" {
		m["member_id"], m["appointment_revision_id"] = nil, nil
	}
	return m
}

func decisionDTO(d domain.AssistantDraft) map[string]any {
	m := wire(d).(map[string]any)
	m["decision_id"] = d.ID
	if d.Answers != nil {
		m["answers"] = d.Answers
	}
	return m
}

func quotaPoolDTO(p domain.QuotaPool) map[string]any {
	m := wire(p).(map[string]any)
	m["quota_pool_id"] = p.ID
	return m
}

func (s *Server) assistantQuotaRoute(w http.ResponseWriter, r *http.Request, a store.AdminSession, p []string) bool {
	switch p[0] {
	case "assistant":
		if len(p) != 2 || p[1] != "policy" {
			return false
		}
		if r.Method == http.MethodGet {
			err := s.view(r, func(repo store.ReadRepository) error {
				state, err := repo.Authority(domain.AuthorityQuery{})
				if err == nil {
					s.respond(w, r, http.StatusOK, policyDTO(state.AssistantPolicy), nil)
				}
				return err
			})
			if err != nil {
				s.respond(w, r, 0, nil, err)
			}
			return true
		}
		if r.Method != http.MethodPut {
			return false
		}
		var req docflow.UpdateAssistantPolicyRequest
		cmd, err := strictCommand(w, r, a, &req)
		if err != nil {
			s.respond(w, r, 0, nil, err)
			return true
		}
		result, err := s.cfg.Flow.UpdateAssistantPolicy(r.Context(), cmd, req)
		var data map[string]any
		if err == nil {
			data = policyDTO(*result.AssistantPolicy)
			data["stale_decisions"], data["change_id"] = result.StaleDecisions, result.ChangeID
		}
		s.respond(w, r, http.StatusOK, data, err)
		return true
	case "decisions":
		return s.decisionRoute(w, r, a, p)
	case "quota-pools":
		return s.quotaPoolRoute(w, r, a, p)
	}
	return false
}

func (s *Server) decisionRoute(w http.ResponseWriter, r *http.Request, a store.AdminSession, p []string) bool {
	ctx := r.Context()
	var result domain.CommitResult
	var err error
	status := http.StatusOK
	switch {
	case len(p) == 1 && r.Method == http.MethodGet:
		s.listRoute(w, r, domain.ListQuery{Kind: domain.ListDecisions})
		return true
	case len(p) == 1 && r.Method == http.MethodPost:
		var req docflow.CreateDecisionRequest
		cmd, e := strictCommand(w, r, a, &req)
		if e != nil {
			s.respond(w, r, 0, nil, e)
			return true
		}
		result, err = s.cfg.Flow.CreateDecision(ctx, cmd, req)
		status = http.StatusCreated
	case len(p) == 2 && p[1] != "" && r.Method == http.MethodGet:
		var d domain.AssistantDraft
		err := s.view(r, func(repo store.ReadRepository) error {
			state, err := repo.Authority(domain.AuthorityQuery{DecisionID: domain.DecisionID(p[1])})
			if err == nil {
				d = *state.Decision
			}
			return err
		})
		s.respond(w, r, http.StatusOK, decisionDTO(d), err)
		return true
	case len(p) == 2 && p[1] != "" && r.Method == http.MethodPatch:
		var req docflow.UpdateDecisionRequest
		cmd, e := strictCommand(w, r, a, &req)
		if e != nil {
			s.respond(w, r, 0, nil, e)
			return true
		}
		result, err = s.cfg.Flow.UpdateDecision(ctx, cmd, domain.DecisionID(p[1]), req)
	case len(p) == 3 && p[1] != "" && p[2] == "confirm" && r.Method == http.MethodPost:
		var req struct {
			docflow.ConfirmDecisionRequest
			Confirmation *struct{ Confirmed bool }
		}
		cmd, e := strictCommand(w, r, a, &req)
		if e != nil {
			s.respond(w, r, 0, nil, e)
			return true
		}
		if req.Confirmation != nil {
			req.Confirmed = req.Confirmation.Confirmed
		}
		result, err = s.cfg.Flow.ConfirmDecision(ctx, cmd, domain.DecisionID(p[1]), req.ConfirmDecisionRequest)
	case len(p) == 3 && p[1] != "" && p[2] == "reject" && r.Method == http.MethodPost:
		var req struct {
			ExpectedVersion int64
			Reason          string
		}
		cmd, e := strictCommand(w, r, a, &req)
		if e != nil {
			s.respond(w, r, 0, nil, e)
			return true
		}
		result, err = s.cfg.Flow.RejectDecision(ctx, cmd, domain.DecisionID(p[1]), req.ExpectedVersion, req.Reason)
	default:
		return false
	}
	data := map[string]any{"change_id": result.ChangeID}
	if result.Decision != nil {
		data = decisionDTO(*result.Decision)
		data["change_id"] = result.ChangeID
		if result.RunID != "" {
			data["run_id"] = result.RunID
		}
		if len(result.DraftIDs) != 0 {
			data["draft_ids"] = result.DraftIDs
		}
	} else if result.RunID != "" {
		data["draft_run_id"] = result.RunID
	}
	if err == nil && len(result.RevisionIDs) > 0 {
		entity := ""
		if result.Decision != nil && result.Decision.Action != "create_task" {
			entity = string(result.Decision.TaskID)
		}
		rev, e := s.commitRevision(r, result, entity)
		if e != nil {
			err = e
		} else {
			data["task_id"], data["revision_id"], data["current_revision"], data["spec_revision"] = rev.DocID, rev.ID, rev.RevNum, rev.SpecRevision
		}
	}
	s.respond(w, r, status, data, err)
	return true
}

func (s *Server) quotaPoolRoute(w http.ResponseWriter, r *http.Request, a store.AdminSession, p []string) bool {
	ctx := r.Context()
	var result domain.CommitResult
	var err error
	status := http.StatusOK
	switch {
	case len(p) == 1 && r.Method == http.MethodGet:
		s.listRoute(w, r, domain.ListQuery{Kind: domain.ListQuotaPools})
		return true
	case len(p) == 1 && r.Method == http.MethodPost:
		var req struct {
			Name, Provider, Unit  string
			Kind                  domain.QuotaPoolKind
			LimitValue, UsedValue *float64
			Measurement           domain.QuotaMeasurement
			WindowStart, ResetAt  *time.Time
		}
		cmd, e := strictCommand(w, r, a, &req)
		if e != nil {
			s.respond(w, r, 0, nil, e)
			return true
		}
		result, err = s.cfg.Flow.CreateQuotaPool(ctx, cmd, domain.QuotaPool{Name: req.Name, Provider: req.Provider, Unit: req.Unit, Kind: req.Kind,
			LimitValue: req.LimitValue, UsedValue: req.UsedValue, Measurement: req.Measurement, WindowStart: req.WindowStart, ResetAt: req.ResetAt})
		status = http.StatusCreated
	case len(p) == 2 && p[1] != "" && r.Method == http.MethodGet:
		q, scope, e := listQuery(r, domain.ListQuery{Kind: domain.ListUsageRecords})
		if e != nil {
			s.respond(w, r, 0, nil, e)
			return true
		}
		var detail docflow.QuotaPoolDetail
		err := s.view(r, func(repo store.ReadRepository) error {
			var e error
			detail, e = docflow.ReadQuotaPool(repo, domain.QuotaPoolID(p[1]), q)
			return e
		})
		data := wire(detail).(map[string]any)
		data["pool"] = quotaPoolDTO(detail.Pool)
		data["next_cursor"] = encodedCursor(scope, detail.NextCursor)
		s.respond(w, r, http.StatusOK, data, err)
		return true
	case len(p) == 2 && p[1] != "" && r.Method == http.MethodPatch:
		var req struct {
			docflow.QuotaPoolPatch
			ExpectedVersion int64
		}
		cmd, e := strictCommand(w, r, a, &req)
		if e != nil {
			s.respond(w, r, 0, nil, e)
			return true
		}
		result, err = s.cfg.Flow.UpdateQuotaPool(ctx, cmd, domain.QuotaPoolID(p[1]), req.ExpectedVersion, req.QuotaPoolPatch)
	case len(p) == 3 && p[1] != "" && p[2] == "calibrate" && r.Method == http.MethodPost:
		var req struct {
			ExpectedVersion int64
			UsedValue       json.RawMessage
			Unit            string
			ResetAt         *time.Time
			Evidence        []domain.FixedRef
		}
		cmd, e := strictCommand(w, r, a, &req)
		if e != nil {
			s.respond(w, r, 0, nil, e)
			return true
		}
		var used *float64
		if len(req.UsedValue) == 0 || json.Unmarshal(req.UsedValue, &used) != nil {
			s.respond(w, r, 0, nil, failure(domain.ErrInvalidRequest))
			return true
		}
		result, err = s.cfg.Flow.CalibrateQuotaPool(ctx, cmd, domain.QuotaPoolID(p[1]), req.ExpectedVersion,
			docflow.CalibrationInput{UsedValue: used, Unit: req.Unit, ResetAt: req.ResetAt, Evidence: req.Evidence})
	default:
		return false
	}
	var data map[string]any
	if err == nil {
		data = quotaPoolDTO(*result.QuotaPool)
		data["change_id"] = result.ChangeID
		if result.UsageRecordID != "" {
			data["usage_record_id"] = result.UsageRecordID
		}
	}
	s.respond(w, r, status, data, err)
	return true
}
