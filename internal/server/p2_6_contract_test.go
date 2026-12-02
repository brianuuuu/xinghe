package server

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/runtime"
	"github.com/brianuuuu/xinghe/internal/store"
)

func p26Envelope(t *testing.T, response *httptest.ResponseRecorder, status int, code string, read bool) map[string]any {
	t.Helper()
	env := expect(t, response, status, code)
	meta, ok := env["meta"].(map[string]any)
	if !ok || meta["request_id"] == "" || meta["request_id"] == nil || meta["service_generation"] == nil ||
		read && meta["read_at_seq"] == nil {
		t.Fatal("missing envelope metadata")
	}
	if code != "" {
		problem := env["error"].(map[string]any)
		if env["ok"] != false || env["data"] != nil || problem["message"] == "" ||
			problem["details"] == nil || problem["retryable"] == nil {
			t.Fatal("malformed error envelope", env)
		}
	} else if env["ok"] != true || env["error"] != nil {
		t.Fatal("malformed success envelope", env)
	}
	return env
}

func TestP26WorkspaceContract(t *testing.T) {
	f := setupP16(t)
	read := func(path string) map[string]any {
		t.Helper()
		return p26Envelope(t, f.req(http.MethodGet, "/api/v1/"+path, "", "", false, nil), 200, "", true)
	}
	write := func(method, path, key string, body any, status int, code string) map[string]any {
		t.Helper()
		return p26Envelope(t, p25Write(f, method, path, key, body), status, code, false)
	}
	replay := func(method, path, key string, body any, status int) map[string]any {
		t.Helper()
		first := write(method, path, key, body, status, "")["data"].(map[string]any)
		again := write(method, path, key, body, status, "")["data"]
		if !reflect.DeepEqual(first, again) {
			t.Fatalf("%s %s changed the committed response on replay", method, path)
		}
		return first
	}

	project := postData(t, f, "projects", map[string]any{"name": "workspace", "goal": "verify interactions"}, "p26-project")["project_id"].(string)
	bindingPath := "projects/" + project + "/binding"
	binding := map[string]any{"expected_version": 0, "local_workdir": t.TempDir()}
	replay(http.MethodPut, bindingPath, "p26-bind", binding, 200)
	approval := map[string]any{"operation": "delete_binding", "project_id": project, "version": 1, "confirmed": true}
	deleteBinding := map[string]any{"expected_version": 1, "reason": "isolated test directory"}
	write(http.MethodDelete, bindingPath, "p26-no-approval", deleteBinding, 403, "deletion_approval_required")
	deleteBinding["approval"] = approval
	replay(http.MethodDelete, bindingPath, "p26-unbind", deleteBinding, 200)
	if read(bindingPath)["data"] != nil {
		t.Fatal("approved unbind retained binding")
	}

	root := postData(t, f, "tasks", map[string]any{"spec": p23Spec("group")}, "p26-root")
	taskID := root["task_id"].(string)
	taskPath := "tasks/" + taskID
	createChild := func(key, lane string, dependencies []string) string {
		t.Helper()
		spec := p23Spec("execution")
		spec["presentation"] = map[string]any{"lane": lane, "order": 1}
		spec["depends_on"] = dependencies
		return replay(http.MethodPost, taskPath+"/children", key, map[string]any{
			"mode": "publish", "spec": spec, "expected_revision": 1, "expected_spec_revision": 1,
		}, 201)["task_id"].(string)
	}
	first := createChild("p26-child-a", "编写", nil)
	second := createChild("p26-child-b", "核验", []string{first})
	move := map[string]any{"project_id": project, "expected_revision": 1, "expected_spec_revision": 1}
	moved := replay(http.MethodPatch, taskPath, "p26-move-tree", move, 200)
	write(http.MethodPatch, taskPath, "p26-stale-tree", move, 409, "version_conflict")
	changedMove := map[string]any{"project_id": "P-inbox", "expected_revision": 1, "expected_spec_revision": 1}
	write(http.MethodPatch, taskPath, "p26-move-tree", changedMove, 409, "idempotency_conflict")
	graph := read(taskPath + "/children")["data"].(map[string]any)
	children := graph["tasks"].([]any)
	if len(children) != 2 || !reflect.DeepEqual(graph["edges"], []any{map[string]any{"from": first, "to": second}}) {
		t.Fatal("graph lost dependency", graph)
	}
	lanes := map[any]any{}
	for _, item := range children {
		child := item.(map[string]any)
		if child["parent_task_id"] != taskID || child["project_id"] != project || child["active_submission_id"] != "" {
			t.Fatal("graph lost task baseline", child)
		}
		lanes[child["task_id"]] = child["presentation"].(map[string]any)["lane"]
	}
	if lanes[first] != "编写" || lanes[second] != "核验" || graph["readiness"].(map[string]any)[second].(map[string]any)["assignable"] != false {
		t.Fatal("graph lost lane or readiness", graph)
	}

	draft := postData(t, f, "drafts", map[string]any{"partial_fields": map[string]any{"title": "independent draft"}}, "p26-draft")
	draftPath := "drafts/" + draft["draft_id"].(string)
	moveDraft := map[string]any{"project_id": project, "expected_version": 1}
	replay(http.MethodPatch, draftPath, "p26-move-draft", moveDraft, 200)
	write(http.MethodPatch, draftPath, "p26-stale-draft", moveDraft, 409, "version_conflict")
	if got := read(draftPath)["data"].(map[string]any); got["project_id"] != project || got["version"] != float64(2) {
		t.Fatal(got)
	}

	pool := postData(t, f, "quota-pools", map[string]any{"name": "shared", "kind": "budget", "unit": "requests", "limit_value": 50, "measurement": "unknown"}, "p26-pool")
	poolPath := "quota-pools/" + pool["quota_pool_id"].(string)
	calibration := map[string]any{"expected_version": 1, "used_value": nil, "unit": "requests",
		"evidence": []any{map[string]any{"revision_id": root["revision_id"]}}}
	replay(http.MethodPost, poolPath+"/calibrate", "p26-calibrate", calibration, 200)
	write(http.MethodPost, poolPath+"/calibrate", "p26-stale-calibration", calibration, 409, "version_conflict")
	detail := read(poolPath)["data"].(map[string]any)
	_, err := time.Parse(time.RFC3339Nano, detail["observed_at"].(string))
	p24Must(t, err)
	if detail["pool"].(map[string]any)["used_value"] != nil ||
		len(detail["usage_records"].([]any)) != 1 || detail["reserved_estimate"] != float64(0) ||
		detail["next_cursor"] != "" || detail["read_at_seq"] == nil {
		t.Fatal(detail)
	}

	question := "Which INPUT?"
	decision := replay(http.MethodPost, "decisions", "p26-create-decision", map[string]any{
		"mode": "manual", "kind": "need_clarification", "task_id": taskID,
		"questions": []string{question}, "partial_fields": map[string]any{"title": "clarified"},
		"base_refs": []any{map[string]any{"doc_type": "task", "doc_id": taskID, "revision_id": moved["revision_id"],
			"current_revision": moved["current_revision"], "spec_revision": moved["spec_revision"]}},
	}, 201)
	decisionPath := "decisions/" + decision["decision_id"].(string)
	pending := read("decisions?status=pending_confirm&task_id=" + taskID)["data"].(map[string]any)
	if pending["count"] != float64(1) || len(pending["items"].([]any)) != 1 {
		t.Fatal(pending)
	}
	stateEnvelope := read("state?project_id=" + project)
	state := stateEnvelope["data"].(map[string]any)
	for _, key := range []string{"projects", "tasks", "drafts", "members", "roles", "appointments", "runs",
		"assistant_policy", "quota_pools", "decisions", "counts", "read_at_seq", "service_generation"} {
		if state[key] == nil {
			t.Fatal("missing state field", key)
		}
	}
	if state["counts"].(map[string]any)["pending_decisions"] != float64(1) ||
		state["read_at_seq"] != stateEnvelope["meta"].(map[string]any)["read_at_seq"] {
		t.Fatal("invalid task workspace aggregate")
	}
	task := read(taskPath)["data"].(map[string]any)
	for _, key := range []string{"assignable", "summarizable", "acceptable", "reasons"} {
		if task["readiness"].(map[string]any)[key] == nil {
			t.Fatal("missing readiness field", key)
		}
	}
	if len(task["decisions"].([]any)) != 1 {
		t.Fatal("task detail lacks matching decision")
	}
	patch := map[string]any{"expected_version": decision["version"], "answers": map[string]string{question: "Revision 2"}}
	edited := replay(http.MethodPatch, decisionPath, "p26-edit-decision", patch, 200)
	if edited["answers"].(map[string]any)[question] != "Revision 2" {
		t.Fatal("question identity was rewritten on the wire")
	}
	write(http.MethodPost, decisionPath+"/confirm", "p26-old-decision", p25ConfirmBody(decision, true), 409, "version_conflict")
	write(http.MethodPost, decisionPath+"/confirm", "p26-no-confirmation", p25ConfirmBody(edited, false), 403, "assistant_confirmation_required")
	confirmed := replay(http.MethodPost, decisionPath+"/confirm", "p26-confirm", p25ConfirmBody(edited, true), 200)
	if confirmed["status"] != "confirmed" || len(confirmed["draft_ids"].([]any)) != 1 {
		t.Fatal("clarification must create one editable draft", confirmed)
	}
	rejected := postData(t, f, "decisions", map[string]any{"mode": "manual", "questions": []string{"Proceed?"}}, "p26-decline")
	rejectedPath := "decisions/" + rejected["decision_id"].(string)
	replay(http.MethodPost, rejectedPath+"/reject", "p26-reject", map[string]any{"expected_version": 1, "reason": "superseded"}, 200)
	if read(rejectedPath)["data"].(map[string]any)["status"] != "rejected" ||
		read("state")["data"].(map[string]any)["counts"].(map[string]any)["pending_decisions"] != float64(0) {
		t.Fatal("resolved decisions remained pending")
	}
}

