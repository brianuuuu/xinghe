package domain

import "time"

// IDs are opaque server-generated identities, not paths or mutable names.
type ProjectID string
type TaskID string
type TaskDraftID string
type RevisionID string
type SubmissionID string
type RunID string
type MemberID string
type RoleID string
type AppointmentID string
type QuotaPoolID string
type MessageID string
type DecisionID string
type ChangeID string
type AuditID string
type SessionID string
type PrincipalID string

type ObjectRef struct {
	SHA256    string `yaml:"sha256"`
	Size      int64  `yaml:"size"`
	MediaType string `yaml:"media_type"`
}
type ObjectExpectation struct {
	SHA256    string
	Size      int64
	MediaType string
}

// FixedRef identifies immutable input material; exactly one identity is selected.
type FixedRef struct {
	RevisionID   RevisionID   `yaml:"revision_id"`
	SubmissionID SubmissionID `yaml:"submission_id"`
	ObjectHash   string       `yaml:"object_hash"`
}
type VersionExpectation struct {
	// Target selects non-document versioned entities; empty uses DocType/DocID.
	Target          VersionTarget
	Version         int64
	DocType         DocType
	DocID           string
	RevisionID      RevisionID
	CurrentRevision int64
	SpecRevision    int64
	SubmissionID    SubmissionID
}

type VersionTarget string

const (
	VersionTaskDraft       VersionTarget = "task_draft"
	VersionProjectBinding  VersionTarget = "project_binding"
	VersionMember          VersionTarget = "member"
	VersionQuotaPool       VersionTarget = "quota_pool"
	VersionAssistantPolicy VersionTarget = "assistant_policy"
	VersionAssistantDraft  VersionTarget = "assistant_draft"
)

// Fence carries task lease fencing or taskless assistant authorization fencing.
// Taskless assistant drafts use PolicyVersion, AuthorizationChangeID and ServiceGeneration.
type Fence struct {
	PolicyVersion         int64
	AuthorizationChangeID ChangeID
	TaskID                TaskID
	RunID                 RunID
	MemberID              MemberID
	TaskRevisionID        RevisionID
	SpecRevision          int64
	AppointmentRevisionID RevisionID
	LeaseEpoch            int64
	ServiceGeneration     int64
	InputRefs             []FixedRef
	TargetSubmissionID    SubmissionID
	BindingVersion        int64
}

// PermissionSnapshot is trusted server context, never accepted from a Candidate.
// The transaction must recheck it against current authority.
type PermissionSnapshot struct {
	PrincipalID       PrincipalID
	SessionID         SessionID
	IsAdmin           bool
	ServiceGeneration int64
	ExpiresAt         time.Time
}
type CommandContext struct {
	PrincipalID      PrincipalID
	Permissions      PermissionSnapshot
	IdempotencyKey   string
	RequestSHA256    string
	ExpectedVersions []VersionExpectation
}
type CommitResult struct {
	ProbeID      string
	Probe        *CLICapabilities
	EntityID     string
	RunID        RunID
	ChangeID     ChangeID
	RevisionIDs  []RevisionID
	DraftIDs     []TaskDraftID `json:",omitempty"`
	SubmissionID SubmissionID
	OutboxSeq    int64
	MessageID    MessageID       `json:",omitempty"`
	Summary      *InquirySummary `json:",omitempty"`
	// Persist stop diagnostics with the idempotent command response.
	StopRunIDs       []RunID
	RunStopStatus    string
	Decision         *AssistantDraft  `json:",omitempty"`
	DecisionConflict ErrorCode        `json:",omitempty"`
	AssistantPolicy  *AssistantPolicy `json:",omitempty"`
	StaleDecisions   int              `json:",omitempty"`
	QuotaPool        *QuotaPool       `json:",omitempty"`
	UsageRecordID    string           `json:",omitempty"`
}

