package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/runtime"
	"github.com/brianuuuu/xinghe/internal/store"
)

func p25Get(t *testing.T, f *fixture, path string) map[string]any {
	t.Helper()
	return data(t, f.req(http.MethodGet, "/api/v1/"+path, "", "", false, nil), http.StatusOK)
}

func p25Write(f *fixture, method, path, key string, body any) *httptest.ResponseRecorder {
	return f.req(method, "/api/v1/"+path, jsonBody(body), key, false, nil)
}

func p25HTTPMember(t *testing.T, f *fixture, name string, fields map[string]any) (member, appointment string) {
	t.Helper()
	body := map[string]any{"name": name, "harness": "codex", "model": "fixed"}
	for k, v := range fields {
		body[k] = v
	}
	m := postData(t, f, "members", body, name+"-member")
	a := postData(t, f, "appointments", map[string]any{"member_id": m["member_id"], "role_revision_id": "REV-SEED-ROLE-implementer-1"}, name+"-appointment")
	return m["member_id"].(string), a["revision_id"].(string)
}

func p25ConfirmBody(d map[string]any, confirmed bool) map[string]any {
	return map[string]any{"expected_version": d["version"], "base_refs": d["base_refs"], "confirmed": confirmed}
}

func TestP25AssistantPolicyAndRuntimeHTTP(t *testing.T) {
	f := setupP16(t)
	policyPath := "assistant/policy"
	initial := p25Get(t, f, policyPath)
	if initial["level"] != "L1" || initial["member_id"] != nil || initial["appointment_revision_id"] != nil || initial["version"] != float64(1) {
		t.Fatalf("unexpected initial policy: %+v", initial)
	}
	for _, level := range []string{"L2", "L3"} {
		expect(t, p25Write(f, http.MethodPut, policyPath, "unsupported-"+level, map[string]any{
			"expected_version": initial["version"], "level": level,
		}), 422, "unsupported_capability")
	}
	exe, err := os.Executable()
	p24Must(t, err)
	t.Setenv("XINGHE_P25_HTTP_DRAFT_HELPER", "1")
	first, appt := p25HTTPMember(t, f, "assistant-one", map[string]any{"can_be_assistant": true,
		"cli_config": map[string]any{"executable": exe, "args": []string{"-test.run=^TestP25HTTPDraftCLI$", "--"}}})
	second, secondAppt := p25HTTPMember(t, f, "assistant-two", map[string]any{"can_be_assistant": true})
	put := func(key string, version float64, member, appointment any) map[string]any {
		t.Helper()
		return data(t, p25Write(f, http.MethodPut, policyPath, key, map[string]any{
			"expected_version": version, "level": "L1", "member_id": member, "appointment_revision_id": appointment,
		}), 200)
	}
	enabled := put("enable", 1, first, appt)
	if enabled["version"] != float64(2) || enabled["member_id"] != first || enabled["stale_decisions"] != float64(0) {
		t.Fatalf("unexpected enabled policy: %+v", enabled)
	}
	queued := postData(t, f, "decisions", map[string]any{"mode": "assistant", "intent": "Clarify the release brief"}, "request-draft")
	runID := queued["draft_run_id"].(string)
	if run := p25Get(t, f, "runs/"+runID); run["purpose"] != "draft" || run["state"] != "queued" {
		t.Fatalf("draft request did not enqueue draft Run: %+v", run)
	}
	executor := f.s.cfg.Executor
	executor.DraftSubmitter = f.s.cfg.Flow
	defer executor.Close()
	scheduler := runtime.NewWakeupScheduler(f.b.DB, f.b.DB, executor, f.b.ServiceGeneration)
	started, err := scheduler.StepOnce(t.Context())
	p24Must(t, err)
	executor.Close()
	rows := p25Get(t, f, "decisions?status=pending_confirm")["items"].([]any)
	if started != 1 || len(rows) != 1 {
		stderr, _ := os.ReadFile(filepath.Join(f.dir, "logs", runID, "stderr.log"))
		t.Fatalf("real submitter did not persist one candidate: started=%d decisions=%+v stderr=%s", started, rows, stderr)
	}
	generated := rows[0].(map[string]any)
	if generated["run_id"] != runID || generated["task_id"] != "" || generated["kind"] != "need_clarification" ||
		!reflect.DeepEqual(generated["questions"], []any{"Which input?"}) || p25Get(t, f, "runs/"+runID)["state"] != "exited" {
		t.Fatalf("unexpected generated candidate: %+v", generated)
	}
	manual := postData(t, f, "decisions", map[string]any{"mode": "manual", "questions": []string{"What is the goal?"}}, "manual-draft")
	pool := postData(t, f, "quota-pools", map[string]any{"name": "shared", "kind": "budget", "unit": "token"}, "state-pool")
	state := p25Get(t, f, "state")
	if state["assistant_policy"].(map[string]any)["member_id"] != first ||
		state["counts"].(map[string]any)["pending_decisions"] != float64(2) ||
		len(state["decisions"].([]any)) != 2 || len(state["quota_pools"].([]any)) != 1 ||
		state["quota_pools"].([]any)[0].(map[string]any)["quota_pool_id"] != pool["quota_pool_id"] {
		t.Fatalf("state omitted P2-5 projections: %+v", state)
	}
	switched := put("switch", 2, second, secondAppt)
	if switched["version"] != float64(3) || switched["member_id"] != second || switched["appointment_revision_id"] != secondAppt ||
		switched["stale_decisions"] != float64(2) {
		t.Fatalf("unexpected hot switch: %+v", switched)
	}
	for _, d := range []map[string]any{generated, manual} {
		if got := p25Get(t, f, "decisions/"+d["decision_id"].(string)); got["status"] != "stale" || got["version"] != float64(2) {
			t.Fatalf("decision survived hot switch: %+v", got)
		}
	}
	cleared := put("clear", 3, nil, nil)
	if cleared["version"] != float64(4) || cleared["member_id"] != nil || cleared["appointment_revision_id"] != nil || cleared["stale_decisions"] != float64(0) {
		t.Fatalf("unexpected cleared policy: %+v", cleared)
	}
	state = p25Get(t, f, "state")
	if persisted := state["assistant_policy"].(map[string]any); persisted["member_id"] != nil || persisted["version"] != float64(4) ||
		state["counts"].(map[string]any)["pending_decisions"] != float64(0) {
		t.Fatalf("cleared policy was not reflected in state: %+v", state)
	}
	expect(t, p25Write(f, http.MethodPost, "decisions", "request-without-assistant", map[string]any{
		"mode": "assistant", "intent": "Draft work",
	}), 409, "invalid_transition")
}

