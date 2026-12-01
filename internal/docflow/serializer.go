package docflow

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/brianuuuu/xinghe/internal/domain"
	"gopkg.in/yaml.v3"
)

const (
	SpecStart    = "<!-- xinghe:section:spec:start -->"
	SpecEnd      = "<!-- xinghe:section:spec:end -->"
	SummaryStart = "<!-- xinghe:section:summary:start -->"
	SummaryEnd   = "<!-- xinghe:section:summary:end -->"
)

// Frontmatter is the typed read contract. Rendering emits only fields belonging
// to the selected document type, in the explicit order below.
type Frontmatter struct {
	SchemaVersion         int                  `yaml:"schema_version"`
	DocumentType          domain.DocType       `yaml:"document_type"`
	ProjectID             domain.ProjectID     `yaml:"project_id"`
	DocID                 string               `yaml:"doc_id"`
	RoleID                domain.RoleID        `yaml:"role_id"`
	AppointmentID         domain.AppointmentID `yaml:"appointment_id"`
	MemberID              domain.MemberID      `yaml:"member_id"`
	RoleRevisionID        domain.RevisionID    `yaml:"role_revision_id"`
	TaskID                domain.TaskID        `yaml:"task_id"`
	Revision              int64                `yaml:"revision"`
	Name                  string               `yaml:"name"`
	Status                string               `yaml:"status"`
	Archived              bool                 `yaml:"archived"`
	SharedDocs            []domain.FixedRef    `yaml:"shared_docs"`
	ArtifactRefs          []domain.ArtifactRef `yaml:"artifact_refs"`
	IssuedBy              domain.PrincipalID   `yaml:"issued_by"`
	RevokedAt             *time.Time           `yaml:"revoked_at"`
	Kind                  domain.TaskKind      `yaml:"kind"`
	ParentTaskID          domain.TaskID        `yaml:"parent_task_id"`
	Owner                 domain.MemberID      `yaml:"owner"`
	AppointmentRevisionID domain.RevisionID    `yaml:"appointment_revision_id"`
	SpecRevision          int64                `yaml:"spec_revision"`
	BusinessState         domain.BusinessState `yaml:"business_state"`
	DependsOn             []domain.TaskID      `yaml:"depends_on"`
	FileScope             []string             `yaml:"file_scope"`
	Inputs                []domain.FixedRef    `yaml:"inputs"`
	TargetSubmissionID    domain.SubmissionID  `yaml:"target_submission_id"`
	ActiveSubmissionID    domain.SubmissionID  `yaml:"active_submission_id"`
	Presentation          map[string]any       `yaml:"presentation"`
}

// ParseFrontmatter recognizes only a delimiter at column zero. Indented YAML
// block scalars can therefore contain literal delimiter lines without loss.
func ParseFrontmatter(raw string) (Frontmatter, string, error) {
	var h Frontmatter
	if !utf8.ValidString(raw) || !strings.HasPrefix(raw, "---\n") {
		return h, "", invalid("missing UTF-8 YAML frontmatter")
	}
	end := strings.Index(raw[4:], "\n---\n")
	if end < 0 {
		return h, "", invalid("unterminated frontmatter")
	}
	decoder := yaml.NewDecoder(strings.NewReader(raw[4 : 4+end]))
	decoder.KnownFields(true)
	if err := decoder.Decode(&h); err != nil {
		return h, "", err
	}
	if h.SchemaVersion != 1 || !h.DocumentType.Valid() {
		return h, "", invalid("unsupported document schema")
	}
	body := raw[4+end+5:]
	if h.DocumentType == domain.DocTypeTask || h.DocumentType == domain.DocTypeReviewTask {
		if _, err := taskSections(body); err != nil {
			return h, "", err
		}
	}
	return h, body, nil
}

func taskSections(body string) (map[string]string, error) {
	marks := []string{SpecStart, SpecEnd, SummaryStart, SummaryEnd}
	pos := make([]int, 4)
	for i, mark := range marks {
		if strings.Count(body, mark) != 1 {
			return nil, invalid("controlled section marker missing or duplicated")
		}
		pos[i] = strings.Index(body, mark)
		if i > 0 && pos[i] <= pos[i-1] {
			return nil, invalid("controlled sections overlap")
		}
	}
	if strings.TrimSpace(body[pos[3]+len(SummaryEnd):]) != "" {
		return nil, invalid("summary must be the final section")
	}
	return map[string]string{"spec": body[pos[0]+len(SpecStart) : pos[1]], "summary": body[pos[2]+len(SummaryStart) : pos[3]]}, nil
}

