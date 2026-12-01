package star

import (
	"errors"
	"testing"

	"github.com/brianuuuu/xinghe/internal/domain"
)

func expectRoute(t *testing.T, err error, code domain.ErrorCode) {
	t.Helper()
	if code == "" && err == nil {
		return
	}
	var app *domain.AppError
	if !errors.As(err, &app) || app.Code != code {
		t.Fatalf("want %q, got %v", code, err)
	}
}

func TestDirectiveAndReportDirections(t *testing.T) {
	directives := []domain.DirectiveKind{domain.DirectiveAssign, domain.DirectiveInquireStatic, domain.DirectiveInquireWake, domain.DirectiveSupplement, domain.DirectiveReturn, domain.DirectiveCancel}
	reports := []domain.ReportKind{domain.ReportDeliver, domain.ReportProgress, domain.ReportHelpBlock}
	for _, d := range directives {
		t.Run(string(d), func(t *testing.T) {
			expectRoute(t, ValidateAdminDirective(domain.SenderTypeAdmin, d, domain.TargetTypeMember, "M-001", "", nil), "")
			expectRoute(t, ValidateAdminDirective(domain.SenderTypeAdmin, d, domain.TargetTypeAdmin, "admin", "", nil), domain.ErrForbiddenCrossMember)
			for _, sender := range []domain.SenderType{domain.SenderTypeMember, domain.SenderTypeSystem} {
				expectRoute(t, ValidateAdminDirective(sender, d, domain.TargetTypeMember, "M-001", "", nil), domain.ErrForbidden)
			}
			expectRoute(t, ValidateMemberReport("M-001", domain.ReportKind(d), domain.TargetTypeAdmin, "admin", "", nil), domain.ErrInvalidRequest)
		})
	}
	for _, r := range reports {
		t.Run(string(r), func(t *testing.T) {
			expectRoute(t, ValidateMemberReport("M-001", r, domain.TargetTypeAdmin, "admin", "", nil), "")
			expectRoute(t, ValidateMemberReport("M-001", r, domain.TargetTypeMember, "M-002", "", nil), domain.ErrForbiddenCrossMember)
			expectRoute(t, ValidateMemberReport("M-001", r, domain.TargetTypeAdmin, "M-002", "", nil), domain.ErrForbiddenCrossMember)
			expectRoute(t, ValidateAdminDirective(domain.SenderTypeAdmin, domain.DirectiveKind(r), domain.TargetTypeMember, "M-001", "", nil), domain.ErrInvalidRequest)
		})
	}
}

func TestDirectedMentions(t *testing.T) {
	members := []MemberHandle{{ID: "M-001", Name: "执行者"}, {ID: "M-002", Name: "审查员"}}
	for _, tc := range []struct {
		body string
		code domain.ErrorCode
	}{
		{"@M-002 请检查", domain.ErrForbiddenCrossMember},
		{"资料（@审查员），请转交", domain.ErrForbiddenCrossMember},
		{"reply: @reviewer", domain.ErrForbiddenCrossMember},
		{"reply: @admin.example", domain.ErrForbiddenCrossMember},
		{"`@M-002` @reviewer", domain.ErrForbiddenCrossMember},
		{"`未闭合 @M-002", domain.ErrForbiddenCrossMember},
		{"~~~json\n@reviewer\n~~~\n（@审查员）", domain.ErrForbiddenCrossMember},
		{"@admin 与 @m-001、@执行者", ""},
		{"审查员整理了资料。联系 user@example.com 或 a+@example.com。", ""},
		{"示例 `echo @M-002`，邮件 <user@example.com>。\n```go\n// @审查员\n```\n@admin", ""},
		{"双反引号 ``a ` @reviewer``。\n~~~text\n@M-002\n~~~", ""},
		{"`跨行\n@reviewer` 与 @admin", ""},
	} {
		t.Run(tc.body, func(t *testing.T) {
			expectRoute(t, ValidateMemberOutput("M-001", domain.TargetTypeAdmin, "admin", tc.body, members), tc.code)
			expectRoute(t, ValidateAdminDirective(domain.SenderTypeAdmin, domain.DirectiveSupplement, domain.TargetTypeMember, "M-001", tc.body, members), tc.code)
		})
	}
	expectRoute(t, ValidateMemberOutput("M-001", domain.TargetTypeAdmin, "admin", "@执行者", append(members, MemberHandle{ID: "M-003", Name: "执行者"})), domain.ErrForbiddenCrossMember)
	expectRoute(t, ValidateMemberOutput("M-001", domain.TargetTypeAdmin, "admin", "@执行者 两组", append(members, MemberHandle{ID: "M-003", Name: "执行者 两组"})), domain.ErrForbiddenCrossMember)
}
