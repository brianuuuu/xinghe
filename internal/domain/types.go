// Package domain defines core business types and constants shared across Xinghe.
package domain

// BusinessState is the authoritative formal task stage stored in SQLite.
type BusinessState string

const (
	BusinessPublished          BusinessState = "published"
	BusinessSubmitted          BusinessState = "submitted"
	BusinessReviewing          BusinessState = "reviewing"
	BusinessNeedsRevision      BusinessState = "needs_revision"
	BusinessAwaitingAcceptance BusinessState = "awaiting_acceptance"
	BusinessAccepted           BusinessState = "accepted"
	BusinessCancelled          BusinessState = "cancelled"
)

// RunState is the authoritative runtime execution state stored in SQLite.
type RunState string

const (
	RunQueued   RunState = "queued"
	RunStarting RunState = "starting"
	RunRunning  RunState = "running"
	RunBlocked  RunState = "blocked"
	RunStopping RunState = "stopping"
	RunExited   RunState = "exited"
	RunFailed   RunState = "failed"
	RunUnknown  RunState = "unknown"
)

// AssistantLevel controls how much autonomy the swappable Admin Assistant has.
type AssistantLevel string

const (
	AssistantL1DraftOnly    AssistantLevel = "L1" // Default in v1: human confirms all formal actions
	AssistantL2PlannedFlow  AssistantLevel = "L2" // Auto-route pre-approved handoffs & routine wakes
	AssistantL3HighAutonomy AssistantLevel = "L3" // Future: rule-based loops, human handles final accept
)

// DirectiveKind enumerates the 6 Admin -> Member message directives (with static vs wake inquire).
type DirectiveKind string

const (
	DirectiveAssign        DirectiveKind = "assign"
	DirectiveInquireStatic DirectiveKind = "inquire_static"
	DirectiveInquireWake   DirectiveKind = "inquire_wake"
	DirectiveSupplement    DirectiveKind = "supplement"
	DirectiveReturn        DirectiveKind = "return"
	DirectiveCancel        DirectiveKind = "cancel"
)

// ReportKind enumerates the 3 Member -> Admin report types.
type ReportKind string

const (
	ReportDeliver   ReportKind = "deliver"
	ReportProgress  ReportKind = "report"
	ReportHelpBlock ReportKind = "help_block"
)

type DocType string

const (
	DocTypeProject     DocType = "project"
	DocTypeProjectDoc  DocType = "project_doc"
	DocTypeRole        DocType = "role"
	DocTypeAppointment DocType = "appointment"
	DocTypeTask        DocType = "task"
	DocTypeReviewTask  DocType = "review_task"
	DocTypeReport      DocType = "report"
)

type TaskKind string

const (
	TaskKindExecution  TaskKind = "execution"
	TaskKindReview     TaskKind = "review"
	TaskKindGroup      TaskKind = "group"
	TaskKindAcceptance TaskKind = "acceptance"
)

type TaskDraftStatus string

const (
	TaskDraftStatusEditing   TaskDraftStatus = "editing"
	TaskDraftStatusPublished TaskDraftStatus = "published"
	TaskDraftStatusDiscarded TaskDraftStatus = "discarded"
)

type RunPurpose string

const (
	RunPurposeExecute RunPurpose = "execute"
	RunPurposeReview  RunPurpose = "review"
	RunPurposeInquire RunPurpose = "inquire"
	RunPurposeDraft   RunPurpose = "draft"
)

type SubmissionOutcome string

const (
	SubmissionOutcomeCompleted SubmissionOutcome = "completed"
	SubmissionOutcomeBlocked   SubmissionOutcome = "blocked"
	SubmissionOutcomeFailed    SubmissionOutcome = "failed"
)

type Harness string

const (
	HarnessCodex       Harness = "codex"
	HarnessAntigravity Harness = "antigravity"
)

type QuotaPoolKind string

const (
	QuotaPoolKindWindow QuotaPoolKind = "window"
	QuotaPoolKindBudget QuotaPoolKind = "budget"
)

type QuotaMeasurement string

const (
	QuotaMeasurementUnknown    QuotaMeasurement = "unknown"
	QuotaMeasurementEstimated  QuotaMeasurement = "estimated"
	QuotaMeasurementCalibrated QuotaMeasurement = "calibrated"
	QuotaMeasurementReported   QuotaMeasurement = "reported"
)

type UsageRecordKind string

const (
	UsageRecordKindEstimate    UsageRecordKind = "estimate"
	UsageRecordKindReport      UsageRecordKind = "report"
	UsageRecordKindCalibration UsageRecordKind = "calibration"
)

type AssistantDraftKind string

const (
	AssistantDraftKindNeedClarification AssistantDraftKind = "need_clarification"
	AssistantDraftKindActionProposal    AssistantDraftKind = "action_proposal"
)

type AssistantDraftStatus string

const (
	AssistantDraftStatusPendingConfirm AssistantDraftStatus = "pending_confirm"
	AssistantDraftStatusConfirmed      AssistantDraftStatus = "confirmed"
	AssistantDraftStatusRejected       AssistantDraftStatus = "rejected"
	AssistantDraftStatusStale          AssistantDraftStatus = "stale"
)

type SenderType string

const (
	SenderTypeAdmin  SenderType = "admin"
	SenderTypeMember SenderType = "member"
	SenderTypeSystem SenderType = "system"
)

type TargetType string

const (
	TargetTypeAdmin  TargetType = "admin"
	TargetTypeMember TargetType = "member"
)

type OutboxTopic string

const (
	OutboxTopicExportRevision OutboxTopic = "export_revision"
	OutboxTopicSSEBroadcast   OutboxTopic = "sse_broadcast"
	OutboxTopicRuntimeWakeup  OutboxTopic = "runtime_wakeup"
)