func TestP26CredentialBoundaries(t *testing.T) {
	f := setupP16(t)
	const memberValue = "opaque-p26-member-value"
	t.Setenv("P26_FIXTURE_VALUE", memberValue)
	t.Setenv("P26_CLI_FIXTURE", "1")
	canaries := []string{f.token, digest(f.token), f.csrf, digest(f.csrf), memberValue}
	t.Setenv("P26_FIXTURE_ECHO", strings.Join(canaries, " "))
	exe, err := os.Executable()
	p24Must(t, err)
	member, appointment := p25HTTPMember(t, f, "p26-worker", map[string]any{
		"cli_config": map[string]any{"executable": exe, "args": []string{"-test.run=^TestP26FixtureCLI$", "--"},
			"credential_ref": "env:P26_FIXTURE_VALUE"},
	})
	executor := f.s.cfg.Executor
	executor.Submitter, executor.OnHelpBlock = f.s.cfg.Flow, f.s.cfg.Flow.RecordHelpBlock
	defer executor.Close()
	scheduler := runtime.NewWakeupScheduler(f.b.DB, f.b.DB, executor, f.b.ServiceGeneration)
	assertClean := func(label string, raw []byte) {
		t.Helper()
		for _, needle := range canaries {
			if strings.Contains(string(raw), needle) {
				t.Fatalf("%s contained protected credential material", label)
			}
		}
	}
	submit := func(key string) (string, string) {
		t.Helper()
		task := postData(t, f, "tasks", map[string]any{"spec": p23Spec("execution"), "assign": true,
			"assignment": map[string]any{"member_id": member, "appointment_revision_id": appointment}}, key)
		taskID, runID := task["task_id"].(string), task["run_id"].(string)
		// A canary in selected history proves that the runtime pack is scrubbed.
		_, err := f.b.DB.Transact(t.Context(), domain.CommandContext{}, func(r store.TxRepository) error {
			msg := domain.Message{ID: domain.MessageID("MSG-p26-" + key), TaskID: domain.TaskID(taskID),
				SenderType: domain.SenderTypeAdmin, SenderID: "admin", TargetType: domain.TargetTypeMember,
				TargetID: member, Directive: domain.DirectiveSupplement,
				Body: "visible context canary " + strings.Join(canaries, " "), CreatedAt: time.Now().UTC()}
			return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateMessage, Message: &msg})
		})
		p24Must(t, err)
		count, err := scheduler.StepOnce(t.Context())
		p24Must(t, err)
		if count != 1 {
			t.Fatal("fixture run did not start", count)
		}
		return taskID, runID
	}
	taskID, runID := submit("p26-clean-artifact")
	deadline := time.Now().Add(8 * time.Second)
	var submission map[string]any
	for time.Now().Before(deadline) {
		rows := p25Get(t, f, "tasks/"+taskID+"/submissions")["items"].([]any)
		if len(rows) > 0 {
			submission = rows[0].(map[string]any)
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if submission == nil {
		t.Fatal("fixture did not publish an authorized artifact")
	}
	for _, path := range []string{"state", "tasks/" + taskID, "runs/" + runID + "/logs"} {
		response := f.req(http.MethodGet, "/api/v1/"+path, "", "", false, nil)
		p26Envelope(t, response, 200, "", true)
		assertClean(path, response.Body.Bytes())
		if strings.HasSuffix(path, "/logs") && (!strings.Contains(response.Body.String(), "visible log canary") ||
			!strings.Contains(response.Body.String(), "[REDACTED]")) {
			t.Fatal("log redaction test did not observe fixture output")
		}
	}
	contextDir := filepath.Join(f.dir, "drafts", runID, "in")
	var hasContextCanary bool
	checkFile := func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(path)
		if err == nil {
			assertClean(filepath.Base(path), raw)
			hasContextCanary = hasContextCanary || strings.Contains(string(raw), "visible context canary")
		}
		return err
	}
	p24Must(t, filepath.WalkDir(contextDir, checkFile))
	if !hasContextCanary {
		t.Fatal("selected context fixture was missing from the materialized pack")
	}
	artifactPath := "/api/v1/artifacts/" + digest("artifact fixture\n") + "?submission_id=" + submission["id"].(string)
	artifact := f.req(http.MethodGet, artifactPath, "", "", false, nil)
	if artifact.Code != 200 || artifact.Body.String() != "artifact fixture\n" {
		t.Fatal("authorized artifact was unavailable", artifact.Code)
	}
	assertClean("artifact", artifact.Body.Bytes())
	job := data(t, p25Write(f, http.MethodPost, "exports/full", "p26-export", map[string]any{"reason": "credential boundary"}), 202)
	jobID := job["job_id"].(string)
	deadline = time.Now().Add(8 * time.Second)
	for {
		export := p25Get(t, f, "exports/full/"+jobID)
		if export["status"] == "completed" {
			break
		}
		if export["status"] == "failed" || time.Now().After(deadline) {
			t.Fatal("fixture export did not complete")
		}
		time.Sleep(15 * time.Millisecond)
	}
	p24Must(t, filepath.WalkDir(filepath.Join(f.dir, "exports", "full", jobID), checkFile))

	t.Setenv("P26_FIXTURE_BAD_ARTIFACT", "1")
	taskID, _ = submit("p26-protected-artifact")
	executor.Close()
	if rows := p25Get(t, f, "tasks/"+taskID+"/submissions")["items"].([]any); len(rows) != 0 {
		t.Fatal("credential-bearing artifact was published")
	}
}

