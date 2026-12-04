package docflow

import (
	"context"
	"fmt"
	"strings"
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
		if m.CLIConfig.IsOrchestrator {
			m.CanBeAssistant = true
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
		if e := saveMember(r, cmd, m); e != nil {
			return e
		}
		return syncMemberRoleAndOrchestrator(r, cmd, m, false)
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
		wasOrchestrator := a.Member.CLIConfig.IsOrchestrator
		m, e := member.ApplyMemberPatch(*a.Member, p)
		if e != nil {
			return e
		}
		if m.CLIConfig.IsOrchestrator {
			m.CanBeAssistant = true
		}
		if e := saveMember(r, cmd, m); e != nil {
			return e
		}
		return syncMemberRoleAndOrchestrator(r, cmd, m, wasOrchestrator)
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

func memberHasOpenRuns(r store.ReadRepository, memberID domain.MemberID) (bool, error) {
	page, err := r.List(domain.ListQuery{Kind: domain.ListRuns, MemberID: memberID, Limit: 200})
	if err != nil {
		return false, err
	}
	for _, run := range page.Runs {
		if !run.State.IsTerminal() {
			return true, nil
		}
	}
	return false, nil
}

func pickRoleForMember(r store.ReadRepository, m domain.Member) (domain.Role, error) {
	preferred := m.DefaultRoleID
	if preferred == "" {
		if m.CLIConfig.IsOrchestrator || m.CanBeAssistant {
			preferred = "assistant"
		} else {
			preferred = "implementer"
		}
	}
	page, err := r.List(domain.ListQuery{Kind: domain.ListRoles, Limit: 200})
	if err != nil {
		return domain.Role{}, err
	}
	var fallback *domain.Role
	for i := range page.Roles {
		role := page.Roles[i]
		if role.Archived {
			continue
		}
		if role.ID == preferred {
			return role, nil
		}
		if role.ID == "implementer" || fallback == nil {
			copyRole := role
			fallback = &copyRole
		}
	}
	if fallback != nil {
		return *fallback, nil
	}
	return domain.Role{}, invalid("no available role preset found")
}

// ensureMemberAppointment guarantees an active backing Appointment revision for m.
// Existing appointments are updated only when idle so in-flight runs keep their fixed fence.
func ensureMemberAppointment(r store.TxRepository, cmd domain.CommandContext, m domain.Member, syncPrompt bool) (domain.RevisionID, error) {
	page, err := r.List(domain.ListQuery{Kind: domain.ListAppointments, MemberID: m.ID, Limit: 50})
	if err != nil {
		return "", err
	}
	desiredResp := strings.TrimSpace(m.CLIConfig.RolePrompt)
	desiredTitle := strings.TrimSpace(m.CLIConfig.RoleTitle)
	var active *domain.Appointment
	for i := range page.Appointments {
		if page.Appointments[i].RevokedAt == nil {
			cp := page.Appointments[i]
			active = &cp
			break
		}
	}
	if active != nil {
		if !syncPrompt || desiredResp == "" {
			return active.CurrentRevisionID, nil
		}
		old, err := readAppointment(r, active.ID)
		if err != nil {
			return "", err
		}
		if old.Responsibilities == desiredResp && (desiredTitle == "" || old.Methods == desiredTitle) {
			return active.CurrentRevisionID, nil
		}
		busy, err := memberHasOpenRuns(r, m.ID)
		if err != nil {
			return "", err
		}
		if busy {
			return active.CurrentRevisionID, nil
		}
		old.Responsibilities = desiredResp
		if desiredTitle != "" {
			old.Methods = desiredTitle
		}
		old.CurrentRevision++
		parent := old.CurrentRevisionID
		if err := publishDocument(r, cmd, domain.DocTypeAppointment, string(old.ID), old.CurrentRevision, parent, "", func(rid domain.RevisionID, _ time.Time) domain.RevisionContent {
			old.CurrentRevisionID = rid
			return domain.RevisionContent{Appointment: &old}
		}, func() domain.BusinessMutation {
			return domain.BusinessMutation{Kind: domain.BusinessMutateAppointment, Appointment: &old}
		}); err != nil {
			return "", err
		}
		return old.CurrentRevisionID, nil
	}

	role, err := pickRoleForMember(r, m)
	if err != nil {
		return "", err
	}
	id, err := newID("A-")
	if err != nil {
		return "", err
	}
	resp := desiredResp
	if resp == "" {
		resp = role.Responsibilities
	}
	if strings.TrimSpace(resp) == "" {
		resp = "按指令完成任务并交付正式 Markdown 说明文件（report.md）。"
	}
	appt := domain.Appointment{
		ID:               domain.AppointmentID(id),
		MemberID:         m.ID,
		RoleID:           role.ID,
		RoleRevisionID:   role.CurrentRevisionID,
		CurrentRevision:  1,
		Responsibilities: resp,
		Methods:          desiredTitle,
		Boundaries:       role.Boundaries,
		IssuedBy:         cmd.PrincipalID,
	}
	if appt.IssuedBy == "" {
		appt.IssuedBy = "admin"
	}
	if err := publishDocument(r, cmd, domain.DocTypeAppointment, string(appt.ID), 1, "", "", func(rid domain.RevisionID, _ time.Time) domain.RevisionContent {
		appt.CurrentRevisionID = rid
		return domain.RevisionContent{Appointment: &appt}
	}, func() domain.BusinessMutation {
		return domain.BusinessMutation{Kind: domain.BusinessMutateAppointment, Appointment: &appt}
	}); err != nil {
		return "", err
	}
	return appt.CurrentRevisionID, nil
}

func resolveMemberAppointment(r store.TxRepository, cmd domain.CommandContext, memberID domain.MemberID) (domain.RevisionID, error) {
	a, err := r.Authority(domain.AuthorityQuery{MemberID: memberID})
	if err != nil {
		return "", err
	}
	return ensureMemberAppointment(r, cmd, *a.Member, false)
}

func syncMemberRoleAndOrchestrator(r store.TxRepository, cmd domain.CommandContext, m domain.Member, wasOrchestrator bool) error {
	hasEmbeddedRole := strings.TrimSpace(m.CLIConfig.RoleTitle) != "" || strings.TrimSpace(m.CLIConfig.RolePrompt) != ""
	var apptRevID domain.RevisionID
	if hasEmbeddedRole || m.CLIConfig.IsOrchestrator {
		var err error
		apptRevID, err = ensureMemberAppointment(r, cmd, m, true)
		if err != nil {
			return err
		}
	}
	if m.CLIConfig.IsOrchestrator {
		// Ensure single default orchestrator across members.
		all, err := r.List(domain.ListQuery{Kind: domain.ListMembers, Limit: 200})
		if err != nil {
			return err
		}
		for _, other := range all.Members {
			if other.ID != m.ID && other.CLIConfig.IsOrchestrator {
				other.CLIConfig.IsOrchestrator = false
				other.Version++
				if err := saveMember(r, cmd, other); err != nil {
					return err
				}
			}
		}
		a, err := r.Authority(domain.AuthorityQuery{})
		if err != nil {
			return err
		}
		policy := a.AssistantPolicy
		if policy.MemberID != m.ID || policy.AppointmentRevisionID != apptRevID {
			now := time.Now().UTC()
			policy.Level = domain.AssistantL1DraftOnly
			policy.MemberID = m.ID
			policy.AppointmentRevisionID = apptRevID
			policy.Version++
			policy.UpdatedAt = now
			cid, err := controlChange(r, cmd, "assistant_policy", "1", "update_assistant_policy", fmt.Sprintf("orchestrator -> %s", m.ID), now)
			if err != nil {
				return err
			}
			if err := r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateAssistantPolicy, AssistantPolicy: &policy}); err != nil {
				return err
			}
			if err := controlEvent(r, cid, domain.OutboxTopicSSEBroadcast, "assistant.policy.updated", "assistant_policy", "1", domain.OutboxPayload{Revision: policy.Version}, now); err != nil {
				return err
			}
		}
	} else if wasOrchestrator {
		a, err := r.Authority(domain.AuthorityQuery{})
		if err != nil {
			return err
		}
		policy := a.AssistantPolicy
		if policy.MemberID == m.ID {
			now := time.Now().UTC()
			policy.MemberID = ""
			policy.AppointmentRevisionID = ""
			policy.Version++
			policy.UpdatedAt = now
			cid, err := controlChange(r, cmd, "assistant_policy", "1", "update_assistant_policy", fmt.Sprintf("clear orchestrator %s", m.ID), now)
			if err != nil {
				return err
			}
			if err := r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateAssistantPolicy, AssistantPolicy: &policy}); err != nil {
				return err
			}
			if err := controlEvent(r, cid, domain.OutboxTopicSSEBroadcast, "assistant.policy.updated", "assistant_policy", "1", domain.OutboxPayload{Revision: policy.Version}, now); err != nil {
				return err
			}
		}
	}
	return nil
}
