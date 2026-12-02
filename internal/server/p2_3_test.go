package server

import (
	"net/http"
	"reflect"
	"testing"
)

func p23Spec(kind string) map[string]any {
	return map[string]any{"title": "orchestration", "goal": "deliver", "acceptance_criteria": []string{"verified"}, "kind": kind}
}

func TestP23ChildGraphAndDecomposition(t *testing.T) {
	f := setupP16(t)
	p := postData(t, f, "tasks", map[string]any{"spec": p23Spec("group")}, "root")
	rootID := p["task_id"].(string)
	root := "/api/v1/tasks/" + rootID
	post := func(path, key string, b any, status int) map[string]any {
		t.Helper()
		return data(t, f.req(http.MethodPost, root+path, jsonBody(b), key, false, nil), status)
	}
	expect(t, f.req(http.MethodPost, root+"/children", `{"mode":"draft"}`, "missing", false, nil), 428, "precondition_required")
	expect(t, f.req(http.MethodPost, root+"/children", `{"mode":"draft","expected_revision":2,"expected_spec_revision":1}`, "stale", false, nil), 409, "version_conflict")
	draft := post("/children", "child-draft", map[string]any{"mode": "draft", "expected_revision": 1, "expected_spec_revision": 1, "spec": map[string]any{"title": "partial"}}, 201)
	if draft["version"] != float64(1) {
		t.Fatal(draft)
	}
	draftPath := "/api/v1/drafts/" + draft["draft_id"].(string)
	d := data(t, f.req(http.MethodGet, draftPath, "", "", false, nil), 200)
	if d["draft_json"].(map[string]any)["parent_task_id"] != rootID || d["status"] != "editing" {
		t.Fatal(d)
	}

	spec := p23Spec("execution")
	spec["depends_on"] = []string{rootID}
	b := map[string]any{"mode": "publish", "expected_revision": 1, "expected_spec_revision": 1, "spec": spec}
	expect(t, f.req(http.MethodPost, root+"/children", jsonBody(b), "ancestor", false, nil), 400, "invalid_request")
	delete(spec, "depends_on")
	spec["presentation"] = map[string]any{"lane": "main", "stage": "build", "order": 2, "Extras": map[string]any{"PhaseID": "01"}}
	upstream := post("/children", "child", b, 201)
	spec["depends_on"] = []string{upstream["task_id"].(string)}
	downstream := post("/children", "second-child", b, 201)
	read := data(t, f.req(http.MethodGet, root+"/children", "", "", false, nil), 200)
	nodes := read["tasks"].([]any)
	edges := read["edges"].([]any)
	ready := read["readiness"].(map[string]any)
	wantEdge := map[string]any{"from": upstream["task_id"], "to": downstream["task_id"]}
	if len(nodes) != 2 || len(edges) != 1 || !reflect.DeepEqual(edges[0], wantEdge) ||
		ready[upstream["task_id"].(string)].(map[string]any)["assignable"] != true ||
		ready[downstream["task_id"].(string)].(map[string]any)["assignable"] != false {
		t.Fatal(read)
	}
	for _, node := range nodes {
		n := node.(map[string]any)
		p := n["presentation"].(map[string]any)
		if n["parent_task_id"] != rootID || p["lane"] != "main" || p["order"] != float64(2) || p["Extras"].(map[string]any)["PhaseID"] != "01" {
			t.Fatal(node)
		}
	}
	batch := map[string]any{"expected_revision": 1, "expected_spec_revision": 1, "mode": "manual", "children": []map[string]any{
		{"local_key": "a", "spec": p23Spec("execution"), "depends_on_keys": []string{"b"}},
		{"local_key": "b", "spec": p23Spec("execution"), "depends_on_keys": []string{"a"}},
	}}
	expect(t, f.req(http.MethodPost, root+"/decompose", jsonBody(batch), "cycle", false, nil), 400, "invalid_request")
	delete(batch["children"].([]map[string]any)[0], "depends_on_keys")
	v := post("/decompose", "batch", batch, 201)
	if batchDrafts := v["drafts"].([]any); len(batchDrafts) != 2 || batchDrafts[0].(map[string]any)["version"] != float64(1) ||
		!reflect.DeepEqual(v, post("/decompose", "batch", batch, 201)) {
		t.Fatal(v)
	}
	decision := post("/decompose", "assistant", map[string]any{"mode": "assistant", "intent": "prepare a proposal", "expected_revision": 1, "expected_spec_revision": 1}, 201)
	if decision["decision_id"] == "" || decision["decision_id"] == nil {
		t.Fatal(decision)
	}
	after := data(t, f.req(http.MethodGet, root+"/children", "", "", false, nil), 200)
	if !reflect.DeepEqual(after, read) {
		t.Fatal("drafting changed the published graph", after)
	}
}