func TestP26AssistantDraftFixedReferences(t *testing.T) {
	f := setupP16(t)
	t.Setenv("XINGHE_P25_HTTP_DRAFT_HELPER", "1")
	exe, err := os.Executable()
	p24Must(t, err)
	member, appointment := p25HTTPMember(t, f, "p26-assistant", map[string]any{"can_be_assistant": true,
		"cli_config": map[string]any{"executable": exe, "args": []string{"-test.run=^TestP25HTTPDraftCLI$", "--"}}})
	data(t, p25Write(f, http.MethodPut, "assistant/policy", "p26-enable", map[string]any{
		"level": "L1", "expected_version": 1, "member_id": member, "appointment_revision_id": appointment,
	}), 200)
	task := postData(t, f, "tasks", map[string]any{"spec": p23Spec("execution")}, "p26-draft-target")
	doc := postData(t, f, "projects/P-inbox/docs", map[string]any{"name": "brief", "body": "selected project brief"}, "p26-brief")
	attachment, hash := "fixture object", digest("fixture object")
	data(t, f.req(http.MethodPost, "/api/v1/artifacts", attachment, "p26-attachment", false,
		map[string]string{"Content-Type": "text/plain", "X-Content-SHA256": hash}), 201)
	request := map[string]any{
		"mode": "assistant", "task_id": task["task_id"], "intent": "Clarify the release brief",
		"base_refs": []any{map[string]any{"target": "assistant_policy", "version": 2},
			map[string]any{"doc_type": "task", "doc_id": task["task_id"], "revision_id": task["revision_id"],
				"current_revision": task["current_revision"], "spec_revision": task["spec_revision"]}},
		"refs": []any{map[string]any{"revision_id": task["revision_id"]},
			map[string]any{"revision_id": doc["revision_id"]}, map[string]any{"object_hash": hash}},
	}
	run := postData(t, f, "decisions", request, "p26-assistant-request")["draft_run_id"].(string)
	if replay := postData(t, f, "decisions", request, "p26-assistant-request")["draft_run_id"]; replay != run {
		t.Fatal("draft request replay queued another Run")
	}
	executor := f.s.cfg.Executor
	executor.DraftSubmitter = f.s.cfg.Flow
	scheduler := runtime.NewWakeupScheduler(f.b.DB, f.b.DB, executor, f.b.ServiceGeneration)
	started, err := scheduler.StepOnce(t.Context())
	p24Must(t, err)
	executor.Close()
	rows := p25Get(t, f, "decisions?status=pending_confirm")["items"].([]any)
	if started != 1 || len(rows) != 1 || rows[0].(map[string]any)["run_id"] != run {
		t.Fatal("fixed references prevented L1 candidate generation", started, rows)
	}
	raw, err := os.ReadFile(filepath.Join(f.dir, "drafts", run, "in", "draft_request.json"))
	p24Must(t, err)
	var pack struct {
		Documents []struct {
			RevisionID string `json:"revision_id"`
			Markdown   string `json:"markdown"`
		} `json:"documents"`
		Objects []struct {
			Hash string `json:"sha256"`
			Size int    `json:"size"`
		} `json:"objects"`
	}
	p24Must(t, json.Unmarshal(raw, &pack))
	var taskCopies int
	var hasBrief bool
	for _, document := range pack.Documents {
		if document.RevisionID == task["revision_id"] {
			taskCopies++
		}
		if document.RevisionID == doc["revision_id"] && strings.Contains(document.Markdown, "selected project brief") {
			hasBrief = true
		}
	}
	if taskCopies != 1 || !hasBrief || len(pack.Objects) != 1 || pack.Objects[0].Hash != hash || pack.Objects[0].Size != len(attachment) {
		t.Fatal("draft context did not preserve the fixed references")
	}
}

