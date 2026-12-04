package store

import (
	"context"
	"io"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
)

// TxStore owns transaction lifetime. Callbacks run synchronously, must not retain
// repositories or perform filesystem/network/CLI work, and must not nest writes.
type TxStore interface {
	View(context.Context, func(ReadRepository) error) error
	Transact(context.Context, domain.CommandContext, func(TxRepository) error) (domain.CommitResult, error)
}
type ReadRepository interface {
	AdminCredentialHashes() ([]string, error)
	SubmissionByRun(domain.RunID) (*domain.Submission, error)
	WorkdirLock(string) (*domain.WorkdirLock, error)
	RunEvent(domain.RunID, int64) (*domain.RunEvent, error)
	RuntimeAuditExists(domain.AuditID) (bool, error)
	ServiceGeneration() (int64, error)
	TaskOpenRunState(domain.TaskID) (domain.RunState, error)
	ProjectBinding(domain.ProjectID) (*domain.ProjectBinding, error)
	ProjectHasOpenRuns(domain.ProjectID) (bool, error)
	Task(domain.TaskID) (domain.Task, error)
	Revision(domain.RevisionID) (domain.Revision, error)
	Submission(domain.SubmissionID) (domain.Submission, error)
	Run(domain.RunID) (domain.Run, error)
	Authority(domain.AuthorityQuery) (domain.AuthoritySnapshot, error)
	List(domain.ListQuery) (domain.Page, error)
	QuotaPool(domain.QuotaPoolID) (domain.QuotaPool, error)
	ReservedQuota(domain.QuotaPoolID) (float64, error)
	UsageByCause(string) (*domain.UsageRecord, error)
	CountDecisions(domain.ProjectID, domain.TaskID, domain.AssistantDraftStatus) (int, error)
	RunTrace(domain.RunID) (*domain.RunTrace, error)
	ListRunTracesByTask(domain.TaskID) ([]domain.RunTrace, error)
	TaskWorkflow(domain.TaskID) (*domain.TaskWorkflow, error)
}
type TxRepository interface {
	ReadRepository
	CheckFence(domain.Fence) error
	CheckVersions([]domain.VersionExpectation) error
	AppendRevision(domain.Revision) error
	AppendSubmission(domain.Submission) error
	ApplyBusiness(domain.BusinessMutation) error
	ApplyRuntime(domain.RuntimeMutation) error
	AppendChange(domain.Change) error
	AppendOutbox(domain.OutboxEvent) error
	SaveRunTrace(domain.RunTrace) error
	SaveTaskWorkflow(domain.TaskWorkflow) error
	SetInquirySummary(domain.InquirySummary)
	SetDecisionResult(domain.AssistantDraft, domain.ErrorCode)
	SetAssistantPolicyResult(domain.AssistantPolicy, int)
	SetQuotaPoolResult(domain.QuotaPool, string)
}
type ObjectStore interface {
	PutVerified(context.Context, io.Reader, domain.ObjectExpectation) (domain.ObjectRef, error)
	OpenVerified(context.Context, domain.ObjectRef) (io.ReadCloser, error)
}
type OutboxStore interface {
	Cursor(context.Context, domain.Consumer) (int64, error)
	ReadAfter(context.Context, domain.Consumer, int64, int) ([]domain.OutboxEvent, error)
	Ack(context.Context, domain.Consumer, int64, int64) error
}

var _ TxStore = (*DB)(nil)
var _ OutboxStore = (*DB)(nil)

// SessionStore exposes hashes and fixed metadata queries, never SQL handles.
type SessionStore interface {
	CreateAdminSession(context.Context, AdminSession) error
	VerifyAdminSession(context.Context, string, time.Time) (AdminSession, error)
	RevokeAdminSession(context.Context, domain.SessionID, time.Time) (time.Time, error)
	RevokeAdminSessionCommand(context.Context, domain.SessionID, time.Time, domain.CommandContext) (time.Time, error)
	ReadAtSeq(context.Context) (int64, error)
	InitCompletedAt(context.Context) (time.Time, error)
	DataFormatVersion(context.Context) (string, error)
	ServiceGeneration(context.Context) (int64, error)
}

var _ SessionStore = (*DB)(nil)

// BackupStore is the only server-facing backup capability; no SQL is exposed.
type BackupStore interface {
	ListBackups(context.Context) ([]BackupJob, error)
	GetBackup(context.Context, string) (BackupJob, error)
	RequestBackup(context.Context, domain.CommandContext, string) (BackupJob, error)
	RestoreBackupCommand(context.Context, domain.CommandContext, string, string, bool) (RestoreResult, error)
}

var _ BackupStore = (*BackupManager)(nil)