type InquirySummary struct {
	BusinessState        BusinessState
	RevisionID           RevisionID
	CurrentRevision      int64
	SpecRevision         int64
	ActiveSubmissionID   SubmissionID
	ClarificationPending bool
	BlockReason          string
	LatestRunID          RunID
	LatestRunState       RunState
	LatestProgress       *Message
	Text                 string
}
type CheckResult struct{ Name, Status, Evidence string }
type ArtifactRef struct {
	Path   string    `yaml:"path"`
	Object ObjectRef `yaml:"object"`
}
type FilterPolicy struct {
	EngineVersion   string
	CaseInsensitive bool
	RootIdentity    RootIdentity
	PolicyHash      string
	HardExcludes    []string
	SensitiveRules  []string
	Mode            string
	BindingVersion  int64
	ExcludeRules    []string
	GitignoreRefs   []ArtifactRef
	MaxFiles        int64
	MaxFileBytes    int64
	MaxTotalBytes   int64
	MaxDuration     time.Duration
}

type RootIdentity struct {
	Path   string `json:"path"`
	Device string `json:"device"`
	FileID string `json:"file_id"`
}

// Candidate contains untrusted output plus adapter-collected evidence, never
// principal, permissions, authorization keys, or administrator confirmation.
type Candidate struct {
	SchemaVersion         int
	RunID                 RunID
	TaskID                TaskID
	MemberID              MemberID
	TaskRevisionID        RevisionID
	SpecRevision          int64
	AppointmentRevisionID RevisionID
	LeaseEpoch            int64
	ServiceGeneration     int64
	InputRefs             []FixedRef
	TargetSubmissionID    SubmissionID
	BindingVersion        int64
	Outcome               SubmissionOutcome
	Report                ArtifactRef
	Artifacts             []ArtifactRef
	Summary               string
	Checks                []CheckResult
	BlockReason           string
	BlockEvidenceRefs     []FixedRef
	FilterPolicy          FilterPolicy
	BaseSnapshotHash      string
	ResultSnapshotHash    string
	PatchObjectHash       string
	ObservedGitHead       string
	ExitCode              *int
	ProcessTreeStopped    bool
}
type CLIConfig struct {
	Harness         Harness
	Executable      string
	Args            []string
	Model           string
	ReasoningEffort string
	CredentialRef   string
	RoleTitle       string
	RolePrompt      string
	IsOrchestrator  bool
}
type ReasoningEffortOption struct {
	Effort      string
	Description string
}
type HarnessModel struct {
	ID                     string
	DisplayName            string
	Description            string
	DefaultReasoningEffort string
	ReasoningEfforts       []ReasoningEffortOption
}
type QuotaWindow struct {
	Name             string
	UsedPercent      float64
	RemainingPercent float64
	WindowSeconds    int64
	ResetAt          *time.Time
}
type HarnessQuota struct {
	Source        string
	AccountLabel  string
	PlanType      string
	HasCredits    bool
	Unlimited     bool
	CreditBalance string
	LimitReached  bool
	Windows       []QuotaWindow
	ObservedAt    *time.Time
	Error         string
}
type HarnessSnapshot struct {
	Harness      Harness
	CLIVersion   string
	Available    bool
	Models       []HarnessModel
	ModelsSource string
	ModelsError  string
	Quota        HarnessQuota
	SyncedAt     *time.Time
}

type FlowMode string

const (
	FlowModeStep       FlowMode = "step"
	FlowModeAuto       FlowMode = "auto"
	FlowModeAutoCommit FlowMode = "auto_commit"
)

func (m FlowMode) Valid() bool {
	return m == FlowModeStep || m == FlowModeAuto || m == FlowModeAutoCommit
}

