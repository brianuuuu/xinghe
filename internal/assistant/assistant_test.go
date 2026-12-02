package assistant

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
)

func requireAssistantCode(t *testing.T, err error, code domain.ErrorCode) {
	t.Helper()
	if code == "" && err == nil {
		return
	}
	var app *domain.AppError
	if code == "" || !errors.As(err, &app) || app.Code != code {
		t.Fatalf("got %v, want %q", err, code)
	}
}

func TestValidatePolicyUpdate(t *testing.T) {
	current := domain.AssistantPolicy{Level: domain.AssistantL1DraftOnly, MemberID: "old", AppointmentRevisionID: "rev-old", Version: 4}
	member := domain.Member{ID: "new", Enabled: true, CanBeAssistant: true}
	appointment := domain.Appointment{MemberID: member.ID, CurrentRevisionID: "rev-new"}
	valid := PolicyUpdateInput{Level: current.Level, MemberID: member.ID, AppointmentRevisionID: appointment.CurrentRevisionID}
	for _, tc := range []struct {
		name   string
		change func(*PolicyUpdateInput)
		code   domain.ErrorCode
	}{
		{"L2", func(p *PolicyUpdateInput) { p.Level = domain.AssistantL2PlannedFlow }, domain.ErrUnsupportedCapability},
		{"L3", func(p *PolicyUpdateInput) { p.Level = domain.AssistantL3HighAutonomy }, domain.ErrUnsupportedCapability},
		{"member only", func(p *PolicyUpdateInput) { p.AppointmentRevisionID = "" }, domain.ErrInvalidRequest},
		{"appointment only", func(p *PolicyUpdateInput) { p.MemberID = "" }, domain.ErrInvalidRequest},
		{"disabled", func(p *PolicyUpdateInput) { p.Member.Enabled = false }, domain.ErrInvalidTransition},
		{"ineligible", func(p *PolicyUpdateInput) { p.Member.CanBeAssistant = false }, domain.ErrInvalidTransition},
		{"revoked", func(p *PolicyUpdateInput) { now := time.Now(); p.Appointment.RevokedAt = &now }, domain.ErrInvalidTransition},
		{"switch", func(*PolicyUpdateInput) {}, ""},
		{"clear", func(p *PolicyUpdateInput) { *p = PolicyUpdateInput{Level: p.Level} }, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, m, a := valid, member, appointment
			req.Member, req.Appointment = &m, &a
			tc.change(&req)
			got, err := ValidatePolicyUpdate(current, req)
			requireAssistantCode(t, err, tc.code)
			if tc.code != "" {
				if got != current {
					t.Fatalf("rejected update changed policy: %+v", got)
				}
				if tc.code == domain.ErrUnsupportedCapability && tc.code.HTTPStatus() != 422 {
					t.Fatal("unsupported capability must map to 422")
				}
				return
			}
			if got.Version != current.Version+1 || got.Level != req.Level || got.MemberID != req.MemberID || got.AppointmentRevisionID != req.AppointmentRevisionID {
				t.Fatalf("unexpected updated policy: %+v", got)
			}
		})
	}
}

func TestParseAssistantDraftCandidate(t *testing.T) {
	const base = `,"base_refs":[{"target":"assistant_policy","version":2}]}`
	for _, tc := range []struct {
		name, prefix string
		kind         domain.AssistantDraftKind
	}{
		{"clarification", `{"kind":"need_clarification","questions":["Use which input?"],"partial_fields":{"title":"Draft"}`, domain.AssistantDraftKindNeedClarification},
		{"proposal", `{"kind":"action_proposal","action":"cancel","payload":{"task_id":"T-1","reason":"obsolete"}`, domain.AssistantDraftKindActionProposal},
		{"missing questions", `{"kind":"need_clarification"`, ""},
		{"empty questions", `{"kind":"need_clarification","questions":[]`, ""},
		{"blank question", `{"kind":"need_clarification","questions":["  "]`, ""},
		{"clarification action", `{"kind":"need_clarification","questions":["Why?"],"action":"cancel"`, ""},
		{"clarification payload", `{"kind":"need_clarification","questions":["Why?"],"payload":{}`, ""},
		{"delete binding", `{"kind":"action_proposal","action":"delete_binding","payload":{}`, ""},
		{"unknown envelope field", `{"kind":"need_clarification","questions":["Why?"],"unknown":1`, ""},
		{"unknown payload field", `{"kind":"action_proposal","action":"cancel","payload":{"unknown":1}`, ""},
		{"duplicate envelope key", `{"kind":"need_clarification","kind":"need_clarification","questions":["Why?"]`, ""},
		{"duplicate payload key", `{"kind":"action_proposal","action":"cancel","payload":{"task_id":"T-1","task_id":"T-2"}`, ""},
		{"duplicate nested key", `{"kind":"need_clarification","questions":["Why?"],"partial_fields":{"title":"First","title":"Second"}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseAssistantDraftCandidate([]byte(tc.prefix + base))
			if tc.kind == "" {
				requireAssistantCode(t, err, domain.ErrInvalidSubmission)
				return
			}
			requireAssistantCode(t, err, "")
			requireAssistantCode(t, ValidateDraftCandidate(got), "")
			if got.Kind != tc.kind || len(got.BaseRefs) != 1 || got.BaseRefs[0].Version != 2 {
				t.Fatalf("misparsed draft: %+v", got)
			}
		})
	}
	c := DraftCandidate{Kind: domain.AssistantDraftKindActionProposal, Action: "delete_binding",
		Payload: json.RawMessage(`{}`), BaseRefs: []domain.VersionExpectation{{Target: domain.VersionAssistantPolicy, Version: 2}}}
	requireAssistantCode(t, ValidateDraftCandidate(c), domain.ErrInvalidRequest)
}

func TestValidateDecisionConfirmation(t *testing.T) {
	refs := []domain.VersionExpectation{
		{Target: domain.VersionAssistantPolicy, Version: 2},
		{DocType: domain.DocTypeTask, DocID: "T-1", RevisionID: "rev-1", CurrentRevision: 1, SpecRevision: 1},
	}
	d := domain.AssistantDraft{Status: domain.AssistantDraftStatusPendingConfirm, Version: 3, PolicyVersion: 2, BaseRefs: refs}
	drifted := append([]domain.VersionExpectation(nil), refs...)
	drifted[1].SubmissionID = "changed"
	for _, tc := range []struct {
		name            string
		version, policy int64
		confirmed       bool
		refs            []domain.VersionExpectation
		code            domain.ErrorCode
	}{
		{"valid", 3, 2, true, refs, ""},
		{"missing confirmation", 3, 2, false, refs, domain.ErrAssistantConfirmationRequired},
		{"edited version", 2, 2, true, refs, domain.ErrVersionConflict},
		{"changed policy", 3, 3, true, refs, domain.ErrVersionConflict},
		{"changed baseline", 3, 2, true, drifted, domain.ErrVersionConflict},
		{"truncated baseline", 3, 2, true, refs[:1], domain.ErrVersionConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireAssistantCode(t, ValidateDecisionConfirmation(d, tc.version, tc.policy, tc.confirmed, tc.refs), tc.code)
		})
	}
}