func TestP25HTTPDraftCLI(t *testing.T) {
	if os.Getenv("XINGHE_P25_HTTP_DRAFT_HELPER") == "" {
		return
	}
	prompt, err := io.ReadAll(os.Stdin)
	p24Must(t, err)
	if !strings.Contains(string(prompt), "draft_request.json") || !slices.Contains(os.Args, "read-only") {
		t.Fatal("missing draft protocol or read-only CLI flag")
	}
	raw, err := os.ReadFile(filepath.Join("in", "draft_request.json"))
	p24Must(t, err)
	var req struct {
		Intent   string
		BaseRefs json.RawMessage `json:"base_refs"`
	}
	p24Must(t, json.Unmarshal(raw, &req))
	if req.Intent != "Clarify the release brief" {
		t.Fatalf("unexpected request: %+v", req)
	}
	candidate := fmt.Sprintf(`{"kind":"need_clarification","questions":["Which input?"],"base_refs":%s}`, req.BaseRefs)
	p24Must(t, os.WriteFile(filepath.Join("out", "draft.json"), []byte(candidate), 0600))
}

func TestP25DecisionLifecycleHTTP(t *testing.T) {
	f := setupP16(t)
	clarify := postData(t, f, "decisions", map[string]any{"mode": "manual", "kind": "need_clarification",
		"questions": []string{"Which input?"}, "partial_fields": map[string]any{"title": "Editing draft"}}, "clarify")
	path := "decisions/" + clarify["decision_id"].(string)
	if got := p25Get(t, f, path); got["status"] != "pending_confirm" || !reflect.DeepEqual(got["base_refs"], clarify["base_refs"]) {
		t.Fatalf("cannot read created decision: %+v", got)
	}
	updated := data(t, p25Write(f, http.MethodPatch, path, "edit", map[string]any{
		"expected_version": clarify["version"], "answers": map[string]string{"Which input?": "notes.md"},
	}), 200)
	if updated["version"] != float64(2) || updated["status"] != "pending_confirm" {
		t.Fatalf("unexpected edited decision: %+v", updated)
	}
	expect(t, p25Write(f, http.MethodPost, path+"/confirm", "false-confirmation", p25ConfirmBody(updated, false)), 403, "assistant_confirmation_required")
	expect(t, p25Write(f, http.MethodPost, path+"/confirm", "stale-version", p25ConfirmBody(clarify, true)), 409, "version_conflict")
	if after := p25Get(t, f, path); after["status"] != "pending_confirm" || after["version"] != updated["version"] {
		t.Fatalf("declined or outdated confirmation changed the candidate: %+v", after)
	}
	confirmed := data(t, p25Write(f, http.MethodPost, path+"/confirm", "confirm-clarification", p25ConfirmBody(updated, true)), 200)
	ids, ok := confirmed["draft_ids"].([]any)
	if confirmed["status"] != "confirmed" || !ok || len(ids) != 1 || confirmed["run_id"] != "" || confirmed["revision_id"] != nil {
		t.Fatalf("unexpected clarification response: %+v", confirmed)
	}
	draft := p25Get(t, f, "drafts/"+ids[0].(string))
	state := p25Get(t, f, "state")
	wakes, err := f.b.DB.ReadAfter(t.Context(), domain.ConsumerRuntimeWakeup, 0, 100)
	p24Must(t, err)
	if draft["status"] != "editing" || len(state["tasks"].([]any)) != 0 || len(state["runs"].([]any)) != 0 || len(wakes) != 0 {
		t.Fatalf("clarification published or woke formal work: draft=%+v wakes=%+v", draft, wakes)
	}

	rejected := postData(t, f, "decisions", map[string]any{"mode": "manual", "questions": []string{"Proceed?"}}, "for-rejection")
	rejectPath := "decisions/" + rejected["decision_id"].(string)
	rejection := data(t, p25Write(f, http.MethodPost, rejectPath+"/reject", "reject", map[string]any{
		"expected_version": rejected["version"], "reason": "No longer relevant",
	}), 200)
	if rejection["status"] != "rejected" || p25Get(t, f, rejectPath)["status"] != "rejected" {
		t.Fatalf("rejection was not persisted: %+v", rejection)
	}

	member, appointment := p25HTTPMember(t, f, "proposal-worker", nil)
	spec := map[string]any{"title": "Formal action", "goal": "Deliver work", "acceptance_criteria": []string{"Verified"}}
	expect(t, p25Write(f, http.MethodPost, "decisions", "unknown-proposal-field", map[string]any{
		"mode": "manual", "action": "create_task", "payload": map[string]any{
			"spec": map[string]any{"title": "Invalid", "unexpected": true},
		},
	}), 400, "invalid_request")
	proposal := postData(t, f, "decisions", map[string]any{"mode": "manual", "kind": "action_proposal", "action": "create_task",
		"payload": map[string]any{"spec": spec, "assign": true}}, "task-proposal")
	proposalPath := "decisions/" + proposal["decision_id"].(string)
	expect(t, p25Write(f, http.MethodPost, proposalPath+"/confirm", "atomic-failure", p25ConfirmBody(proposal, true)), 400, "invalid_request")
	state = p25Get(t, f, "state")
	if after := p25Get(t, f, proposalPath); after["status"] != "pending_confirm" || after["version"] != proposal["version"] ||
		len(state["tasks"].([]any)) != 0 || len(state["runs"].([]any)) != 0 {
		t.Fatalf("failed action partially committed: decision=%+v", after)
	}
	proposal = data(t, p25Write(f, http.MethodPatch, proposalPath, "edit-proposal", map[string]any{
		"expected_version": proposal["version"], "payload": map[string]any{"spec": spec, "assign": true,
			"assignment": map[string]any{"member_id": member, "appointment_revision_id": appointment}},
	}), 200)
	confirm := p25ConfirmBody(proposal, true)
	expect(t, p25Write(f, http.MethodPost, proposalPath+"/confirm", "proposal-without-confirmation", p25ConfirmBody(proposal, false)), 403, "assistant_confirmation_required")
	if state = p25Get(t, f, "state"); len(state["tasks"].([]any)) != 0 || len(state["runs"].([]any)) != 0 {
		t.Fatalf("unconfirmed action produced formal work: %+v", state)
	}
	formal := data(t, p25Write(f, http.MethodPost, proposalPath+"/confirm", "formal-action", confirm), 200)
	replay := data(t, p25Write(f, http.MethodPost, proposalPath+"/confirm", "formal-action", confirm), 200)
	if !reflect.DeepEqual(formal, replay) || formal["status"] != "confirmed" || formal["task_id"] == nil || formal["task_id"] == "" ||
		formal["run_id"] == nil || formal["run_id"] == "" ||
		formal["revision_id"] == nil || p25Get(t, f, proposalPath)["status"] != "confirmed" {
		t.Fatalf("action or replay differs from commit: %+v %+v", formal, replay)
	}
	state = p25Get(t, f, "state")
	wakes, err = f.b.DB.ReadAfter(t.Context(), domain.ConsumerRuntimeWakeup, 0, 100)
	p24Must(t, err)
	if len(state["tasks"].([]any)) != 1 || len(state["runs"].([]any)) != 1 || len(wakes) != 1 ||
		formal["run_id"] != string(wakes[0].Payload.RunID) {
		t.Fatalf("expected one committed task and wakeup: %+v", wakes)
	}
}

