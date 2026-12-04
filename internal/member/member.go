package member

import (
	"strings"
	"unicode/utf8"

	"github.com/brianuuuu/xinghe/internal/domain"
)

type MemberPatch struct {
	Name           *string
	Harness        *domain.Harness
	Model          *string
	QuotaPoolID    *domain.QuotaPoolID
	DefaultRoleID  *domain.RoleID
	Capabilities   *[]string
	CLIConfig      *domain.CLIConfig
	CanBeAssistant *bool
	Enabled        *bool
}

func fail(code domain.ErrorCode, text string) error {
	return &domain.AppError{Code: code, Message: text}
}
func ValidateNewMember(m domain.Member) error {
	if !m.Harness.Valid() {
		return fail(domain.ErrUnsupportedCapability, "v1 supports codex and antigravity")
	}
	if strings.TrimSpace(m.Name) == "" || strings.TrimSpace(m.Model) == "" {
		return fail(domain.ErrInvalidRequest, "name and model required")
	}
	c := m.CLIConfig
	if (c.Harness != "" && c.Harness != m.Harness) || (c.Model != "" && c.Model != m.Model) {
		return fail(domain.ErrInvalidRequest, "CLI config must match fixed harness and model")
	}
	// Only symbolic credential references are persisted, never their values.
	if c.CredentialRef != "" {
		kind, name, ok := strings.Cut(c.CredentialRef, ":")
		if !ok || (kind != "env" && kind != "keyring") || name == "" || strings.Contains(strings.ToLower(name), "admin") || strings.Contains(strings.ToLower(name), "xinghe") {
			return fail(domain.ErrInvalidRequest, "invalid or privileged credential reference")
		}
		for _, ch := range name {
			if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '_') {
				return fail(domain.ErrInvalidRequest, "credential reference must be a symbolic name")
			}
		}
	}
	for _, v := range append([]string{c.Executable, m.Model, c.ReasoningEffort}, c.Args...) {
		if strings.ContainsAny(v, "\x00\r\n") {
			return fail(domain.ErrInvalidRequest, "invalid CLI config")
		}
		lower := strings.ToLower(v)
		for _, secret := range []string{"token", "secret", "password", "api_key", "api-key", "apikey", "authorization", "access_key", "credential", "bearer ", "sk-"} {
			if strings.Contains(lower, secret) {
				return fail(domain.ErrInvalidRequest, "plaintext credentials are forbidden")
			}
		}
	}
	if effort := strings.TrimSpace(c.ReasoningEffort); effort != "" {
		switch effort {
		case "none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra":
		default:
			return fail(domain.ErrInvalidRequest, "invalid reasoning effort")
		}
	}
	for _, arg := range c.Args {
		if strings.HasPrefix(arg, "-m") || strings.HasPrefix(arg, "-c") || strings.HasPrefix(arg, "--model") || strings.HasPrefix(arg, "--effort") || strings.HasPrefix(arg, "--config") || strings.HasPrefix(arg, "--profile") || arg == "-p" {
			return fail(domain.ErrInvalidRequest, "model or configuration overrides are forbidden")
		}
	}
	if strings.ContainsAny(c.RoleTitle, "\x00\r\n") || utf8.RuneCountInString(c.RoleTitle) > 120 {
		return fail(domain.ErrInvalidRequest, "invalid role title")
	}
	if !utf8.ValidString(c.RolePrompt) || strings.ContainsRune(c.RolePrompt, '\x00') || len(c.RolePrompt) > 16384 {
		return fail(domain.ErrInvalidRequest, "invalid role prompt")
	}
	return nil
}
func ApplyMemberPatch(m domain.Member, p MemberPatch) (domain.Member, error) {
	if (p.Harness != nil && *p.Harness != m.Harness) || (p.Model != nil && *p.Model != m.Model) {
		return m, fail(domain.ErrInvalidRequest, "member harness and model are immutable")
	}
	if p.Name != nil {
		m.Name = *p.Name
	}
	if p.QuotaPoolID != nil {
		m.QuotaPoolID = *p.QuotaPoolID
	}
	if p.DefaultRoleID != nil {
		m.DefaultRoleID = *p.DefaultRoleID
	}
	if p.Capabilities != nil {
		m.Capabilities = append([]string(nil), (*p.Capabilities)...)
	}
	if p.CLIConfig != nil {
		m.CLIConfig = *p.CLIConfig
		m.CLIConfig.Args = append([]string(nil), p.CLIConfig.Args...)
	}
	if p.CanBeAssistant != nil {
		m.CanBeAssistant = *p.CanBeAssistant
	}
	if p.Enabled != nil {
		m.Enabled = *p.Enabled
	}
	if err := ValidateNewMember(m); err != nil {
		return m, err
	}
	m.Version++
	return m, nil
}
func CheckAssignEligibility(m domain.Member, p *domain.QuotaPool, a domain.Appointment, ack bool) error {
	if !m.Enabled || a.MemberID != m.ID || a.RevokedAt != nil {
		return fail(domain.ErrInvalidTransition, "member disabled or appointment invalid")
	}
	if p == nil {
		return nil
	}
	return CheckPoolEligibility(*p, 0, DefaultRunEstimate, ack)
}
