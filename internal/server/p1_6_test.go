package server

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/runtime"
	"github.com/brianuuuu/xinghe/internal/store"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func jsonBody(v any) string { b, _ := json.Marshal(v); return string(b) }
func setupP16(t *testing.T) *fixture {
	f := setup(t)
	objects, e := store.NewObjectStore(f.dir)
	if e != nil {
		t.Fatal(e)
	}
	exports, e := store.NewExportManager(f.b.DB, f.dir)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(exports.Close)
	f.s.cfg.Objects = objects
	f.s.cfg.Exports = exports
	f.s.cfg.DataDir = f.dir
	f.s.cfg.Executor = runtime.NewRunExecutor(f.b.DB, objects, runtime.NewProcessManager(), f.dir)
	f.s.cfg.Executor.ContextBuilder = f.s.cfg.Flow
	f.login(t)
	return f
}
func postData(t *testing.T, f *fixture, path string, b any, key string) map[string]any {
	return data(t, f.req("POST", "/api/v1/"+path, jsonBody(b), key, false, nil), 201)
}
func TestP16ResourcesAndSnapshots(t *testing.T) {
	f := setupP16(t)
	expect(t, f.req("GET", "/api/v1/state", "", "", false, nil), 200, "")
	expect(t, f.req("GET", "/api/v1/health", "", "", false, nil), 200, "")
	headers := map[string]string{"Origin": "http://127.0.0.1:5173", "X-CSRF-Token": f.csrf}
	p := data(t, f.req("POST", "/api/v1/projects", `{"name":"project","goal":"goal","binding":{"local_workdir":""}}`, "project", true, headers), 201)
	pid := p["project_id"].(string)
	expect(t, f.req("GET", "/api/v1/projects/"+pid, "", "", false, nil), 200, "")
	binding := expect(t, f.req("GET", "/api/v1/projects/"+pid+"/binding", "", "", false, nil), 200, "")
	if binding["data"] != nil {
		t.Fatal(binding)
	}
	work := t.TempDir()
	body := jsonBody(map[string]any{"expected_version": 0, "local_workdir": work, "exclude_rules": []string{"cache/**"}})
	expect(t, f.req("PUT", "/api/v1/projects/"+pid+"/binding", body, "bind", false, nil), 200, "")
	expect(t, f.req("DELETE", "/api/v1/projects/"+pid+"/binding", `{"expected_version":1,"reason":"detach"}`, "no-approval", false, nil), 403, "deletion_approval_required")
	body = jsonBody(map[string]any{"expected_version": 1, "reason": "detach", "approval": map[string]any{"operation": "delete_binding", "project_id": pid, "version": 1, "confirmed": true}})
	expect(t, f.req("DELETE", "/api/v1/projects/"+pid+"/binding", body, "unbind", false, nil), 200, "")
	doc := postData(t, f, "projects/"+pid+"/docs", map[string]any{"name": "doc", "body": "body"}, "doc")
	did := doc["project_doc_id"].(string)
	expect(t, f.req("PATCH", "/api/v1/projects/"+pid+"/docs/"+did, `{"expected_revision":1,"body":"new"}`, "doc-update", false, nil), 200, "")
	expect(t, f.req("GET", "/api/v1/projects/"+pid+"/docs", "", "", false, nil), 200, "")
	expect(t, f.req("DELETE", "/api/v1/projects/"+pid+"/docs/"+did, `{"expected_revision":2}`, "doc-delete", false, nil), 200, "")
	expect(t, f.req("PATCH", "/api/v1/projects/"+pid, `{"expected_revision":1,"goal":"changed"}`, "project-update", false, nil), 200, "")
	expect(t, f.req("DELETE", "/api/v1/projects/"+pid, `{"expected_revision":2,"reason":"done"}`, "archive", false, nil), 200, "")
	expect(t, f.req("DELETE", "/api/v1/projects/P-inbox", `{"expected_revision":1,"reason":"remove"}`, "inbox", false, nil), 403, "forbidden")
	list := data(t, f.req("GET", "/api/v1/projects?archived=true&q=project", "", "", false, nil), 200)
	if len(list["items"].([]any)) != 1 {
		t.Fatal(list)
	}
	role := postData(t, f, "roles", map[string]any{"name": "role", "responsibilities": "implement", "principles": "verify", "boundaries": "scope"}, "role")
	rid := role["role_id"].(string)
	expect(t, f.req("GET", "/api/v1/roles/"+rid, "", "", false, nil), 200, "")
	expect(t, f.req("PATCH", "/api/v1/roles/"+rid, `{"expected_revision":1,"name":"renamed"}`, "role-update", false, nil), 200, "")
	expect(t, f.req("POST", "/api/v1/members", `{"name":"bad","harness":"claude","model":"x"}`, "bad-member", false, nil), 422, "unsupported_capability")
	m := postData(t, f, "members", map[string]any{"name": "member", "harness": "codex", "model": "fixed"}, "member")
	mid := m["member_id"].(string)
	expect(t, f.req("GET", "/api/v1/members/"+mid, "", "", false, nil), 200, "")
	expect(t, f.req("PATCH", "/api/v1/members/"+mid, `{"expected_version":1,"harness":"codex"}`, "fixed", false, nil), 400, "invalid_request")
	expect(t, f.req("PATCH", "/api/v1/members/"+mid, `{"expected_version":1,"name":"changed"}`, "member-update", false, nil), 200, "")
	expect(t, f.req("POST", "/api/v1/members/"+mid+"/probe", `{"expected_version":1}`, "stale-probe", false, nil), 409, "version_conflict")
	a := postData(t, f, "appointments", map[string]any{"member_id": mid, "role_revision_id": role["revision_id"], "methods": "test"}, "appointment")
	aid := a["appointment_id"].(string)
	expect(t, f.req("GET", "/api/v1/appointments/"+aid, "", "", false, nil), 200, "")
	expect(t, f.req("PATCH", "/api/v1/appointments/"+aid, `{"expected_revision":1,"revoked":true}`, "revoke", false, nil), 200, "")
	for _, path := range []string{"roles", "members?enabled=true&q=changed", "appointments?member_id=" + mid + "&role_id=" + rid + "&revoked=true"} {
		expect(t, f.req("GET", "/api/v1/"+path, "", "", false, nil), 200, "")
	}
	first := data(t, f.req("GET", "/api/v1/projects?limit=1", "", "", false, nil), 200)
	cursor := first["next_cursor"].(string)
	if cursor == "" {
		t.Fatal(first)
	}
	expect(t, f.req("GET", "/api/v1/projects?limit=1&q=other&cursor="+cursor, "", "", false, nil), 400, "invalid_request")
	job := data(t, f.req("POST", "/api/v1/exports/full", `{"reason":"test"}`, "export", false, nil), 202)
	again := data(t, f.req("POST", "/api/v1/exports/full", `{"reason":"test"}`, "export", false, nil), 202)
	if job["job_id"] != again["job_id"] {
		t.Fatal("duplicate export")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		j := data(t, f.req("GET", "/api/v1/exports/full/"+job["job_id"].(string), "", "", false, nil), 200)
		if j["status"] == "completed" {
			break
		}
		if j["status"] == "failed" || time.Now().After(deadline) {
			t.Fatal(j)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
func TestP16ArtifactsDraftsTasks(t *testing.T) {
	f := setupP16(t)
	body := "<html><script>alert(1)</script></html>"
	hash := digest(body)
	uploaded := data(t, f.req("POST", "/api/v1/artifacts", body, "upload", false, map[string]string{"Content-Type": "text/html", "X-Content-SHA256": hash}), 201)
	if uploaded["sha256"] != hash {
		t.Fatal(uploaded)
	}
	expect(t, f.req("GET", "/api/v1/artifacts/"+hash, "", "", false, nil), 403, "forbidden")
	draft := postData(t, f, "drafts", map[string]any{"partial_fields": map[string]any{"title": "task", "goal": "goal", "acceptance_criteria": []string{"done"}, "inputs": []any{map[string]any{"object_hash": hash}}}}, "draft")
	did := draft["draft_id"].(string)
	expect(t, f.req("PATCH", "/api/v1/drafts/"+did, `{"expected_version":1,"patch":{"assignment_reason":"why","file_scope":[]}}`, "edit", false, nil), 200, "")
	task := postData(t, f, "drafts/"+did+"/publish", map[string]any{"expected_version": 2, "assign": false}, "publish")
	tid := task["task_id"].(string)
	rev := task["revision_id"].(string)
	w := f.req("GET", "/api/v1/artifacts/"+hash+"?revision_id="+rev, "", "", false, nil)
	if w.Code != 200 || w.Body.String() != body || w.Header().Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal(w.Code, w.Header(), w.Body.String())
	}
	other := "orphan"
	postData(t, f, "projects", map[string]any{"name": "other"}, "other-project")
	data(t, f.req("POST", "/api/v1/artifacts", other, "orphan", false, map[string]string{"Content-Type": "text/plain", "X-Content-SHA256": digest(other)}), 201)
	expect(t, f.req("GET", "/api/v1/artifacts/"+digest(other)+"?revision_id="+rev, "", "", false, nil), 403, "forbidden")
	updated := data(t, f.req("PATCH", "/api/v1/tasks/"+tid, `{"expected_revision":1,"expected_spec_revision":1,"spec_patch":{"goal":"updated"}}`, "spec", false, nil), 200)
	expect(t, f.req("GET", "/api/v1/diff?from_revision_id="+rev+"&to_revision_id="+updated["revision_id"].(string), "", "", false, nil), 200, "")
	md := f.req("GET", "/api/v1/revisions/"+rev+"?format=markdown", "", "", false, nil)
	if md.Code != 200 || !strings.Contains(md.Header().Get("Content-Disposition"), "attachment") {
		t.Fatal(md)
	}
	for _, path := range []string{"tasks/" + tid, "tasks/" + tid + "/revisions", "tasks/" + tid + "/submissions", "tasks/" + tid + "/messages?q=publish", "revisions/" + rev, "drafts/" + did, "state?project_id=P-inbox&task_id=" + tid} {
		expect(t, f.req("GET", "/api/v1/"+path, "", "", false, nil), 200, "")
	}
	expect(t, f.req("POST", "/api/v1/tasks/"+tid+"/supplement", jsonBody(map[string]any{"expected_revision": updated["current_revision"], "expected_spec_revision": updated["spec_revision"], "body": "note"}), "supplement", false, nil), 200, "")
	current := data(t, f.req("GET", "/api/v1/tasks/"+tid, "", "", false, nil), 200)
	expect(t, f.req("POST", "/api/v1/tasks/"+tid+"/cancel", jsonBody(map[string]any{"expected_revision": current["current_revision"], "expected_spec_revision": current["spec_revision"], "reason": "done"}), "cancel", false, nil), 200, "")
	d := postData(t, f, "drafts", map[string]any{"partial_fields": map[string]any{"title": "discard"}}, "discard-new")
	expect(t, f.req("DELETE", "/api/v1/drafts/"+d["draft_id"].(string), `{"expected_version":1}`, "discard", false, nil), 200, "")
}
func p16Assigned(t *testing.T, f *fixture, key string) (string, string) {
	role := postData(t, f, "roles", map[string]any{"name": "role"}, key+"role")
	m := postData(t, f, "members", map[string]any{"name": "member", "harness": "codex", "model": "fixed"}, key+"member")
	a := postData(t, f, "appointments", map[string]any{"member_id": m["member_id"], "role_revision_id": role["revision_id"]}, key+"app")
	v := postData(t, f, "tasks", map[string]any{"spec": map[string]any{"title": "task", "goal": "goal", "acceptance_criteria": []string{"done"}}, "assign": true, "assignment": map[string]any{"member_id": m["member_id"], "appointment_revision_id": a["revision_id"], "unknown_quota_ack": true}}, key+"task")
	return v["task_id"].(string), v["run_id"].(string)
}
func TestP16RunsAndLogs(t *testing.T) {
	f := setupP16(t)
	tid, rid := p16Assigned(t, f, "runs")
	for _, path := range []string{"runs", "runs?task_id=" + tid + "&state=queued", "runs/" + rid} {
		expect(t, f.req("GET", "/api/v1/"+path, "", "", false, nil), 200, "")
	}
	dir := filepath.Join(f.dir, "logs", rid)
	if e := os.MkdirAll(dir, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(dir, "stdout.log"), []byte("Bearer abcsecret\napi_key=keysecret\npassword=pwsecret\ncookie: session=cookiesecret; second=moresecret\n"), 0600); e != nil {
		t.Fatal(e)
	}
	logs := data(t, f.req("GET", "/api/v1/runs/"+rid+"/logs?limit=2&stream=stdout", "", "", false, nil), 200)
	if strings.Contains(jsonBody(logs), "abcsecret") || strings.Contains(jsonBody(logs), "keysecret") || len(logs["lines"].([]any)) != 2 {
		t.Fatal(logs)
	}
	logs = data(t, f.req("GET", "/api/v1/runs/"+rid+"/logs?limit=2&stream=stdout&cursor="+logs["next_cursor"].(string), "", "", false, nil), 200)
	if strings.Contains(jsonBody(logs), "secret") {
		t.Fatal(logs)
	}
	expect(t, f.req("GET", "/api/v1/runs/"+rid+"/logs?stream=../../bootstrap.credential", "", "", false, nil), 400, "invalid_request")
	stopped := data(t, f.req("POST", "/api/v1/runs/"+rid+"/stop", `{"reason":"stop only"}`, "stop", false, nil), 200)
	if stopped["state"] != "exited" {
		t.Fatal(stopped)
	}
	task := data(t, f.req("GET", "/api/v1/tasks/"+tid, "", "", false, nil), 200)
	if task["business_state"] != "published" {
		t.Fatal(task)
	}
	_, e := f.b.DB.Transact(context.Background(), domain.CommandContext{}, func(r store.TxRepository) error {
		v, e := r.Run(domain.RunID(rid))
		if e != nil {
			return e
		}
		v.State = domain.RunUnknown
		v.EndedAt = nil
		return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &v})
	})
	if e != nil {
		t.Fatal(e)
	}
	evidence := "verified process tree stopped"
	h := digest(evidence)
	data(t, f.req("POST", "/api/v1/artifacts", evidence, "evidence", false, map[string]string{"Content-Type": "text/plain", "X-Content-SHA256": h}), 201)
	expect(t, f.req("POST", "/api/v1/runs/"+rid+"/resolve", jsonBody(map[string]any{"expected_state": "unknown", "resolution": "exited", "evidence": []any{map[string]any{"object_hash": h}}}), "resolve", false, nil), 200, "")
}
func TestP16ProbeProcess(t *testing.T) {
	if os.Getenv("XINGHE_TEST_HTTP_PROBE") != "1" {
		return
	}
	fmt.Println("test cli 1.0 stdin --output-schema -o")
	os.Exit(0)
}
func TestP16MemberProbe(t *testing.T) {
	f := setupP16(t)
	t.Setenv("XINGHE_TEST_HTTP_PROBE", "1")
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	m := postData(t, f, "members", map[string]any{"name": "probe", "harness": "codex", "model": "fixed", "cli_config": map[string]any{"executable": exe, "args": []string{"-test.run=TestP16ProbeProcess", "--"}}}, "probe-member")
	path := "/api/v1/members/" + m["member_id"].(string) + "/probe"
	v := data(t, f.req("POST", path, `{"expected_version":1}`, "probe", false, nil), 200)
	v2 := data(t, f.req("POST", path, `{"expected_version":1}`, "probe", false, nil), 200)
	if v["probe_id"] == "" || v["probe_id"] != v2["probe_id"] {
		t.Fatal(v, v2)
	}
}
func p16Deliver(t *testing.T, f *fixture, rid string) string {
	t.Helper()
	ctx := context.Background()
	var run domain.Run
	var task domain.Task
	e := f.b.DB.View(ctx, func(r store.ReadRepository) error {
		var e error
		run, e = r.Run(domain.RunID(rid))
		if e != nil {
			return e
		}
		task, e = r.Task(run.TaskID)
		return e
	})
	if e != nil {
		t.Fatal(e)
	}
	report := "hello\n"
	h := digest(report)
	data(t, f.req("POST", "/api/v1/artifacts", report, "report-"+rid, false, map[string]string{"Content-Type": "text/markdown", "X-Content-SHA256": h}), 201)
	run.State = domain.RunRunning
	run.FilterPolicy = domain.FilterPolicy{Mode: "none"}
	_, e = f.b.DB.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
		return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run})
	})
	if e != nil {
		t.Fatal(e)
	}
	zero := 0
	v, e := f.s.cfg.Flow.SubmitCandidate(ctx, domain.Candidate{SchemaVersion: 1, RunID: run.ID, TaskID: run.TaskID, MemberID: run.MemberID, TaskRevisionID: run.TaskRevisionID, SpecRevision: run.SpecRevision, AppointmentRevisionID: run.AppointmentRevisionID, LeaseEpoch: run.LeaseEpoch, ServiceGeneration: run.ServiceGeneration, InputRefs: task.Inputs, TargetSubmissionID: task.TargetSubmissionID, FilterPolicy: domain.FilterPolicy{Mode: "none"}, Outcome: domain.SubmissionOutcomeCompleted, Report: domain.ArtifactRef{Path: "report.md", Object: domain.ObjectRef{SHA256: h, Size: int64(len(report)), MediaType: "text/markdown"}}, Artifacts: []domain.ArtifactRef{{Path: "copy.md", Object: domain.ObjectRef{SHA256: h, Size: int64(len(report)), MediaType: "text/markdown"}}}, Summary: "done", ExitCode: &zero, ProcessTreeStopped: true})
	if e != nil {
		t.Fatal(e)
	}
	return string(v.SubmissionID)
}
func TestP16DeliveryActionsAndEditingDraft(t *testing.T) {
	f := setupP16(t)
	tid, rid := p16Assigned(t, f, "deliver")
	sid := p16Deliver(t, f, rid)
	expect(t, f.req("GET", "/api/v1/submissions/"+sid, "", "", false, nil), 200, "")
	download := f.req("GET", "/api/v1/artifacts/"+digest("hello\n")+"?submission_id="+sid, "", "", false, nil)
	if download.Code != 200 || download.Body.String() != "hello\n" {
		t.Fatal(download.Body.String())
	}
	current := data(t, f.req("GET", "/api/v1/tasks/"+tid, "", "", false, nil), 200)
	returned := data(t, f.req("POST", "/api/v1/tasks/"+tid+"/return", jsonBody(map[string]any{"expected_revision": current["current_revision"], "expected_spec_revision": current["spec_revision"], "submission_id": sid, "reason": "revise", "required_changes": "check again"}), "return", false, nil), 200)
	var run domain.Run
	if e := f.b.DB.View(context.Background(), func(r store.ReadRepository) error { var e error; run, e = r.Run(domain.RunID(rid)); return e }); e != nil {
		t.Fatal(e)
	}
	assigned := data(t, f.req("POST", "/api/v1/tasks/"+tid+"/assign", jsonBody(map[string]any{"expected_revision": returned["current_revision"], "expected_spec_revision": returned["spec_revision"], "member_id": run.MemberID, "appointment_revision_id": run.AppointmentRevisionID, "unknown_quota_ack": true}), "reassign", false, nil), 200)
	sid2 := p16Deliver(t, f, assigned["run_id"].(string))
	expect(t, f.req("GET", "/api/v1/diff?from_submission_id="+sid+"&to_submission_id="+sid2, "", "", false, nil), 200, "")
	current = data(t, f.req("GET", "/api/v1/tasks/"+tid, "", "", false, nil), 200)
	expect(t, f.req("POST", "/api/v1/tasks/"+tid+"/accept", jsonBody(map[string]any{"expected_revision": current["current_revision"], "expected_spec_revision": current["spec_revision"], "submission_id": sid2, "override": true, "reason": "verified manually"}), "accept", false, nil), 200, "")
	task := postData(t, f, "tasks", map[string]any{"spec": map[string]any{"title": "editing", "goal": "old", "acceptance_criteria": []string{"done"}}}, "edit-task")
	id := task["task_id"].(string)
	draft := postData(t, f, "drafts", map[string]any{"task_id": id, "base_revision_id": task["revision_id"], "partial_fields": map[string]any{"title": "edited", "goal": "new", "acceptance_criteria": []string{"done"}}}, "linked-draft")
	expect(t, f.req("POST", "/api/v1/tasks/"+id+"/publish", jsonBody(map[string]any{"draft_id": draft["draft_id"], "draft_version": 1, "expected_revision": 1, "expected_spec_revision": 1, "assign": false}), "publish-edit", false, nil), 200, "")
	got := data(t, f.req("GET", "/api/v1/tasks/"+id, "", "", false, nil), 200)
	if got["title"] != "edited" {
		t.Fatal(got)
	}
}
