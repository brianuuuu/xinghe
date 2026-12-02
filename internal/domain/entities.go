package domain

import (
	"encoding/json"
	"time"
)

type Project struct {
	Goal              string
	Background        string
	ArchiveReason     string
	SharedDocs        []FixedRef
	ID                ProjectID
	Name              string
	Archived          bool
	IsInbox           bool
	CurrentRevisionID RevisionID
	CurrentRevision   int64
	CreatedAt         time.Time
	UpdatedAt         time.Time
}
type ProjectBinding struct {
	ProjectID        ProjectID
	LocalWorkdir     string
	CanonicalWorkdir string
	ExcludeRules     []string
	Version          int64
	UpdatedAt        time.Time
}
type ProjectDoc struct {
	Body              string
	ArtifactRefs      []ArtifactRef
	ID                string
	ProjectID         ProjectID
	Name              string
	CurrentRevisionID RevisionID
	CurrentRevision   int64
	Archived          bool
}
type Role struct {
	Responsibilities  string
	Principles        string
	Boundaries        string
	ID                RoleID
	Name              string
	CurrentRevisionID RevisionID
	CurrentRevision   int64
	Archived          bool
}
type Appointment struct {
	ID                AppointmentID
	MemberID          MemberID
	RoleID            RoleID
	RoleRevisionID    RevisionID
	CurrentRevisionID RevisionID
	CurrentRevision   int64
	Responsibilities  string
	Methods           string
	Boundaries        string
	IssuedBy          PrincipalID
	RevokedAt         *time.Time
}
type Member struct {
	ID             MemberID
	Name           string
	Harness        Harness
	Model          string
	QuotaPoolID    QuotaPoolID
	DefaultRoleID  RoleID
	Capabilities   []string
	CLIConfig      CLIConfig
	CanBeAssistant bool
	Enabled        bool
	Version        int64
}
type QuotaPool struct {
	ID           QuotaPoolID
	Name         string
	Provider     string
	Kind         QuotaPoolKind
	Unit         string
	LimitValue   *float64
	UsedValue    *float64
	Measurement  QuotaMeasurement
	WindowStart  *time.Time
	ResetAt      *time.Time
	CalibratedAt *time.Time
	Version      int64
	Archived     bool
}
type UsageRecord struct {
	ID        string
	PoolID    QuotaPoolID
	MemberID  MemberID
	RunID     RunID
	CauseID   string
	Kind      UsageRecordKind
	Amount    *float64
	Unit      string
	Evidence  []FixedRef
	CreatedAt time.Time
}
type TaskDraft struct {
	ID             TaskDraftID
	ProjectID      ProjectID
	ParentTaskID   TaskID
	TaskID         TaskID
	BaseRevisionID RevisionID
	Draft          TaskDocument
	RawMarkdown    string
	Version        int64
	Status         TaskDraftStatus
	CreatedBy      PrincipalID
	UpdatedAt      time.Time
}
type AssistantPolicy struct {
	MemberID              MemberID
	AppointmentRevisionID RevisionID
	Level                 AssistantLevel
	Version               int64
	UpdatedAt             time.Time
}
type AssistantDraft struct {
	ID                DecisionID
	TaskID            TaskID
	RunID             RunID
	MemberID          MemberID
	PolicyVersion     int64
	Kind              AssistantDraftKind
	Status            AssistantDraftStatus
	Action            DirectiveKind
	Intent            string `json:",omitempty"`
	Questions         []string
	Payload           json.RawMessage   `json:",omitempty"`
	PartialFields     json.RawMessage   `json:",omitempty"`
	Answers           map[string]string `json:",omitempty"`
	TaskProposal      *TaskDocument
	DirectiveProposal *Message
	BaseRefs          []VersionExpectation
	Version           int64
	ConfirmedChangeID ChangeID
	CreatedAt         time.Time
	ResolvedAt        *time.Time
}
type Message struct {
	ID         MessageID
	TaskID     TaskID
	SenderType SenderType
	SenderID   string
	TargetType TargetType
	TargetID   string
	// Exactly one of Directive or Report is used, according to sender direction.
	Directive DirectiveKind
	Report    ReportKind
	Body      string
	Refs      []FixedRef
	RunID     RunID
	ChangeID  ChangeID
	CreatedAt time.Time
}
type RunEvent struct {
	RunID             RunID
	Seq               int64
	Kind              ReportKind
	TaskID            TaskID
	MemberID          MemberID
	LeaseEpoch        int64
	ServiceGeneration int64
	TargetType        TargetType
	TargetID          string
	Body              string
	Refs              []FixedRef
	OccurredAt        time.Time
	ContentSHA256     string
	ReceivedAt        time.Time
}
type Lease struct {
	TaskID            TaskID
	RunID             RunID
	MemberID          MemberID
	Epoch             int64
	ServiceGeneration int64
	ExpiresAt         *time.Time
}
type WorkdirLock struct {
	CanonicalWorkdir  string
	RunID             RunID
	Epoch             int64
	ServiceGeneration int64
	AcquiredAt        *time.Time
	ReleasedAt        *time.Time
}
type RuntimeAudit struct {
	ID          AuditID
	RunID       RunID
	PrincipalID PrincipalID
	Action      string
	SubjectID   string
	Details     RuntimeAuditDetails
	CreatedAt   time.Time
}
type RuntimeAuditDetails struct {
	Probe                   *CLICapabilities
	Code                    ErrorCode `json:"code,omitempty"`
	Message                 string
	Evidence                []FixedRef
	Process                 *ProcessHandle
	RepairAttempt           int    `json:"attempt,omitempty"`
	OutputSHA256            string `json:"output_sha256,omitempty"`
	OutputBytes             int    `json:"output_bytes,omitempty"`
	ContextManifestHash     string `json:"context_manifest_hash,omitempty"`
	TokenEstimate           int    `json:"token_estimate,omitempty"`
	TokenBudget             int    `json:"token_budget,omitempty"`
	TrimmedHistoryCount     int    `json:"trimmed_history_count,omitempty"`
	ExcludedForeignMessages int    `json:"excluded_foreign_messages,omitempty"`
}
