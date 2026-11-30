package domain

type BusinessMutationKind string

const (
	BusinessDeleteProjectBinding  BusinessMutationKind = "projectBindingDeletion"
	BusinessMutateProject         BusinessMutationKind = "project"
	BusinessMutateProjectBinding  BusinessMutationKind = "projectBinding"
	BusinessMutateProjectDoc      BusinessMutationKind = "projectDoc"
	BusinessMutateRole            BusinessMutationKind = "role"
	BusinessMutateAppointment     BusinessMutationKind = "appointment"
	BusinessMutateTask            BusinessMutationKind = "task"
	BusinessMutateTaskDraft       BusinessMutationKind = "taskDraft"
	BusinessMutateMember          BusinessMutationKind = "member"
	BusinessMutateQuotaPool       BusinessMutationKind = "quotaPool"
	BusinessMutateUsageRecord     BusinessMutationKind = "usageRecord"
	BusinessMutateAssistantPolicy BusinessMutationKind = "assistantPolicy"
	BusinessMutateAssistantDraft  BusinessMutationKind = "assistantDraft"
	BusinessMutateMessage         BusinessMutationKind = "message"
)

func (k BusinessMutationKind) Valid() bool {
	switch k {
	case BusinessDeleteProjectBinding, BusinessMutateProject, BusinessMutateProjectBinding, BusinessMutateProjectDoc, BusinessMutateRole, BusinessMutateAppointment, BusinessMutateTask, BusinessMutateTaskDraft, BusinessMutateMember, BusinessMutateQuotaPool, BusinessMutateUsageRecord, BusinessMutateAssistantPolicy, BusinessMutateAssistantDraft, BusinessMutateMessage:
		return true
	}
	return false
}

// BusinessMutation is a closed named payload union. Validate before dispatch;
// validity does not grant authorization or replace transactional fence checks.
type BusinessMutation struct {
	Kind                   BusinessMutationKind
	ProjectBindingDeletion *ProjectBindingDeletion
	Project                *Project
	ProjectBinding         *ProjectBinding
	ProjectDoc             *ProjectDoc
	Role                   *Role
	Appointment            *Appointment
	Task                   *Task
	TaskDraft              *TaskDraft
	Member                 *Member
	QuotaPool              *QuotaPool
	UsageRecord            *UsageRecord
	AssistantPolicy        *AssistantPolicy
	AssistantDraft         *AssistantDraft
	Message                *Message
}

func (m BusinessMutation) Validate() error {
	n := 0
	matched := false
	if m.ProjectBindingDeletion != nil {
		n++
		matched = m.Kind == BusinessDeleteProjectBinding
	}
	if m.Project != nil {
		n++
		matched = matched || m.Kind == BusinessMutateProject
	}
	if m.ProjectBinding != nil {
		n++
		matched = matched || m.Kind == BusinessMutateProjectBinding
	}
	if m.ProjectDoc != nil {
		n++
		matched = matched || m.Kind == BusinessMutateProjectDoc
	}
	if m.Role != nil {
		n++
		matched = matched || m.Kind == BusinessMutateRole
	}
	if m.Appointment != nil {
		n++
		matched = matched || m.Kind == BusinessMutateAppointment
	}
	if m.Task != nil {
		n++
		matched = matched || m.Kind == BusinessMutateTask
	}
	if m.TaskDraft != nil {
		n++
		matched = matched || m.Kind == BusinessMutateTaskDraft
	}
	if m.Member != nil {
		n++
		matched = matched || m.Kind == BusinessMutateMember
	}
	if m.QuotaPool != nil {
		n++
		matched = matched || m.Kind == BusinessMutateQuotaPool
	}
	if m.UsageRecord != nil {
		n++
		matched = matched || m.Kind == BusinessMutateUsageRecord
	}
	if m.AssistantPolicy != nil {
		n++
		matched = matched || m.Kind == BusinessMutateAssistantPolicy
	}
	if m.AssistantDraft != nil {
		n++
		matched = matched || m.Kind == BusinessMutateAssistantDraft
	}
	if m.Message != nil {
		n++
		matched = matched || m.Kind == BusinessMutateMessage
	}
	if n != 1 || !matched {
		return &AppError{Code: ErrInvalidRequest, Message: "mutation requires exactly one matching named payload"}
	}
	return nil
}

type RuntimeMutationKind string

const (
	RuntimeMutateRun          RuntimeMutationKind = "run"
	RuntimeMutateRunEvent     RuntimeMutationKind = "runEvent"
	RuntimeMutateLease        RuntimeMutationKind = "lease"
	RuntimeMutateWorkdirLock  RuntimeMutationKind = "workdirLock"
	RuntimeMutateRuntimeAudit RuntimeMutationKind = "runtimeAudit"
)

func (k RuntimeMutationKind) Valid() bool {
	switch k {
	case RuntimeMutateRun, RuntimeMutateRunEvent, RuntimeMutateLease, RuntimeMutateWorkdirLock, RuntimeMutateRuntimeAudit:
		return true
	}
	return false
}

// RuntimeMutation is a closed named payload union. Validate before dispatch;
// validity does not grant authorization or replace transactional fence checks.
type RuntimeMutation struct {
	Kind         RuntimeMutationKind
	Run          *Run
	RunEvent     *RunEvent
	Lease        *Lease
	WorkdirLock  *WorkdirLock
	RuntimeAudit *RuntimeAudit
	// ExpectedRunState is a CAS precondition, not a payload arm.
	ExpectedRunState  RunState
	ExpectedLockRunID RunID
}

func (m RuntimeMutation) Validate() error {
	if m.ExpectedLockRunID != "" && m.Kind != RuntimeMutateWorkdirLock {
		return &AppError{Code: ErrInvalidRequest, Message: "lock owner precondition requires a workdir mutation"}
	}
	if m.ExpectedRunState != "" && (m.Kind != RuntimeMutateRun || !m.ExpectedRunState.Valid()) {
		return &AppError{Code: ErrInvalidRequest, Message: "run CAS requires a valid expected state"}
	}
	n := 0
	matched := false
	if m.Run != nil {
		n++
		matched = matched || m.Kind == RuntimeMutateRun
	}
	if m.RunEvent != nil {
		n++
		matched = matched || m.Kind == RuntimeMutateRunEvent
	}
	if m.Lease != nil {
		n++
		matched = matched || m.Kind == RuntimeMutateLease
	}
	if m.WorkdirLock != nil {
		n++
		matched = matched || m.Kind == RuntimeMutateWorkdirLock
	}
	if m.RuntimeAudit != nil {
		n++
		matched = matched || m.Kind == RuntimeMutateRuntimeAudit
	}
	if n != 1 || !matched {
		return &AppError{Code: ErrInvalidRequest, Message: "mutation requires exactly one matching named payload"}
	}
	return nil
}
