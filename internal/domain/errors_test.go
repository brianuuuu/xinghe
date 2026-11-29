package domain_test

import (
	"encoding/json"
	"errors"
	"github.com/brianuuuu/xinghe/internal/domain"
	"strings"
	"testing"
)

func TestErrorCodes(t *testing.T) {
	cases := []struct {
		code   domain.ErrorCode
		wire   string
		status int
	}{
		{domain.ErrUnauthorized, "unauthorized", 401},
		{domain.ErrForbiddenOrigin, "forbidden_origin", 403},
		{domain.ErrForbiddenHost, "forbidden_host", 403},
		{domain.ErrForbiddenCrossMember, "forbidden_cross_member", 403},
		{domain.ErrAssistantConfirmationRequired, "assistant_confirmation_required", 403},
		{domain.ErrForbidden, "forbidden", 403},
		{domain.ErrNotFound, "not_found", 404},
		{domain.ErrInvalidRequest, "invalid_request", 400},
		{domain.ErrPreconditionRequired, "precondition_required", 428},
		{domain.ErrVersionConflict, "version_conflict", 409},
		{domain.ErrLeaseLost, "lease_lost", 409},
		{domain.ErrInvalidSubmission, "invalid_submission", 422},
		{domain.ErrFileScopeViolation, "file_scope_violation", 422},
		{domain.ErrWorkdirLocked, "workdir_locked", 409},
		{domain.ErrSnapshotAborted, "snapshot_aborted", 409},
		{domain.ErrInputChanged, "input_changed", 409},
		{domain.ErrRunUnknown, "run_unknown", 409},
		{domain.ErrIdempotencyConflict, "idempotency_conflict", 409},
		{domain.ErrInvalidTransition, "invalid_transition", 409},
		{domain.ErrDependencyUnmet, "dependency_unmet", 409},
		{domain.ErrDeletionApprovalRequired, "deletion_approval_required", 403},
		{domain.ErrQuotaExceeded, "quota_exceeded", 409},
		{domain.ErrQuotaUnknown, "quota_unknown", 409},
		{domain.ErrUnsupportedCapability, "unsupported_capability", 422},
		{domain.ErrPayloadTooLarge, "payload_too_large", 413},
		{domain.ErrRateLimited, "rate_limited", 429},
		{domain.ErrObjectMissing, "object_missing", 503},
		{domain.ErrIntegrityError, "integrity_error", 503},
		{domain.ErrStorageUnavailable, "storage_unavailable", 503},
		{domain.ErrNotReady, "not_ready", 503},
	}
	if len(cases) != 30 {
		t.Fatal("error contract must contain 30 codes")
	}
	for _, tc := range cases {
		t.Run(tc.wire, func(t *testing.T) {
			if string(tc.code) != tc.wire || !tc.code.Valid() || tc.code.HTTPStatus() != tc.status {
				t.Fatalf("%q: HTTP %d, want %d", tc.code, tc.code.HTTPStatus(), tc.status)
			}
		})
	}
	for _, code := range []domain.ErrorCode{"", "unregistered", "file_scope_warning", "publication_pending"} {
		if code.Valid() || code.HTTPStatus() != 500 {
			t.Errorf("invalid code accepted: %q", code)
		}
	}
}
func TestAppError(t *testing.T) {
	cause := errors.New("private diagnostic")
	err := &domain.AppError{Code: domain.ErrVersionConflict, Message: "version changed", Details: &domain.ErrorDetails{ExpectedRevision: 1, ActualRevision: 2}, Cause: cause}
	if !errors.Is(err, cause) {
		t.Fatal("cause not unwrapped")
	}
	var app *domain.AppError
	if !errors.As(err, &app) || app.Details.ActualRevision != 2 {
		t.Fatal("structured error lost")
	}
	if err.Error() != "version_conflict: version changed" {
		t.Fatal(err.Error())
	}
	data, e := json.Marshal(err)
	if e != nil {
		t.Fatal(e)
	}
	if strings.Contains(string(data), cause.Error()) || strings.Contains(string(data), "Cause") {
		t.Fatal("private cause serialized")
	}
	if (&domain.AppError{Code: domain.ErrNotReady}).Error() != "not_ready" {
		t.Fatal("empty message handling")
	}
	var nilError *domain.AppError
	if nilError.Unwrap() != nil || nilError.Error() != "<nil>" {
		t.Fatal("nil error handling")
	}
}
