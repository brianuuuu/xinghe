package docflow

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"gopkg.in/yaml.v3"
)

func TestYAMLRoundTripAllDocuments(t *testing.T) {
	values := []string{"双引号 \"你好\" 和 '单引号'", "冒号: # 注释\n---\n下一行\n\n", "true", "null", "0123", "# 中文", "line\r\nnext", "---"}
	for _, value := range values {
		t.Run(value, func(t *testing.T) {
			now := time.Date(2026, 11, 30, 1, 2, 3, 4, time.UTC)
			refs := []domain.FixedRef{{RevisionID: domain.RevisionID(value)}}
			artifacts := []domain.ArtifactRef{{Path: value, Object: domain.ObjectRef{SHA256: value, MediaType: value, Size: 42}}}
			cases := []domain.Revision{
				{DocType: domain.DocTypeProject, Structured: domain.RevisionContent{Project: &domain.Project{ID: domain.ProjectID(value), Name: value, Goal: value, Background: value, ArchiveReason: value, SharedDocs: refs}}},
				{DocType: domain.DocTypeProjectDoc, Structured: domain.RevisionContent{ProjectDoc: &domain.ProjectDoc{ID: value, ProjectID: domain.ProjectID(value), Name: value, Body: value, ArtifactRefs: artifacts}}},
				{DocType: domain.DocTypeRole, Structured: domain.RevisionContent{Role: &domain.Role{ID: domain.RoleID(value), Name: value, Responsibilities: value, Principles: value, Boundaries: value}}},
				{DocType: domain.DocTypeAppointment, Structured: domain.RevisionContent{Appointment: &domain.Appointment{ID: domain.AppointmentID(value), MemberID: domain.MemberID(value), RoleID: domain.RoleID(value), RoleRevisionID: domain.RevisionID(value), IssuedBy: domain.PrincipalID(value), RevokedAt: &now, Responsibilities: value, Methods: value, Boundaries: value}}},
			}
			for _, kind := range []domain.DocType{domain.DocTypeTask, domain.DocTypeReviewTask} {
				taskKind := domain.TaskKindExecution
				if kind == domain.DocTypeReviewTask {
					taskKind = domain.TaskKindReview
				}
				cases = append(cases, domain.Revision{DocType: kind, Structured: domain.RevisionContent{Task: &domain.TaskDocument{Task: domain.Task{ID: domain.TaskID(value), ProjectID: domain.ProjectID(value), Kind: taskKind, ParentTaskID: domain.TaskID(value), OwnerMemberID: domain.MemberID(value), AppointmentRevisionID: domain.RevisionID(value), SpecRevision: 3, BusinessState: domain.BusinessPublished, DependsOn: []domain.TaskID{domain.TaskID(value)}, FileScope: []string{value}, Inputs: refs, TargetSubmissionID: domain.SubmissionID(value), ActiveSubmissionID: domain.SubmissionID(value), Title: value}, Goal: value, AssignmentReason: value, AcceptanceCriteria: []string{value}, Summary: value}}})
			}
			for _, v := range cases {
				v.RevNum = 7
				raw, err := RenderRevision(v)
				require(t, err)
				again, err := RenderRevision(v)
				require(t, err)
				if raw != again {
					t.Fatal("nondeterministic")
				}
				h, body, err := ParseFrontmatter(raw)
				require(t, err)
				if h.DocumentType != v.DocType || h.Revision != 7 {
					t.Fatal(h)
				}
				// Marshal and reparse every populated typed header field, not only names.
				var headerNode yaml.Node
				require(t, yaml.Unmarshal([]byte(strings.SplitN(raw[4:], "\n---\n", 2)[0]+"\n"), &headerNode))
				encoded, err := yaml.Marshal(&headerNode)
				require(t, err)
				round, _, err := ParseFrontmatter("---\n" + string(encoded) + "---\n" + body)
				require(t, err)
				if !reflect.DeepEqual(h, round) {
					t.Fatalf("header lost data: %#v %#v", h, round)
				}
				switch v.DocType {
				case domain.DocTypeProject:
					if h.Name != value || string(h.ProjectID) != value || !reflect.DeepEqual(h.SharedDocs, refs) {
						t.Fatal(h)
					}
				case domain.DocTypeProjectDoc:
					if h.Name != value || h.DocID != value || body != value || !reflect.DeepEqual(h.ArtifactRefs, artifacts) {
						t.Fatal(h, body)
					}
				case domain.DocTypeRole:
					if h.Name != value || string(h.RoleID) != value {
						t.Fatal(h)
					}
				case domain.DocTypeAppointment:
					if string(h.MemberID) != value || string(h.IssuedBy) != value || string(h.RoleRevisionID) != value || !h.RevokedAt.Equal(now) {
						t.Fatal(h)
					}
				default:
					if string(h.TaskID) != value || string(h.Owner) != value || string(h.ParentTaskID) != value || string(h.AppointmentRevisionID) != value || string(h.TargetSubmissionID) != value || string(h.ActiveSubmissionID) != value || !reflect.DeepEqual(h.Inputs, refs) || h.FileScope[0] != value || string(h.DependsOn[0]) != value {
						t.Fatal(h)
					}
					sections, e := taskSections(body)
					require(t, e)
					if sections["summary"] != "\n"+value+"\n" || strings.Contains(sections["spec"], SummaryStart) {
						t.Fatal(sections)
					}
				}
			}
		})
	}
}
func TestControlledSectionsRejectInjection(t *testing.T) {
	d := request().Document
	d.Task.CurrentRevision = 1
	d.Summary = SpecEnd
	_, err := renderTask(d)
	wantCode(t, err, domain.ErrInvalidRequest)
	for _, body := range []string{SpecStart + SpecEnd, SpecStart + SummaryStart + SpecEnd + SummaryEnd, SpecStart + SpecEnd + SummaryStart + SummaryEnd + "extra", SpecStart + SpecStart + SpecEnd + SummaryStart + SummaryEnd} {
		_, err = taskSections(body)
		wantCode(t, err, domain.ErrInvalidRequest)
	}
}
func TestComputeRevisionDiff(t *testing.T) {
	a := domain.Revision{ID: "REV-1", DocType: domain.DocTypeTask, RevNum: 1, Structured: domain.RevisionContent{Task: &domain.TaskDocument{Task: domain.Task{ID: "T-1", Title: "旧标题", CurrentRevision: 1}, Goal: "旧目标", Summary: "旧摘要"}}}
	raw, err := RenderRevision(a)
	require(t, err)
	a.RawMarkdown = raw
	b := a
	b.ID = "REV-2"
	b.RevNum = 2
	doc := *a.Structured.Task
	doc.Goal = "新目标"
	doc.Summary = "新摘要"
	b.Structured.Task = &doc
	b.RawMarkdown, err = RenderRevision(b)
	require(t, err)
	diff := ComputeRevisionDiff(a, b)
	if len(diff.Fields) != 2 || len(diff.Sections) != 2 || !strings.Contains(diff.UnifiedDiff, "-旧目标\n") || !strings.Contains(diff.UnifiedDiff, "+新目标\n") || !strings.HasPrefix(diff.UnifiedDiff, "--- REV-1\n+++ REV-2\n@@") {
		t.Fatal(diff)
	}
	if d := ComputeRevisionDiff(a, a); len(d.Fields) != 0 || len(d.Sections) != 0 || d.UnifiedDiff != "" {
		t.Fatal(d)
	}
	if !strings.Contains(unifiedLines("a", "b", "", "x"), "@@ -0,0 +1,1 @@\n+x\n\\ No newline at end of file\n") {
		t.Fatal("empty/no-newline diff")
	}
}