type RunTrace struct {
	RunID            RunID
	TaskID           TaskID
	TriggerMessageID MessageID
	MemberID         MemberID
	Harness          Harness
	Model            string
	ReasoningEffort  string
	RoleTitle        string
	RolePrompt       string
	CommandArgv      []string
	PromptText       string
	Workdir          string
	GitDiffStat      string
	GitDiffPatch     string
	GitCommitSHA     string
	ReportRevisionID RevisionID
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

type TaskWorkflow struct {
	TaskID               TaskID
	FlowMode             FlowMode
	OrchestratorMemberID MemberID
	WorkerMemberID       MemberID
	ReviewerMemberID     MemberID
	MaxRevisions         int
	RevisionCount        int
	CurrentPhase         string
	StatusNote           string
	UpdatedAt            time.Time
}

type StreamEntry struct {
	Seq    int    `json:"seq"`
	Stream string `json:"stream"`
	Kind   string `json:"kind"`
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
}
type CLICapabilities struct {
	Harness          Harness
	Version          string
	NativeExecutable string
	NativeArgs       []string
	Models           []string
	SupportsSchema   bool
	SupportsStdin    bool
}
type RunSpec struct {
	LogDir                 string
	RunID                  RunID
	Purpose                RunPurpose
	Fence                  Fence
	CLI                    CLIConfig
	DraftDir               string
	Workdir                string
	ReadOnly               bool
	ContextRefs            []FixedRef
	FileScope              []string
	FilterPolicy           FilterPolicy
	ContextForbiddenValues []string `json:"-"`
}

// CreationTime and JobID prevent PID-reuse from identifying the wrong process.
type ProcessHandle struct {
	PID               int
	CreationTime      time.Time
	JobID             string
	NativeExecutable  string
	ServiceGeneration int64
}

// ConfirmedStopped=false requires unknown state and retention of directory locks.
type StopResult struct {
	ConfirmedStopped bool
	ExitCode         *int
	Reason           string
}
type CLIOutput struct {
	Stdout     []byte
	Stderr     []byte
	ResultJSON []byte
	ExitCode   *int
	Process    ProcessHandle
	Stop       StopResult
}
type Task struct {
	ID                    TaskID
	ProjectID             ProjectID
	ParentTaskID          TaskID
	Kind                  TaskKind
	Title                 string
	OwnerMemberID         MemberID
	AppointmentRevisionID RevisionID
	BusinessState         BusinessState
	CurrentRevisionID     RevisionID
	CurrentRevision       int64
	SpecRevision          int64
	DependsOn             []TaskID
	FileScope             []string
	Inputs                []FixedRef
	TargetSubmissionID    SubmissionID
	ActiveSubmissionID    SubmissionID
	ClarificationPending  bool
	BlockReason           string
	BlockEvidenceRefs     []FixedRef
	CreatedAt             time.Time
	UpdatedAt             time.Time
}

// RevisionContent is a named union of document content, not an arbitrary JSON write.
type RevisionContent struct {
	Project     *Project
	ProjectDoc  *ProjectDoc
	Role        *Role
	Appointment *Appointment
	Task        *TaskDocument
	Report      *ReportDocument
}
type TaskDocument struct {
	Task               Task
	Goal               string
	AssignmentReason   string
	AcceptanceCriteria []string
	Summary            string
	Presentation       TaskPresentation
}
type ReportDocument struct {
	TaskID    TaskID
	RunID     RunID
	Outcome   SubmissionOutcome
	Summary   string
	Checks    []CheckResult
	Artifacts []ArtifactRef
}
type Revision struct {
	ID               RevisionID
	DocType          DocType
	DocID            string
	RevNum           int64
	Structured       RevisionContent
	RawMarkdown      string
	ContentSHA256    string
	ParentRevisionID RevisionID
	SpecRevision     int64
	ChangeID         ChangeID
	CreatedAt        time.Time
}
type Submission struct {
	ID                    SubmissionID
	TaskID                TaskID
	TaskRevisionID        RevisionID
	SpecRevision          int64
	AppointmentRevisionID RevisionID
	RunID                 RunID
	MemberID              MemberID
	LeaseEpoch            int64
	Outcome               SubmissionOutcome
	InputRefs             []FixedRef
	ReportRevisionID      RevisionID
	ArtifactRefs          []ArtifactRef
	FilterPolicy          FilterPolicy
	BaseSnapshotHash      string
	ResultSnapshotHash    string
	PatchObjectHash       string
	ObservedGitHead       string
	SubmittedBy           PrincipalID
	ChangeID              ChangeID
	CreatedAt             time.Time
}

const MaxAssistantDraftBytes = 256 << 10

type AssistantDraftRequest struct {
	Intent   string
	BaseRefs []VersionExpectation
}

type Run struct {
	ID                    RunID
	TaskID                TaskID
	MemberID              MemberID
	Purpose               RunPurpose
	State                 RunState
	AuthorizationChangeID ChangeID
	AuthorizationKey      string
	PolicyVersion         int64
	DraftRequest          *AssistantDraftRequest
	QuotaPoolID           QuotaPoolID
	QuotaEstimate         *float64
	TaskRevisionID        RevisionID
	SpecRevision          int64
	AppointmentRevisionID RevisionID
	LeaseEpoch            int64
	ServiceGeneration     int64
	ContextRefs           []FixedRef
	FilterPolicy          FilterPolicy
	BaseSnapshotHash      string
	ResultSnapshotHash    string
	ProcessIdentity       *ProcessHandle
	StopRequestedAt       *time.Time
	ExitCode              *int
	LastErrorCode         ErrorCode
	CreatedAt             time.Time
	StartedAt             *time.Time
	EndedAt               *time.Time
}
type Change struct {
	ID            ChangeID
	PrincipalID   PrincipalID
	Action        string
	EntityType    DocType
	EntityID      string
	BeforeRefs    []FixedRef
	AfterRefs     []FixedRef
	Reason        string
	RequestSHA256 string
	CreatedAt     time.Time
}
type OutboxPayload struct {
	ChangeID          ChangeID
	RevisionID        RevisionID
	SubmissionID      SubmissionID
	RunID             RunID
	AuditID           AuditID
	ServiceGeneration int64
	Revision          int64
}
type OutboxEvent struct {
	Seq           int64
	CauseID       string
	Topic         OutboxTopic
	EventType     string
	AggregateType string
	AggregateID   string
	Payload       OutboxPayload
	CreatedAt     time.Time
}
type AuthorityQuery struct {
	TaskDraftID   TaskDraftID
	PrincipalID   PrincipalID
	SessionID     SessionID
	TaskID        TaskID
	RunID         RunID
	MemberID      MemberID
	AppointmentID AppointmentID
	DecisionID    DecisionID
}
type AuthoritySnapshot struct {
	TaskDraft       *TaskDraft
	Permissions     PermissionSnapshot
	Task            *Task
	Run             *Run
	Member          *Member
	Appointment     *Appointment
	AssistantPolicy AssistantPolicy
	Decision        *AssistantDraft
	Lease           *Lease
	Binding         *ProjectBinding
	QuotaPool       *QuotaPool
	ReadAtSeq       int64
}

type ListKind string

const (
	ListProjectDocs  ListKind = "project_docs"
	ListRoles        ListKind = "roles"
	ListAppointments ListKind = "appointments"
	ListTaskDrafts   ListKind = "task_drafts"
	ListProjects     ListKind = "projects"
	ListTasks        ListKind = "tasks"
	ListRevisions    ListKind = "revisions"
	ListSubmissions  ListKind = "submissions"
	ListRuns         ListKind = "runs"
	ListMembers      ListKind = "members"
	ListMessages     ListKind = "messages"
	ListDecisions    ListKind = "decisions"
	ListQuotaPools   ListKind = "quota_pools"
	ListUsageRecords ListKind = "usage_records"
)

func (v ListKind) Valid() bool {
	switch v {
	case ListProjectDocs, ListRoles, ListAppointments, ListTaskDrafts, ListProjects, ListTasks, ListRevisions, ListSubmissions, ListRuns, ListMembers, ListMessages, ListDecisions, ListQuotaPools, ListUsageRecords:
		return true
	}
	return false
}

type ListQuery struct {
	DecisionStatus AssistantDraftStatus
	PoolID         QuotaPoolID
	RunPurpose     RunPurpose
	DraftStatus    TaskDraftStatus
	Search         string
	Enabled        *bool
	Revoked        *bool
	RoleID         RoleID
	RunState       RunState
	View           string
	MessageKind    string
	MessageRunID   RunID
	Latest         bool
	ParentTaskID   TaskID
	EntityID       string
	Archived       *bool
	DocType        DocType
	DocID          string
	Kind           ListKind
	ProjectID      ProjectID
	TaskID         TaskID
	MemberID       MemberID
	BusinessState  BusinessState
	Cursor         string
	Limit          int

	ReviewSourceTaskID TaskID
}
type Page struct {
	ProjectDocs  []ProjectDoc
	Roles        []Role
	Appointments []Appointment
	TaskDrafts   []TaskDraft
	Projects     []Project
	Tasks        []Task
	Revisions    []Revision
	Submissions  []Submission
	Runs         []Run
	Members      []Member
	Messages     []Message
	Decisions    []AssistantDraft
	QuotaPools   []QuotaPool
	UsageRecords []UsageRecord
	NextCursor   string
	ReadAtSeq    int64
}
