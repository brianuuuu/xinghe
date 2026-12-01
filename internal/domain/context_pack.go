package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode/utf8"
)

// ContextPackBudget counts UTF-8 bytes as a conservative token bound.
type ContextPackBudget struct {
	TokenBudget int `json:"token_budget"`
}

type ContextPackInput struct {
	Run                       Run
	BindingVersion            int64
	TaskRevision              Revision
	AppointmentRevision       Revision
	RoleRevision              Revision
	ProjectDocs               []Revision
	Submissions               []ContextPackSubmission
	Objects                   []ObjectRef
	ReviewTarget              *ContextPackReviewTarget
	Messages                  []Message
	ExcludedForeignMessages   int
	ForbiddenValues           []string
	ForbiddenCredentialHashes []string // SHA-256 digests of administrator session and CSRF values.
	Budget                    ContextPackBudget
}

type ContextPackSubmission struct {
	Submission Submission
	Report     Revision
}

type ContextPackReviewTarget struct {
	SubmissionID SubmissionID `json:"target_submission_id"`
	// FrozenManifest is nil for a submission produced without a workdir.
	FrozenManifest *ContextPackFrozenManifest `json:"frozen_manifest"`
}

type ContextPackFrozenManifest struct {
	SHA256     string `json:"sha256"`
	Size       int64  `json:"size"`
	EntryCount int    `json:"entry_count"`
}

type ContextPackFileInfo struct {
	Path   string `json:"path"`
	SHA256 string `json:"content_sha256"`
	Size   int    `json:"size"`
}

type ContextPackFile struct {
	ContextPackFileInfo
	Body []byte
}

type ContextPackReference struct {
	ContextPackRef
	SHA256 string `json:"source_sha256"`
}

type ContextPackRef struct {
	RevisionID   RevisionID   `json:"revision_id,omitempty"`
	SubmissionID SubmissionID `json:"submission_id,omitempty"`
	ObjectHash   string       `json:"object_hash,omitempty"`
}

type ContextPackManifest struct {
	PolicyVersion           int                    `json:"policy_version"`
	Files                   []ContextPackFileInfo  `json:"files"`
	FixedRefs               []ContextPackReference `json:"fixed_refs"`
	MessageIDs              []MessageID            `json:"message_ids"`
	WatermarkMessageID      MessageID              `json:"watermark_message_id"`
	TokenEstimate           int                    `json:"token_estimate"`
	TokenBudget             int                    `json:"token_budget"`
	TrimmedHistoryCount     int                    `json:"trimmed_history_count"`
	ExcludedForeignMessages int                    `json:"excluded_foreign_messages"`
}

type ContextPack struct {
	Files    []ContextPackFile // Includes context_manifest.json, whose digest is recorded separately.
	Manifest ContextPackManifest
	// ContextManifestHash addresses the exact canonical manifest bytes in the object store.
	ContextManifestHash string
}

// ContextMessageVisible deliberately excludes system messages and member-to-member traffic.
func ContextMessageVisible(m Message, task TaskID, member MemberID) bool {
	return task != "" && member != "" && m.TaskID == task &&
		(m.SenderType == SenderTypeAdmin && m.SenderID != "" && m.TargetType == TargetTypeMember && m.TargetID == string(member) ||
			m.SenderType == SenderTypeMember && m.SenderID == string(member) && m.TargetType == TargetTypeAdmin && m.TargetID == "admin")
}

// IsFixedContextID accepts opaque identities and rejects the dynamic latest selector.
func IsFixedContextID(id string) bool {
	lower := strings.ToLower(id)
	return id != "" && strings.TrimSpace(id) == id && lower != "latest" &&
		!strings.HasSuffix(lower, "@latest") && !strings.HasSuffix(lower, "/latest") && !strings.HasSuffix(lower, ":latest")
}

func (r FixedRef) IsFixedContextRef() bool {
	switch {
	case r.RevisionID != "":
		return IsFixedContextID(string(r.RevisionID)) && r.SubmissionID == "" && r.ObjectHash == ""
	case r.SubmissionID != "":
		return IsFixedContextID(string(r.SubmissionID)) && r.ObjectHash == ""
	default:
		return ValidateSHA256Hex(r.ObjectHash) == nil
	}
}

func (r Revision) HasVerifiedContextContent() bool {
	sum := sha256.Sum256([]byte(r.RawMarkdown))
	return IsFixedContextID(string(r.ID)) && r.RevNum > 0 && utf8.ValidString(r.RawMarkdown) && hex.EncodeToString(sum[:]) == r.ContentSHA256
}

// ContextPackRefs is the complete allowlist for resolving additional input.
// The role is selected separately by the fixed appointment.
func ContextPackRefs(run Run, task Task) ([]FixedRef, error) {
	refs := []FixedRef{{RevisionID: run.TaskRevisionID}, {RevisionID: run.AppointmentRevisionID}}
	refs = append(refs, task.Inputs...)
	refs = append(refs, run.ContextRefs...)
	if task.TargetSubmissionID != "" {
		refs = append(refs, FixedRef{SubmissionID: task.TargetSubmissionID})
	}
	seen := make(map[FixedRef]bool, len(refs))
	result := make([]FixedRef, 0, len(refs))
	for _, ref := range refs {
		if !ref.IsFixedContextRef() {
			return nil, &AppError{Code: ErrInputChanged, Message: "context requires fixed references"}
		}
		if !seen[ref] {
			result = append(result, ref)
			seen[ref] = true
		}
	}
	return result, nil
}
