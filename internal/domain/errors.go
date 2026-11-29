package domain

type ErrorCode string

const (
	ErrUnauthorized                  ErrorCode = "unauthorized"
	ErrForbiddenOrigin               ErrorCode = "forbidden_origin"
	ErrForbiddenHost                 ErrorCode = "forbidden_host"
	ErrForbiddenCrossMember          ErrorCode = "forbidden_cross_member"
	ErrAssistantConfirmationRequired ErrorCode = "assistant_confirmation_required"
	ErrForbidden                     ErrorCode = "forbidden"
	ErrDeletionApprovalRequired      ErrorCode = "deletion_approval_required"
	ErrNotFound                      ErrorCode = "not_found"
	ErrInvalidRequest                ErrorCode = "invalid_request"
	ErrPreconditionRequired          ErrorCode = "precondition_required"
	ErrVersionConflict               ErrorCode = "version_conflict"
	ErrLeaseLost                     ErrorCode = "lease_lost"
	ErrWorkdirLocked                 ErrorCode = "workdir_locked"
	ErrSnapshotAborted               ErrorCode = "snapshot_aborted"
	ErrInputChanged                  ErrorCode = "input_changed"
	ErrRunUnknown                    ErrorCode = "run_unknown"
	ErrIdempotencyConflict           ErrorCode = "idempotency_conflict"
	ErrInvalidTransition             ErrorCode = "invalid_transition"
	ErrDependencyUnmet               ErrorCode = "dependency_unmet"
	ErrQuotaExceeded                 ErrorCode = "quota_exceeded"
	ErrQuotaUnknown                  ErrorCode = "quota_unknown"
	ErrInvalidSubmission             ErrorCode = "invalid_submission"
	ErrFileScopeViolation            ErrorCode = "file_scope_violation"
	ErrUnsupportedCapability         ErrorCode = "unsupported_capability"
	ErrPayloadTooLarge               ErrorCode = "payload_too_large"
	ErrRateLimited                   ErrorCode = "rate_limited"
	ErrObjectMissing                 ErrorCode = "object_missing"
	ErrIntegrityError                ErrorCode = "integrity_error"
	ErrStorageUnavailable            ErrorCode = "storage_unavailable"
	ErrNotReady                      ErrorCode = "not_ready"
)

// HTTPStatus maps protocol errors; unrecognized codes fail closed as internal errors.
func (c ErrorCode) HTTPStatus() int {
	switch c {
	case ErrUnauthorized:
		return 401
	case ErrForbiddenOrigin, ErrForbiddenHost, ErrForbiddenCrossMember, ErrAssistantConfirmationRequired, ErrForbidden, ErrDeletionApprovalRequired:
		return 403
	case ErrNotFound:
		return 404
	case ErrInvalidRequest:
		return 400
	case ErrPreconditionRequired:
		return 428
	case ErrVersionConflict, ErrLeaseLost, ErrWorkdirLocked, ErrSnapshotAborted, ErrInputChanged, ErrRunUnknown, ErrIdempotencyConflict, ErrInvalidTransition, ErrDependencyUnmet, ErrQuotaExceeded, ErrQuotaUnknown:
		return 409
	case ErrInvalidSubmission, ErrFileScopeViolation, ErrUnsupportedCapability:
		return 422
	case ErrPayloadTooLarge:
		return 413
	case ErrRateLimited:
		return 429
	case ErrObjectMissing, ErrIntegrityError, ErrStorageUnavailable, ErrNotReady:
		return 503
	default:
		return 500
	}
}
func (c ErrorCode) Valid() bool { return c.HTTPStatus() != 500 }

// ErrorDetails provides named diagnostic fields, never an arbitrary write payload.
type ErrorDetails struct {
	Field            string   `json:"field,omitempty"`
	ExpectedRevision int64    `json:"expected_revision,omitempty"`
	ActualRevision   int64    `json:"actual_revision,omitempty"`
	TaskID           TaskID   `json:"task_id,omitempty"`
	RunID            RunID    `json:"run_id,omitempty"`
	Paths            []string `json:"paths,omitempty"`
}
type AppError struct {
	Code      ErrorCode     `json:"code"`
	Message   string        `json:"message"`
	Details   *ErrorDetails `json:"details,omitempty"`
	Retryable bool          `json:"retryable"`
	Cause     error         `json:"-"`
}

func (e *AppError) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Message == "" {
		return string(e.Code)
	}
	return string(e.Code) + ": " + e.Message
}
func (e *AppError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}
