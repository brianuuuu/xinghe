package star

import "github.com/brianuuuu/xinghe/internal/domain"

type MemberHandle = domain.MemberHandle

func ValidateMemberOutput(senderID domain.MemberID, targetType domain.TargetType, targetID, body string, knownMembers []MemberHandle) error {
	return domain.ValidateMemberRoute(senderID, targetType, targetID, body, knownMembers)
}

func ValidateMemberReport(senderID domain.MemberID, report domain.ReportKind, targetType domain.TargetType, targetID, body string, knownMembers []MemberHandle) error {
	if err := ValidateMemberOutput(senderID, targetType, targetID, body, knownMembers); err != nil {
		return err
	}
	if senderID == "" || !report.Valid() {
		return &domain.AppError{Code: domain.ErrInvalidRequest, Message: "invalid member report"}
	}
	return nil
}

func ValidateAdminDirective(senderType domain.SenderType, directive domain.DirectiveKind, targetType domain.TargetType, targetID, body string, knownMembers []MemberHandle) error {
	if senderType != domain.SenderTypeAdmin {
		return &domain.AppError{Code: domain.ErrForbidden, Message: "administrator sender required"}
	}
	if targetType != domain.TargetTypeMember || targetID == "admin" {
		return &domain.AppError{Code: domain.ErrForbiddenCrossMember, Message: "administrator directive must target one member"}
	}
	if !directive.Valid() || targetID == "" {
		return &domain.AppError{Code: domain.ErrInvalidRequest, Message: "directive and target member required"}
	}
	return domain.ValidateDirectedMentions(domain.MemberID(targetID), body, knownMembers)
}