func TestP25DecisionBaselineDriftHTTP(t *testing.T) {
	f := setupP16(t)
	taskID, runID := p16Assigned(t, f, "baseline")
	taskPath := "tasks/" + taskID
	task := p25Get(t, f, taskPath)
	draft := postData(t, f, "decisions", map[string]any{"mode": "manual", "action": "cancel",
		"payload": map[string]any{"task_id": taskID, "reason": "Obsolete"},
		"base_refs": []any{map[string]any{"doc_type": "task", "doc_id": taskID, "revision_id": task["revision_id"],
			"current_revision": task["current_revision"], "spec_revision": task["spec_revision"]}},
	}, "drifted-proposal")
	submission := p16Deliver(t, f, runID)
	before := p25Get(t, f, taskPath)
	path := "decisions/" + draft["decision_id"].(string)
	if got := p25Get(t, f, path); got["status"] != "pending_confirm" {
		t.Fatalf("test needs a pending decision at confirm time: %+v", got)
	}
	for range 2 {
		expect(t, p25Write(f, http.MethodPost, path+"/confirm", "drift-confirmation", p25ConfirmBody(draft, true)), 409, "version_conflict")
	}
	after := p25Get(t, f, path)
	task = p25Get(t, f, taskPath)
	if after["status"] != "stale" || after["version"] != float64(2) || after["resolved_at"] == nil ||
		task["revision_id"] != before["revision_id"] || task["business_state"] != "submitted" ||
		task["active_submission"].(map[string]any)["id"] != submission {
		t.Fatalf("baseline conflict did not persist stale status without acting: %+v", after)
	}
}