func TestP23AcceptancePublicationAndCrossProjectMoves(t *testing.T) {
	f := setupP16(t)
	dst := postData(t, f, "projects", map[string]any{"name": "target", "goal": "deliver"}, "target")["project_id"]
	pub := postData(t, f, "tasks", map[string]any{"acceptance_node": true, "spec": p23Spec("execution")}, "acceptance-plan")
	rootID := pub["task_id"].(string)
	path := "/api/v1/tasks/" + rootID
	detail := data(t, f.req(http.MethodGet, path, "", "", false, nil), 200)
	if detail["task"].(map[string]any)["kind"] != "group" {
		t.Fatal(detail)
	}
	getGraph := func() map[string]any {
		t.Helper()
		return data(t, f.req(http.MethodGet, path+"/children", "", "", false, nil), 200)
	}
	graph := getGraph()
	if len(graph["tasks"].([]any)) != 2 || len(graph["edges"].([]any)) != 1 || pub["run_id"] != "" {
		t.Fatal(pub, graph)
	}
	childID := graph["tasks"].([]any)[0].(map[string]any)["task_id"].(string)
	move := map[string]any{"project_id": dst, "expected_revision": 1, "expected_spec_revision": 1}
	expect(t, f.req(http.MethodPatch, path, jsonBody(map[string]any{"project_id": dst}), "no-baseline", false, nil), 428, "precondition_required")
	expect(t, f.req(http.MethodPatch, "/api/v1/tasks/"+childID, jsonBody(move), "split", false, nil), 400, "invalid_request")
	move["spec_patch"] = map[string]any{"title": "mixed"}
	expect(t, f.req(http.MethodPatch, path, jsonBody(move), "mixed", false, nil), 400, "invalid_request")
	delete(move, "spec_patch")
	result := data(t, f.req(http.MethodPatch, path, jsonBody(move), "move-tree", false, nil), 200)
	if result["task_id"] != rootID || result["current_revision"] != float64(2) || result["spec_revision"] != float64(2) {
		t.Fatal(result)
	}
	for _, v := range getGraph()["tasks"].([]any) {
		n := v.(map[string]any)
		if n["project_id"] != dst || n["current_revision"] != float64(2) || n["spec_revision"] != float64(2) {
			t.Fatal(n)
		}
	}
	expect(t, f.req(http.MethodPatch, path, jsonBody(move), "stale-tree", false, nil), 409, "version_conflict")

	d := postData(t, f, "drafts", map[string]any{"partial_fields": map[string]any{"file_scope": []string{"src/**"}}}, "new-draft")
	dp := "/api/v1/drafts/" + d["draft_id"].(string)
	changeProject := map[string]any{"project_id": dst, "expected_version": 1}
	expect(t, f.req(http.MethodPatch, dp, jsonBody(changeProject), "scope", false, nil), 400, "invalid_request")
	changeProject["patch"] = map[string]any{"file_scope": []string{}}
	result = data(t, f.req(http.MethodPatch, dp, jsonBody(changeProject), "move-draft", false, nil), 200)
	updated := data(t, f.req(http.MethodGet, dp, "", "", false, nil), 200)
	if result["version"] != float64(2) || updated["project_id"] != dst || updated["draft_json"].(map[string]any)["project_id"] != dst {
		t.Fatal(result, updated)
	}
	result = postData(t, f, dp[len("/api/v1/"):]+"/publish", map[string]any{"expected_version": 2, "spec": p23Spec("execution"), "acceptance_node": true}, "publish-draft-tree")
	published := data(t, f.req(http.MethodGet, "/api/v1/tasks/"+result["task_id"].(string), "", "", false, nil), 200)
	if published["project_id"] != dst || published["task"].(map[string]any)["kind"] != "group" {
		t.Fatal(published)
	}
}

func TestP23GroupSummarizeAndAcceptHTTP(t *testing.T) {
	f := setupP16(t)
	pub := postData(t, f, "tasks", map[string]any{"spec": p23Spec("group")}, "group")
	path := "/api/v1/tasks/" + pub["task_id"].(string)
	spec := p23Spec("acceptance")
	spec["inputs"] = []map[string]any{{"revision_id": "REV-SEED-PROJECT-INBOX-1"}}
	child := data(t, f.req(http.MethodPost, path+"/children", jsonBody(map[string]any{
		"mode": "publish", "expected_revision": 1, "expected_spec_revision": 1, "spec": spec,
	}), "child", false, nil), 201)
	accepted := data(t, f.req(http.MethodPost, "/api/v1/tasks/"+child["task_id"].(string)+"/accept",
		`{"expected_revision":1,"expected_spec_revision":1}`, "accept-child", false, nil), 200)
	after := data(t, f.req(http.MethodGet, path, "", "", false, nil), 200)
	if after["business_state"] != "published" || after["readiness"].(map[string]any)["summarizable"] != true {
		t.Fatal(after)
	}
	summary := map[string]any{"summarize": true, "expected_revision": 1, "expected_spec_revision": 1, "summary": "group summary"}
	expect(t, f.req(http.MethodPatch, path, jsonBody(summary), "no-aggregate", false, nil), 409, "input_changed")
	refs := []map[string]any{{"revision_id": accepted["revision_id"]}}
	delete(summary, "summarize")
	summary["aggregate_refs"] = refs
	v := data(t, f.req(http.MethodPost, path+"/summarize", jsonBody(summary), "summarize", false, nil), 200)
	replay := data(t, f.req(http.MethodPost, path+"/summarize", jsonBody(summary), "summarize", false, nil), 200)
	if !reflect.DeepEqual(v, replay) {
		t.Fatal(v, replay)
	}
	after = data(t, f.req(http.MethodGet, path, "", "", false, nil), 200)
	if after["business_state"] != "submitted" || v["current_revision"] != float64(2) || after["readiness"].(map[string]any)["acceptable"] != true {
		t.Fatal(v, after)
	}
	expect(t, f.req(http.MethodPost, path+"/accept", `{"expected_revision":2,"expected_spec_revision":1}`, "missing-aggregate", false, nil), 400, "invalid_request")
	b := map[string]any{"expected_revision": 2, "expected_spec_revision": 1, "aggregate_refs": refs}
	expect(t, f.req(http.MethodPost, path+"/accept", jsonBody(b), "accept-group", false, nil), 200, "")
	after = data(t, f.req(http.MethodGet, path, "", "", false, nil), 200)
	if after["business_state"] != "accepted" {
		t.Fatal(after)
	}
}
