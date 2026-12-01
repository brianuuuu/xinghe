package domain

import (
	"bytes"
	"encoding/json"
	"strings"
)

// Documents include the versioned prose; projection tables retain only metadata.
type ProjectDocument = Project
type ProjectDocDocument = ProjectDoc
type RoleDocument = Role

// TaskPresentation stores display metadata without rounding JSON numbers or
// changing the spelling of extension keys.
type TaskPresentation map[string]any

func (p *TaskPresentation) UnmarshalJSON(raw []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	return decoder.Decode((*map[string]any)(p))
}

type BindingDeleteApproval struct {
	Operation string
	ProjectID ProjectID
	Version   int64
	Confirmed bool
}
type ProjectBindingDeletion struct {
	ProjectID       ProjectID
	ExpectedVersion int64
	Reason          string
	Approval        BindingDeleteApproval
}

func (d ProjectBindingDeletion) ValidateApproval() error {
	a := d.Approval
	if a.Operation != "delete_binding" || !a.Confirmed || a.ProjectID != d.ProjectID || a.Version != d.ExpectedVersion || strings.TrimSpace(d.Reason) == "" {
		return &AppError{Code: ErrDeletionApprovalRequired, Message: "explicit approval for this binding version and reason required"}
	}
	return nil
}
