package domain_test

import (
	"github.com/brianuuuu/xinghe/internal/domain"
	"testing"
)

func TestBusinessStateValues(t *testing.T) {
	cases := []struct {
		value domain.BusinessState
		wire  string
	}{
		{domain.BusinessPublished, "published"},
		{domain.BusinessSubmitted, "submitted"},
		{domain.BusinessReviewing, "reviewing"},
		{domain.BusinessNeedsRevision, "needs_revision"},
		{domain.BusinessAwaitingAcceptance, "awaiting_acceptance"},
		{domain.BusinessAccepted, "accepted"},
		{domain.BusinessCancelled, "cancelled"},
	}
	for _, tc := range cases {
		if string(tc.value) != tc.wire || !tc.value.Valid() {
			t.Errorf("invalid enum %q, want %q", tc.value, tc.wire)
		}
	}
	for _, invalid := range []domain.BusinessState{"", "UNKNOWN", "not_registered"} {
		if invalid.Valid() {
			t.Errorf("accepted %q", invalid)
		}
	}
}
func TestRunStateValues(t *testing.T) {
	cases := []struct {
		value domain.RunState
		wire  string
	}{
		{domain.RunQueued, "queued"},
		{domain.RunStarting, "starting"},
		{domain.RunRunning, "running"},
		{domain.RunBlocked, "blocked"},
		{domain.RunStopping, "stopping"},
		{domain.RunExited, "exited"},
		{domain.RunFailed, "failed"},
		{domain.RunUnknown, "unknown"},
	}
	for _, tc := range cases {
		if string(tc.value) != tc.wire || !tc.value.Valid() {
			t.Errorf("invalid enum %q, want %q", tc.value, tc.wire)
		}
	}
	for _, invalid := range []domain.RunState{"", "UNKNOWN", "not_registered"} {
		if invalid.Valid() {
			t.Errorf("accepted %q", invalid)
		}
	}
}
func TestAssistantLevelValues(t *testing.T) {
	cases := []struct {
		value domain.AssistantLevel
		wire  string
	}{
		{domain.AssistantL1DraftOnly, "L1"},
		{domain.AssistantL2PlannedFlow, "L2"},
		{domain.AssistantL3HighAutonomy, "L3"},
	}
	for _, tc := range cases {
		if string(tc.value) != tc.wire || !tc.value.Valid() {
			t.Errorf("invalid enum %q, want %q", tc.value, tc.wire)
		}
	}
	for _, invalid := range []domain.AssistantLevel{"", "UNKNOWN", "not_registered"} {
		if invalid.Valid() {
			t.Errorf("accepted %q", invalid)
		}
	}
}
func TestDirectiveKindValues(t *testing.T) {
	cases := []struct {
		value domain.DirectiveKind
		wire  string
	}{
		{domain.DirectiveAssign, "assign"},
		{domain.DirectiveInquireStatic, "inquire_static"},
		{domain.DirectiveInquireWake, "inquire_wake"},
		{domain.DirectiveSupplement, "supplement"},
		{domain.DirectiveReturn, "return"},
		{domain.DirectiveCancel, "cancel"},
	}
	for _, tc := range cases {
		if string(tc.value) != tc.wire || !tc.value.Valid() {
			t.Errorf("invalid enum %q, want %q", tc.value, tc.wire)
		}
	}
	for _, invalid := range []domain.DirectiveKind{"", "UNKNOWN", "not_registered"} {
		if invalid.Valid() {
			t.Errorf("accepted %q", invalid)
		}
	}
}
func TestReportKindValues(t *testing.T) {
	cases := []struct {
		value domain.ReportKind
		wire  string
	}{
		{domain.ReportDeliver, "deliver"},
		{domain.ReportProgress, "report"},
		{domain.ReportHelpBlock, "help_block"},
	}
	for _, tc := range cases {
		if string(tc.value) != tc.wire || !tc.value.Valid() {
			t.Errorf("invalid enum %q, want %q", tc.value, tc.wire)
		}
	}
	for _, invalid := range []domain.ReportKind{"", "UNKNOWN", "not_registered"} {
		if invalid.Valid() {
			t.Errorf("accepted %q", invalid)
		}
	}
}
func TestDocTypeValues(t *testing.T) {
	cases := []struct {
		value domain.DocType
		wire  string
	}{
		{domain.DocTypeProject, "project"},
		{domain.DocTypeProjectDoc, "project_doc"},
		{domain.DocTypeRole, "role"},
		{domain.DocTypeAppointment, "appointment"},
		{domain.DocTypeTask, "task"},
		{domain.DocTypeReviewTask, "review_task"},
		{domain.DocTypeReport, "report"},
	}
	for _, tc := range cases {
		if string(tc.value) != tc.wire || !tc.value.Valid() {
			t.Errorf("invalid enum %q, want %q", tc.value, tc.wire)
		}
	}
	for _, invalid := range []domain.DocType{"", "UNKNOWN", "not_registered"} {
		if invalid.Valid() {
			t.Errorf("accepted %q", invalid)
		}
	}
}
func TestTaskKindValues(t *testing.T) {
	cases := []struct {
		value domain.TaskKind
		wire  string
	}{
		{domain.TaskKindExecution, "execution"},
		{domain.TaskKindReview, "review"},
		{domain.TaskKindGroup, "group"},
		{domain.TaskKindAcceptance, "acceptance"},
	}
	for _, tc := range cases {
		if string(tc.value) != tc.wire || !tc.value.Valid() {
			t.Errorf("invalid enum %q, want %q", tc.value, tc.wire)
		}
	}
	for _, invalid := range []domain.TaskKind{"", "UNKNOWN", "not_registered"} {
		if invalid.Valid() {
			t.Errorf("accepted %q", invalid)
		}
	}
}
func TestTaskDraftStatusValues(t *testing.T) {
	cases := []struct {
		value domain.TaskDraftStatus
		wire  string
	}{
		{domain.TaskDraftStatusEditing, "editing"},
		{domain.TaskDraftStatusPublished, "published"},
		{domain.TaskDraftStatusDiscarded, "discarded"},
	}
	for _, tc := range cases {
		if string(tc.value) != tc.wire || !tc.value.Valid() {
			t.Errorf("invalid enum %q, want %q", tc.value, tc.wire)
		}
	}
	for _, invalid := range []domain.TaskDraftStatus{"", "UNKNOWN", "not_registered"} {
		if invalid.Valid() {
			t.Errorf("accepted %q", invalid)
		}
	}
}
func TestRunPurposeValues(t *testing.T) {
	cases := []struct {
		value domain.RunPurpose
		wire  string
	}{
		{domain.RunPurposeExecute, "execute"},
		{domain.RunPurposeReview, "review"},
		{domain.RunPurposeInquire, "inquire"},
		{domain.RunPurposeDraft, "draft"},
	}
	for _, tc := range cases {
		if string(tc.value) != tc.wire || !tc.value.Valid() {
			t.Errorf("invalid enum %q, want %q", tc.value, tc.wire)
		}
	}
	for _, invalid := range []domain.RunPurpose{"", "UNKNOWN", "not_registered"} {
		if invalid.Valid() {
			t.Errorf("accepted %q", invalid)
		}
	}
}
func TestSubmissionOutcomeValues(t *testing.T) {
	cases := []struct {
		value domain.SubmissionOutcome
		wire  string
	}{
		{domain.SubmissionOutcomeCompleted, "completed"},
		{domain.SubmissionOutcomeBlocked, "blocked"},
		{domain.SubmissionOutcomeFailed, "failed"},
	}
	for _, tc := range cases {
		if string(tc.value) != tc.wire || !tc.value.Valid() {
			t.Errorf("invalid enum %q, want %q", tc.value, tc.wire)
		}
	}
	for _, invalid := range []domain.SubmissionOutcome{"", "UNKNOWN", "not_registered"} {
		if invalid.Valid() {
			t.Errorf("accepted %q", invalid)
		}
	}
}
func TestHarnessValues(t *testing.T) {
	cases := []struct {
		value domain.Harness
		wire  string
	}{
		{domain.HarnessCodex, "codex"},
		{domain.HarnessAntigravity, "antigravity"},
	}
	for _, tc := range cases {
		if string(tc.value) != tc.wire || !tc.value.Valid() {
			t.Errorf("invalid enum %q, want %q", tc.value, tc.wire)
		}
	}
	for _, invalid := range []domain.Harness{"", "claude", "agy", "opencode", "UNKNOWN", "not_registered"} {
		if invalid.Valid() {
			t.Errorf("accepted %q", invalid)
		}
	}
}
func TestQuotaPoolKindValues(t *testing.T) {
	cases := []struct {
		value domain.QuotaPoolKind
		wire  string
	}{
		{domain.QuotaPoolKindWindow, "window"},
		{domain.QuotaPoolKindBudget, "budget"},
	}
	for _, tc := range cases {
		if string(tc.value) != tc.wire || !tc.value.Valid() {
			t.Errorf("invalid enum %q, want %q", tc.value, tc.wire)
		}
	}
	for _, invalid := range []domain.QuotaPoolKind{"", "UNKNOWN", "not_registered"} {
		if invalid.Valid() {
			t.Errorf("accepted %q", invalid)
		}
	}
}
func TestQuotaMeasurementValues(t *testing.T) {
	cases := []struct {
		value domain.QuotaMeasurement
		wire  string
	}{
		{domain.QuotaMeasurementUnknown, "unknown"},
		{domain.QuotaMeasurementEstimated, "estimated"},
		{domain.QuotaMeasurementCalibrated, "calibrated"},
		{domain.QuotaMeasurementReported, "reported"},
	}
	for _, tc := range cases {
		if string(tc.value) != tc.wire || !tc.value.Valid() {
			t.Errorf("invalid enum %q, want %q", tc.value, tc.wire)
		}
	}
	for _, invalid := range []domain.QuotaMeasurement{"", "UNKNOWN", "not_registered"} {
		if invalid.Valid() {
			t.Errorf("accepted %q", invalid)
		}
	}
}
func TestUsageRecordKindValues(t *testing.T) {
	cases := []struct {
		value domain.UsageRecordKind
		wire  string
	}{
		{domain.UsageRecordKindEstimate, "estimate"},
		{domain.UsageRecordKindReport, "report"},
		{domain.UsageRecordKindCalibration, "calibration"},
	}
	for _, tc := range cases {
		if string(tc.value) != tc.wire || !tc.value.Valid() {
			t.Errorf("invalid enum %q, want %q", tc.value, tc.wire)
		}
	}
	for _, invalid := range []domain.UsageRecordKind{"", "UNKNOWN", "not_registered"} {
		if invalid.Valid() {
			t.Errorf("accepted %q", invalid)
		}
	}
}
func TestAssistantDraftKindValues(t *testing.T) {
	cases := []struct {
		value domain.AssistantDraftKind
		wire  string
	}{
		{domain.AssistantDraftKindNeedClarification, "need_clarification"},
		{domain.AssistantDraftKindActionProposal, "action_proposal"},
	}
	for _, tc := range cases {
		if string(tc.value) != tc.wire || !tc.value.Valid() {
			t.Errorf("invalid enum %q, want %q", tc.value, tc.wire)
		}
	}
	for _, invalid := range []domain.AssistantDraftKind{"", "UNKNOWN", "not_registered"} {
		if invalid.Valid() {
			t.Errorf("accepted %q", invalid)
		}
	}
}
func TestAssistantDraftStatusValues(t *testing.T) {
	cases := []struct {
		value domain.AssistantDraftStatus
		wire  string
	}{
		{domain.AssistantDraftStatusPendingConfirm, "pending_confirm"},
		{domain.AssistantDraftStatusConfirmed, "confirmed"},
		{domain.AssistantDraftStatusRejected, "rejected"},
		{domain.AssistantDraftStatusStale, "stale"},
	}
	for _, tc := range cases {
		if string(tc.value) != tc.wire || !tc.value.Valid() {
			t.Errorf("invalid enum %q, want %q", tc.value, tc.wire)
		}
	}
	for _, invalid := range []domain.AssistantDraftStatus{"", "UNKNOWN", "not_registered"} {
		if invalid.Valid() {
			t.Errorf("accepted %q", invalid)
		}
	}
}
func TestSenderTypeValues(t *testing.T) {
	cases := []struct {
		value domain.SenderType
		wire  string
	}{
		{domain.SenderTypeAdmin, "admin"},
		{domain.SenderTypeMember, "member"},
		{domain.SenderTypeSystem, "system"},
	}
	for _, tc := range cases {
		if string(tc.value) != tc.wire || !tc.value.Valid() {
			t.Errorf("invalid enum %q, want %q", tc.value, tc.wire)
		}
	}
	for _, invalid := range []domain.SenderType{"", "UNKNOWN", "not_registered"} {
		if invalid.Valid() {
			t.Errorf("accepted %q", invalid)
		}
	}
}
func TestTargetTypeValues(t *testing.T) {
	cases := []struct {
		value domain.TargetType
		wire  string
	}{
		{domain.TargetTypeAdmin, "admin"},
		{domain.TargetTypeMember, "member"},
	}
	for _, tc := range cases {
		if string(tc.value) != tc.wire || !tc.value.Valid() {
			t.Errorf("invalid enum %q, want %q", tc.value, tc.wire)
		}
	}
	for _, invalid := range []domain.TargetType{"", "UNKNOWN", "not_registered"} {
		if invalid.Valid() {
			t.Errorf("accepted %q", invalid)
		}
	}
}
func TestOutboxTopicValues(t *testing.T) {
	cases := []struct {
		value domain.OutboxTopic
		wire  string
	}{
		{domain.OutboxTopicExportRevision, "export_revision"},
		{domain.OutboxTopicSSEBroadcast, "sse_broadcast"},
		{domain.OutboxTopicRuntimeWakeup, "runtime_wakeup"},
	}
	for _, tc := range cases {
		if string(tc.value) != tc.wire || !tc.value.Valid() {
			t.Errorf("invalid enum %q, want %q", tc.value, tc.wire)
		}
	}
	for _, invalid := range []domain.OutboxTopic{"", "UNKNOWN", "not_registered"} {
		if invalid.Valid() {
			t.Errorf("accepted %q", invalid)
		}
	}
}
func TestConsumerValues(t *testing.T) {
	cases := []struct {
		value domain.Consumer
		wire  string
	}{
		{domain.ConsumerExporter, "exporter"},
		{domain.ConsumerSSE, "sse"},
		{domain.ConsumerRuntimeWakeup, "runtime_wakeup"},
	}
	for _, tc := range cases {
		if string(tc.value) != tc.wire || !tc.value.Valid() {
			t.Errorf("invalid enum %q, want %q", tc.value, tc.wire)
		}
	}
	for _, invalid := range []domain.Consumer{"", "UNKNOWN", "not_registered"} {
		if invalid.Valid() {
			t.Errorf("accepted %q", invalid)
		}
	}
}
func TestIdempotencyStatusValues(t *testing.T) {
	cases := []struct {
		value domain.IdempotencyStatus
		wire  string
	}{
		{domain.IdempotencyStatusPending, "pending"},
		{domain.IdempotencyStatusCompleted, "completed"},
	}
	for _, tc := range cases {
		if string(tc.value) != tc.wire || !tc.value.Valid() {
			t.Errorf("invalid enum %q, want %q", tc.value, tc.wire)
		}
	}
	for _, invalid := range []domain.IdempotencyStatus{"", "UNKNOWN", "not_registered"} {
		if invalid.Valid() {
			t.Errorf("accepted %q", invalid)
		}
	}
}
func TestListKindValues(t *testing.T) {
	cases := []struct {
		value domain.ListKind
		wire  string
	}{
		{domain.ListProjects, "projects"},
		{domain.ListTasks, "tasks"},
		{domain.ListRevisions, "revisions"},
		{domain.ListSubmissions, "submissions"},
		{domain.ListRuns, "runs"},
		{domain.ListMembers, "members"},
		{domain.ListMessages, "messages"},
		{domain.ListDecisions, "decisions"},
	}
	for _, tc := range cases {
		if string(tc.value) != tc.wire || !tc.value.Valid() {
			t.Errorf("invalid enum %q, want %q", tc.value, tc.wire)
		}
	}
	for _, invalid := range []domain.ListKind{"", "UNKNOWN", "not_registered"} {
		if invalid.Valid() {
			t.Errorf("accepted %q", invalid)
		}
	}
}
func TestBusinessMutationKindValues(t *testing.T) {
	cases := []struct {
		value domain.BusinessMutationKind
		wire  string
	}{
		{domain.BusinessMutateProject, "project"},
		{domain.BusinessMutateProjectBinding, "projectBinding"},
		{domain.BusinessMutateProjectDoc, "projectDoc"},
		{domain.BusinessMutateRole, "role"},
		{domain.BusinessMutateAppointment, "appointment"},
		{domain.BusinessMutateTask, "task"},
		{domain.BusinessMutateTaskDraft, "taskDraft"},
		{domain.BusinessMutateMember, "member"},
		{domain.BusinessMutateQuotaPool, "quotaPool"},
		{domain.BusinessMutateUsageRecord, "usageRecord"},
		{domain.BusinessMutateAssistantPolicy, "assistantPolicy"},
		{domain.BusinessMutateAssistantDraft, "assistantDraft"},
		{domain.BusinessMutateMessage, "message"},
	}
	for _, tc := range cases {
		if string(tc.value) != tc.wire || !tc.value.Valid() {
			t.Errorf("invalid enum %q, want %q", tc.value, tc.wire)
		}
	}
	for _, invalid := range []domain.BusinessMutationKind{"", "UNKNOWN", "not_registered"} {
		if invalid.Valid() {
			t.Errorf("accepted %q", invalid)
		}
	}
}
func TestRuntimeMutationKindValues(t *testing.T) {
	cases := []struct {
		value domain.RuntimeMutationKind
		wire  string
	}{
		{domain.RuntimeMutateRun, "run"},
		{domain.RuntimeMutateRunEvent, "runEvent"},
		{domain.RuntimeMutateLease, "lease"},
		{domain.RuntimeMutateWorkdirLock, "workdirLock"},
		{domain.RuntimeMutateRuntimeAudit, "runtimeAudit"},
	}
	for _, tc := range cases {
		if string(tc.value) != tc.wire || !tc.value.Valid() {
			t.Errorf("invalid enum %q, want %q", tc.value, tc.wire)
		}
	}
	for _, invalid := range []domain.RuntimeMutationKind{"", "UNKNOWN", "not_registered"} {
		if invalid.Valid() {
			t.Errorf("accepted %q", invalid)
		}
	}
}