func TestP26FixtureCLI(t *testing.T) {
	if os.Getenv("P26_CLI_FIXTURE") != "1" {
		return
	}
	raw, err := os.ReadFile(filepath.Join("in", "protocol.json"))
	p24Must(t, err)
	var protocol map[string]any
	p24Must(t, json.Unmarshal(raw, &protocol))
	report, artifact := "fixture report\n", "artifact fixture\n"
	if os.Getenv("P26_FIXTURE_BAD_ARTIFACT") == "1" {
		artifact = os.Getenv("P26_FIXTURE_VALUE")
	}
	entry := func(path, text, media string) map[string]any {
		return map[string]any{"path": path, "sha256": digest(text), "size": len(text), "media_type": media}
	}
	result := map[string]any{"outcome": "completed", "summary": "verified", "checks": []any{},
		"artifacts":    []any{entry("result.txt", artifact, "text/plain")},
		"block_reason": nil, "block_evidence_refs": []any{}, "report": entry("report.md", report, "text/markdown")}
	for _, key := range []string{"schema_version", "run_id", "task_id", "task_revision_id", "spec_revision", "member_id",
		"appointment_revision_id", "lease_epoch", "service_generation", "input_refs", "binding_version", "target_submission_id"} {
		result[key] = protocol[key]
	}
	p24Must(t, os.WriteFile(filepath.Join("out", "report.md"), []byte(report), 0600))
	p24Must(t, os.WriteFile(filepath.Join("out", "result.txt"), []byte(artifact), 0600))
	p24Must(t, os.WriteFile(filepath.Join("out", "result.json"), []byte(jsonBody(result)), 0600))
	fmt.Println("visible log canary", os.Getenv("P26_FIXTURE_ECHO"))
	os.Exit(0)
}
