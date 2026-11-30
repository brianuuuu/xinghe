package domain

import "strings"

// Documents include the versioned prose; projection tables retain only metadata.
type ProjectDocument = Project
type ProjectDocDocument = ProjectDoc
type RoleDocument = Role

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
