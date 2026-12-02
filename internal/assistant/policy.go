package assistant

import "github.com/brianuuuu/xinghe/internal/domain"

type PolicyUpdateInput struct {
	Level                 domain.AssistantLevel
	MemberID              domain.MemberID
	AppointmentRevisionID domain.RevisionID
	Member                *domain.Member
	Appointment           *domain.Appointment
}

func ValidatePolicyUpdate(current domain.AssistantPolicy, req PolicyUpdateInput) (domain.AssistantPolicy, error) {
	if req.Level != domain.AssistantL1DraftOnly {
		return current, problem(domain.ErrUnsupportedCapability, "v1 assistant supports L1 only")
	}
	if (req.MemberID == "") != (req.AppointmentRevisionID == "") {
		return current, problem(domain.ErrInvalidRequest, "assistant member and appointment must be set or cleared together")
	}
	if req.MemberID != "" {
		if req.Member == nil || req.Member.ID != req.MemberID || !req.Member.Enabled || !req.Member.CanBeAssistant {
			return current, problem(domain.ErrInvalidTransition, "member cannot serve as assistant")
		}
		if req.Appointment == nil || req.Appointment.RevokedAt != nil || req.Appointment.MemberID != req.MemberID ||
			req.Appointment.CurrentRevisionID != req.AppointmentRevisionID {
			return current, problem(domain.ErrInvalidTransition, "assistant requires a current appointment")
		}
	}
	current.Level, current.MemberID, current.AppointmentRevisionID = req.Level, req.MemberID, req.AppointmentRevisionID
	current.Version++
	return current, nil
}

func problem(code domain.ErrorCode, message string) error {
	return &domain.AppError{Code: code, Message: message}
}