func TestP25QuotaPoolHTTP(t *testing.T) {
	f := setupP16(t)
	pool := postData(t, f, "quota-pools", map[string]any{"name": "Shared quota", "kind": "budget", "unit": "token"}, "new-pool")
	poolID := pool["quota_pool_id"].(string)
	path := "quota-pools/" + poolID
	if pool["used_value"] != nil || pool["limit_value"] != nil || pool["measurement"] != "unknown" {
		t.Fatalf("creation filled unknown values: %+v", pool)
	}
	initial := p25Get(t, f, path)
	if at, ok := initial["observed_at"]; !ok || at != nil || initial["reserved_estimate"] != float64(0) || len(initial["usage_records"].([]any)) != 0 {
		t.Fatalf("unexpected unobserved pool: %+v", initial)
	}
	calibration := data(t, p25Write(f, http.MethodPost, path+"/calibrate", "calibrate-unknown", map[string]any{
		"expected_version": pool["version"], "used_value": nil, "unit": "token",
		"evidence": []any{map[string]any{"revision_id": "REV-SEED-PROJECT-INBOX-1"}},
	}), 200)
	calibrated := p25Get(t, f, path)
	records := calibrated["usage_records"].([]any)
	if calibration["version"] != float64(2) || calibration["measurement"] != "unknown" ||
		calibration["used_value"] != nil || calibration["limit_value"] != nil ||
		len(records) != 1 || records[0].(map[string]any)["id"] != calibration["usage_record_id"] ||
		records[0].(map[string]any)["amount"] != nil || calibrated["observed_at"] == nil || calibrated["observed_at"] != records[0].(map[string]any)["created_at"] {
		t.Fatalf("unexpected null calibration: %+v detail=%+v", calibration, calibrated)
	}
	patched := data(t, p25Write(f, http.MethodPatch, path, "set-limits", map[string]any{
		"expected_version": calibration["version"], "name": "Shared budget", "limit_value": 1, "used_value": 0, "measurement": "reported",
	}), 200)
	other := postData(t, f, "quota-pools", map[string]any{"name": "Unobserved", "kind": "window", "unit": "token"}, "other-pool")
	items := p25Get(t, f, "quota-pools")["items"].([]any)
	if patched["version"] != float64(3) || len(items) != 2 {
		t.Fatalf("pool PATCH or list did not reflect changes: %+v %+v", patched, items)
	}
	for _, item := range items {
		row := item.(map[string]any)
		switch row["quota_pool_id"] {
		case poolID:
			if row["name"] != "Shared budget" || row["used_value"] != float64(0) || row["limit_value"] != float64(1) || row["calibrated_at"] == nil {
				t.Fatalf("configured row lost values: %+v", row)
			}
		case other["quota_pool_id"]:
			if row["used_value"] != nil || row["limit_value"] != nil || row["calibrated_at"] != nil {
				t.Fatalf("nullable fields leaked across pool rows: %+v", row)
			}
		default:
			t.Fatalf("unexpected quota pool: %+v", row)
		}
	}
	type attempt struct {
		path, key string
		body      map[string]any
	}
	requests := make([]attempt, 0, 2)
	for _, name := range []string{"quota-worker-a", "quota-worker-b"} {
		member, appt := p25HTTPMember(t, f, name, map[string]any{"quota_pool_id": poolID})
		task := postData(t, f, "tasks", map[string]any{"spec": p23Spec("execution")}, name+"-task")
		requests = append(requests, attempt{"tasks/" + task["task_id"].(string) + "/assign", name + "-assign", map[string]any{
			"expected_revision": task["current_revision"], "expected_spec_revision": task["spec_revision"],
			"member_id": member, "appointment_revision_id": appt,
		}})
	}
	start := make(chan struct{})
	results := make(chan *httptest.ResponseRecorder, len(requests))
	for _, req := range requests {
		go func() {
			<-start
			results <- p25Write(f, http.MethodPost, req.path, req.key, req.body)
		}()
	}
	close(start)
	admitted, denied := 0, 0
	for range requests {
		w := <-results
		if w.Code == http.StatusOK {
			if got := data(t, w, 200); got["run_id"] == nil || got["run_id"] == "" {
				t.Fatalf("assignment omitted Run ID: %+v", got)
			}
			admitted++
		} else {
			expect(t, w, 409, "quota_exceeded")
			denied++
		}
	}
	detail := p25Get(t, f, path)
	if admitted != 1 || denied != 1 || detail["reserved_estimate"] != float64(1) ||
		detail["observed_at"] != calibrated["observed_at"] || !reflect.DeepEqual(detail["usage_records"], records) {
		t.Fatalf("shared pool lost or duplicated reservation: admitted=%d denied=%d detail=%+v", admitted, denied, detail)
	}
	p24Must(t, f.b.DB.View(t.Context(), func(r store.ReadRepository) error {
		page, err := r.List(domain.ListQuery{Kind: domain.ListRuns, Limit: 10})
		if err == nil && (len(page.Runs) != 1 || page.Runs[0].QuotaPoolID != domain.QuotaPoolID(poolID)) {
			t.Fatalf("unexpected admitted runs: %+v", page.Runs)
		}
		return err
	}))
}