// RenderRevision never interpolates YAML strings. yaml.Node.Encode preserves
// scalar types, quoting and multiline content, including YAML-looking strings.
func RenderRevision(v domain.Revision) (string, error) {
	node := &yaml.Node{Kind: yaml.MappingNode}
	add := func(key string, value any) error {
		n := &yaml.Node{}
		if err := n.Encode(value); err != nil {
			return err
		}
		quoteYAMLStrings(n)
		node.Content = append(node.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, n)
		return nil
	}
	// All values below are closed typed DTOs supported by yaml.v3.
	var encodeErr error
	put := func(key string, value any) {
		if encodeErr == nil {
			encodeErr = add(key, value)
		}
	}
	put("schema_version", 1)
	put("document_type", v.DocType)
	var body string
	switch v.DocType {
	case domain.DocTypeProject:
		d := v.Structured.Project
		if d == nil {
			return "", invalid("project content required")
		}
		status := "active"
		if d.Archived {
			status = "archived"
		}
		put("project_id", d.ID)
		put("revision", v.RevNum)
		put("name", d.Name)
		put("status", status)
		put("shared_docs", d.SharedDocs)
		body = "# 项目\n\n## 持续目标\n\n" + d.Goal + "\n\n## 共享背景与资料说明\n\n" + d.Background + "\n\n## 归档说明\n\n" + d.ArchiveReason + "\n"
	case domain.DocTypeProjectDoc:
		d := v.Structured.ProjectDoc
		if d == nil {
			return "", invalid("project doc content required")
		}
		put("doc_id", d.ID)
		put("project_id", d.ProjectID)
		put("revision", v.RevNum)
		put("name", d.Name)
		put("archived", d.Archived)
		put("artifact_refs", d.ArtifactRefs)
		body = d.Body
	case domain.DocTypeRole:
		d := v.Structured.Role
		if d == nil {
			return "", invalid("role content required")
		}
		put("role_id", d.ID)
		put("revision", v.RevNum)
		put("name", d.Name)
		put("archived", d.Archived)
		body = "# 角色\n\n## 职责\n\n" + d.Responsibilities + "\n\n## 工作原则\n\n" + d.Principles + "\n\n## 权限边界\n\n" + d.Boundaries + "\n"
	case domain.DocTypeAppointment:
		d := v.Structured.Appointment
		if d == nil {
			return "", invalid("appointment content required")
		}
		put("appointment_id", d.ID)
		put("member_id", d.MemberID)
		put("role_id", d.RoleID)
		put("role_revision_id", d.RoleRevisionID)
		put("revision", v.RevNum)
		put("issued_by", d.IssuedBy)
		put("revoked_at", d.RevokedAt)
		body = "# 任命书\n\n## 职责补充\n\n" + d.Responsibilities + "\n\n## 方法约定\n\n" + d.Methods + "\n\n## 权限边界\n\n" + d.Boundaries + "\n"
	case domain.DocTypeTask, domain.DocTypeReviewTask:
		d := v.Structured.Task
		if d == nil {
			return "", invalid("task content required")
		}
		t := d.Task
		put("task_id", t.ID)
		put("project_id", t.ProjectID)
		put("kind", t.Kind)
		put("parent_task_id", t.ParentTaskID)
		put("owner", t.OwnerMemberID)
		put("appointment_revision_id", t.AppointmentRevisionID)
		put("revision", v.RevNum)
		put("spec_revision", t.SpecRevision)
		put("business_state", t.BusinessState)
		put("depends_on", t.DependsOn)
		put("file_scope", t.FileScope)
		put("inputs", t.Inputs)
		put("target_submission_id", t.TargetSubmissionID)
		put("active_submission_id", t.ActiveSubmissionID)
		if d.Presentation != nil {
			raw, err := json.Marshal(d.Presentation)
			if err != nil {
				return "", err
			}
			var metadata yaml.Node
			if err = yaml.Unmarshal(raw, &metadata); err != nil {
				return "", err
			}
			put("presentation", metadata.Content[0])
		}
		prose := t.Title + d.Goal + d.AssignmentReason + strings.Join(d.AcceptanceCriteria, "") + d.Summary
		if strings.Contains(prose, "<!-- xinghe:section:") {
			return "", invalid("reserved controlled section marker in content")
		}
		body = SpecStart + "\n# " + t.Title + "\n\n## 目标\n\n" + d.Goal + "\n\n## 分派理由\n\n" + d.AssignmentReason + "\n\n## 验收标准\n"
		for _, item := range d.AcceptanceCriteria {
			body += "\n- " + item
		}
		body += "\n" + SpecEnd + "\n\n" + SummaryStart + "\n" + d.Summary + "\n" + SummaryEnd + "\n"
	default:
		return "", invalid("unsupported document type")
	}
	if encodeErr != nil {
		return "", encodeErr
	}
	var b strings.Builder
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(node); err != nil {
		return "", err
	}
	if err := enc.Close(); err != nil {
		return "", err
	}
	return fmt.Sprintf("---\n%s---\n%s", b.String(), body), nil
}
func renderTask(d domain.TaskDocument) (string, error) {
	return RenderRevision(domain.Revision{DocType: taskDocType(d.Task), RevNum: d.Task.CurrentRevision, Structured: domain.RevisionContent{Task: &d}})
}

// Quoted strings make exact trailing newlines independent of YAML block
// chomping at the Markdown delimiter, including nested artifact metadata.
func quoteYAMLStrings(n *yaml.Node) {
	if n.Kind == yaml.ScalarNode && n.Tag == "!!str" {
		n.Style = yaml.DoubleQuotedStyle
	}
	for _, child := range n.Content {
		quoteYAMLStrings(child)
	}
}