type Consumer string

const (
	ConsumerExporter      Consumer = "exporter"
	ConsumerSSE           Consumer = "sse"
	ConsumerRuntimeWakeup Consumer = "runtime_wakeup"
)

type IdempotencyStatus string

const (
	IdempotencyStatusPending   IdempotencyStatus = "pending"
	IdempotencyStatusCompleted IdempotencyStatus = "completed"
)

func (v BusinessState) Valid() bool {
	switch v {
	case BusinessPublished, BusinessSubmitted, BusinessReviewing, BusinessNeedsRevision, BusinessAwaitingAcceptance, BusinessAccepted, BusinessCancelled:
		return true
	default:
		return false
	}
}

func (v RunState) Valid() bool {
	switch v {
	case RunQueued, RunStarting, RunRunning, RunBlocked, RunStopping, RunExited, RunFailed, RunUnknown:
		return true
	default:
		return false
	}
}

func (v AssistantLevel) Valid() bool {
	switch v {
	case AssistantL1DraftOnly, AssistantL2PlannedFlow, AssistantL3HighAutonomy:
		return true
	default:
		return false
	}
}

func (v DirectiveKind) Valid() bool {
	switch v {
	case DirectiveAssign, DirectiveInquireStatic, DirectiveInquireWake, DirectiveSupplement, DirectiveReturn, DirectiveCancel:
		return true
	default:
		return false
	}
}

func (v ReportKind) Valid() bool {
	switch v {
	case ReportDeliver, ReportProgress, ReportHelpBlock:
		return true
	default:
		return false
	}
}

func (v DocType) Valid() bool {
	switch v {
	case DocTypeProject, DocTypeProjectDoc, DocTypeRole, DocTypeAppointment, DocTypeTask, DocTypeReviewTask, DocTypeReport:
		return true
	default:
		return false
	}
}

func (v TaskKind) Valid() bool {
	switch v {
	case TaskKindExecution, TaskKindReview, TaskKindGroup, TaskKindAcceptance:
		return true
	default:
		return false
	}
}

func (v TaskDraftStatus) Valid() bool {
	switch v {
	case TaskDraftStatusEditing, TaskDraftStatusPublished, TaskDraftStatusDiscarded:
		return true
	default:
		return false
	}
}

func (v RunPurpose) Valid() bool {
	switch v {
	case RunPurposeExecute, RunPurposeReview, RunPurposeInquire, RunPurposeDraft:
		return true
	default:
		return false
	}
}

func (v SubmissionOutcome) Valid() bool {
	switch v {
	case SubmissionOutcomeCompleted, SubmissionOutcomeBlocked, SubmissionOutcomeFailed:
		return true
	default:
		return false
	}
}

func (v Harness) Valid() bool {
	switch v {
	case HarnessCodex, HarnessAntigravity:
		return true
	default:
		return false
	}
}

func (v QuotaPoolKind) Valid() bool {
	switch v {
	case QuotaPoolKindWindow, QuotaPoolKindBudget:
		return true
	default:
		return false
	}
}

func (v QuotaMeasurement) Valid() bool {
	switch v {
	case QuotaMeasurementUnknown, QuotaMeasurementEstimated, QuotaMeasurementCalibrated, QuotaMeasurementReported:
		return true
	default:
		return false
	}
}

func (v UsageRecordKind) Valid() bool {
	switch v {
	case UsageRecordKindEstimate, UsageRecordKindReport, UsageRecordKindCalibration:
		return true
	default:
		return false
	}
}

func (v AssistantDraftKind) Valid() bool {
	switch v {
	case AssistantDraftKindNeedClarification, AssistantDraftKindActionProposal:
		return true
	default:
		return false
	}
}

func (v AssistantDraftStatus) Valid() bool {
	switch v {
	case AssistantDraftStatusPendingConfirm, AssistantDraftStatusConfirmed, AssistantDraftStatusRejected, AssistantDraftStatusStale:
		return true
	default:
		return false
	}
}

func (v SenderType) Valid() bool {
	switch v {
	case SenderTypeAdmin, SenderTypeMember, SenderTypeSystem:
		return true
	default:
		return false
	}
}

func (v TargetType) Valid() bool {
	switch v {
	case TargetTypeAdmin, TargetTypeMember:
		return true
	default:
		return false
	}
}

func (v OutboxTopic) Valid() bool {
	switch v {
	case OutboxTopicExportRevision, OutboxTopicSSEBroadcast, OutboxTopicRuntimeWakeup:
		return true
	default:
		return false
	}
}

func (v Consumer) Valid() bool {
	switch v {
	case ConsumerExporter, ConsumerSSE, ConsumerRuntimeWakeup:
		return true
	default:
		return false
	}
}

func (v IdempotencyStatus) Valid() bool {
	switch v {
	case IdempotencyStatusPending, IdempotencyStatusCompleted:
		return true
	default:
		return false
	}
}

func (v BusinessState) IsTerminal() bool { return v == BusinessAccepted || v == BusinessCancelled }

// Unknown retains locks until process identity is verified; it is not terminal.
func (v RunState) IsTerminal() bool { return v == RunExited || v == RunFailed }
func (v TaskDraftStatus) IsTerminal() bool {
	return v == TaskDraftStatusPublished || v == TaskDraftStatusDiscarded
}
func (v AssistantDraftStatus) IsTerminal() bool {
	return v == AssistantDraftStatusConfirmed || v == AssistantDraftStatusRejected || v == AssistantDraftStatusStale
}
func (v IdempotencyStatus) IsTerminal() bool { return v == IdempotencyStatusCompleted }