func TestTerminalStates(t *testing.T) {
	for _, tc := range []struct {
		state    domain.BusinessState
		terminal bool
	}{
		{domain.BusinessPublished, false}, {domain.BusinessSubmitted, false}, {domain.BusinessReviewing, false}, {domain.BusinessNeedsRevision, false}, {domain.BusinessAwaitingAcceptance, false}, {domain.BusinessAccepted, true}, {domain.BusinessCancelled, true}, {"", false},
	} {
		if tc.state.IsTerminal() != tc.terminal {
			t.Errorf("business %q", tc.state)
		}
	}
	for _, tc := range []struct {
		state    domain.RunState
		terminal bool
	}{
		{domain.RunQueued, false}, {domain.RunStarting, false}, {domain.RunRunning, false}, {domain.RunBlocked, false}, {domain.RunStopping, false}, {domain.RunExited, true}, {domain.RunFailed, true}, {domain.RunUnknown, false}, {"", false},
	} {
		if tc.state.IsTerminal() != tc.terminal {
			t.Errorf("run %q", tc.state)
		}
	}
	for _, tc := range []struct {
		state    domain.TaskDraftStatus
		terminal bool
	}{
		{domain.TaskDraftStatusEditing, false}, {domain.TaskDraftStatusPublished, true}, {domain.TaskDraftStatusDiscarded, true}, {"", false},
	} {
		if tc.state.IsTerminal() != tc.terminal {
			t.Errorf("draft %q", tc.state)
		}
	}
	for _, tc := range []struct {
		state    domain.AssistantDraftStatus
		terminal bool
	}{
		{domain.AssistantDraftStatusPendingConfirm, false}, {domain.AssistantDraftStatusConfirmed, true}, {domain.AssistantDraftStatusRejected, true}, {domain.AssistantDraftStatusStale, true}, {"", false},
	} {
		if tc.state.IsTerminal() != tc.terminal {
			t.Errorf("assistant %q", tc.state)
		}
	}
	if domain.IdempotencyStatusPending.IsTerminal() || !domain.IdempotencyStatusCompleted.IsTerminal() || domain.IdempotencyStatus("").IsTerminal() {
		t.Fatal("idempotency terminal mismatch")
	}
}
