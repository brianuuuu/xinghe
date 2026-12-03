package member

import (
	"errors"
	"testing"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
)

func validMember() domain.Member {
	return domain.Member{ID: "m", Name: "成员", Harness: domain.HarnessCodex, Model: "fixed", Enabled: true, Version: 1}
}
func code(t *testing.T, e error, c domain.ErrorCode) {
	t.Helper()
	var a *domain.AppError
	if c == "" {
		if e != nil {
			t.Fatal(e)
		}
		return
	}
	if !errors.As(e, &a) || a.Code != c {
		t.Fatalf("want %s got %v", c, e)
	}
}
func TestFixedMember(t *testing.T) {
	m := validMember()
	code(t, ValidateNewMember(m), "")
	for _, h := range []domain.Harness{"claude", "other"} {
		v := m
		v.Harness = h
		code(t, ValidateNewMember(v), domain.ErrUnsupportedCapability)
	}
	model := "other"
	h := domain.HarnessAntigravity
	for _, p := range []MemberPatch{{Model: &model}, {Harness: &h}, {CLIConfig: &domain.CLIConfig{Model: model}}, {CLIConfig: &domain.CLIConfig{Args: []string{"--api-key=secret"}}}, {CLIConfig: &domain.CLIConfig{CredentialRef: "plaintext"}}, {CLIConfig: &domain.CLIConfig{Args: []string{"--model=other"}}}, {CLIConfig: &domain.CLIConfig{Args: []string{"--effort=high"}}}, {CLIConfig: &domain.CLIConfig{ReasoningEffort: "invalid-tier"}}} {
		_, e := ApplyMemberPatch(m, p)
		code(t, e, domain.ErrInvalidRequest)
	}
	effortPatch := domain.CLIConfig{ReasoningEffort: "xhigh"}
	withEffort, e := ApplyMemberPatch(m, MemberPatch{CLIConfig: &effortPatch})
	code(t, e, "")
	if withEffort.CLIConfig.ReasoningEffort != "xhigh" {
		t.Fatalf("expected xhigh reasoning effort, got %+v", withEffort.CLIConfig)
	}
	name := "new"
	enabled := false
	got, e := ApplyMemberPatch(m, MemberPatch{Name: &name, Enabled: &enabled})
	code(t, e, "")
	if got.Version != 2 || got.Enabled || got.Name != name || m.Version != 1 {
		t.Fatal(got)
	}
}
func TestAssignEligibility(t *testing.T) {
	m := validMember()
	a := domain.Appointment{MemberID: m.ID}
	now := time.Now()
	limit, used := 10.0, 9.0
	p := domain.QuotaPool{Measurement: domain.QuotaMeasurementReported, LimitValue: &limit, UsedValue: &used}
	code(t, CheckAssignEligibility(m, &p, a, false), "")
	p.UsedValue = nil
	code(t, CheckAssignEligibility(m, &p, a, false), domain.ErrQuotaUnknown)
	code(t, CheckAssignEligibility(m, &p, a, true), "")
	p.UsedValue = &used
	p.Measurement = domain.QuotaMeasurementUnknown
	code(t, CheckAssignEligibility(m, &p, a, false), domain.ErrQuotaUnknown)
	p.Measurement = domain.QuotaMeasurementReported
	used = 10
	code(t, CheckAssignEligibility(m, &p, a, true), domain.ErrQuotaExceeded)
	p.Archived = true
	code(t, CheckAssignEligibility(m, &p, a, true), domain.ErrInvalidTransition)
	a.RevokedAt = &now
	code(t, CheckAssignEligibility(m, nil, a, true), domain.ErrInvalidTransition)
	a.RevokedAt = nil
	a.MemberID = "other"
	code(t, CheckAssignEligibility(m, nil, a, true), domain.ErrInvalidTransition)
	a.MemberID = m.ID
	m.Enabled = false
	code(t, CheckAssignEligibility(m, nil, a, true), domain.ErrInvalidTransition)
}
