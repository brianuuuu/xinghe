package server

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/runtime"
	"github.com/brianuuuu/xinghe/internal/store"
)

func TestP24ReviewHTTP(t *testing.T) {
	for _, scenario := range []string{"reviewed", "old_review", "override"} {
		t.Run(scenario, func(t *testing.T) {
			f := setupP16(t)
			taskID, authorRun := p16Assigned(t, f, "author")
			path := "/api/v1/tasks/" + taskID
			post := func(action, key string, b any, status int) map[string]any {
				t.Helper()
				return data(t, f.req("POST", path+"/"+action, jsonBody(b), key, false, nil), status)
			}
			get := func(path string) map[string]any {
				t.Helper()
				return data(t, f.req("GET", path, "", "", false, nil), 200)
			}
			subID := p16Deliver(t, f, authorRun)
			author := get("/api/v1/runs/" + authorRun)
			source := get(path)
			rev := source["current_revision"]
			spec := source["spec_revision"]
			b := map[string]any{"expected_revision": rev, "expected_spec_revision": spec, "submission_id": subID,
				"reviewer_id": author["member_id"], "appointment_revision_id": author["appointment_revision_id"], "assign_review": false}
			expect(t, f.req("POST", path+"/review", jsonBody(b), "self-review", false, nil), 400, "invalid_request")

			role := postData(t, f, "roles", map[string]any{"name": "review role"}, "review-role")
			reviewerBody := map[string]any{"name": "reviewer", "harness": "codex", "model": "fixed"}
			if scenario == "reviewed" {
				exe, err := os.Executable()
				p24Must(t, err)
				t.Setenv("XINGHE_P24_REVIEW_HELPER", "1")
				reviewerBody["cli_config"] = map[string]any{"executable": exe, "args": []string{"-test.run=^TestP24ReviewCLI$", "--"}}
			}
			reviewer := postData(t, f, "members", reviewerBody, "reviewer")
			appointment := postData(t, f, "appointments", map[string]any{"member_id": reviewer["member_id"], "role_revision_id": role["revision_id"]}, "review-appt")
			b["reviewer_id"], b["appointment_revision_id"] = reviewer["member_id"], appointment["revision_id"]
			manual := post("review", "manual-review", b, 201)
			if _, ok := manual["run_id"]; ok || manual["revision_id"] == manual["review_revision_id"] {
				t.Fatal(manual)
			}
			if replay := post("review", "manual-review", b, 201); !reflect.DeepEqual(manual, replay) {
				t.Fatal("review replay changed its response", manual, replay)
			}
			manualID := manual["review_task_id"].(string)
			manualTask := get("/api/v1/tasks/" + manualID)
			if manualTask["active_run"] != nil || !reflect.DeepEqual(manualTask["task"].(map[string]any)["file_scope"], []any{}) {
				t.Fatal(manualTask)
			}

			b["expected_revision"], b["assign_review"], b["unknown_quota_ack"] = manual["current_revision"], true, true
			created := post("review", "start-review", b, 201)
			runID := created["run_id"].(string)
			if run := get("/api/v1/runs/" + runID); run["purpose"] != "review" || run["state"] != "queued" {
				t.Fatal(run)
			}
			wakeups, err := f.b.DB.ReadAfter(t.Context(), domain.ConsumerRuntimeWakeup, 0, 100)
			p24Must(t, err)
			if len(wakeups) != 2 || string(wakeups[1].Payload.RunID) != runID {
				t.Fatal("expected only author and assigned review wakeups", wakeups)
			}
			source = get(path)
			if source["business_state"] != "reviewing" || len(source["reviews"].([]any)) != 2 {
				t.Fatal(source)
			}
			accept := map[string]any{"expected_revision": source["current_revision"], "expected_spec_revision": spec, "submission_id": subID}
			if scenario == "override" {
				expect(t, f.req("POST", path+"/accept", jsonBody(accept), "without-override", false, nil), 409, "invalid_transition")
				accept["override"] = true
				expect(t, f.req("POST", path+"/accept", jsonBody(accept), "without-reason", false, nil), 400, "invalid_request")
				accept["reason"] = "管理员复核了原始证据"
				accepted := post("accept", "override-review", accept, 200)
				run := get("/api/v1/runs/" + runID)
				if run["state"] != "exited" || run["stop_requested_at"] == nil {
					t.Fatal("overridden review was not stopped", run)
				}
				exporter, err := store.NewRevisionExporter(f.b.DB, f.dir)
				p24Must(t, err)
				_, err = exporter.SyncOnce(t.Context(), 1000)
				p24Must(t, err)
				raw, err := os.ReadFile(filepath.Join(f.dir, "exports", "changes", accepted["change_id"].(string)+".json"))
				p24Must(t, err)
				var change domain.Change
				p24Must(t, json.Unmarshal(raw, &change))
				if change.Action != "accept" || change.Reason != "override=true\n"+accept["reason"].(string) ||
					len(change.BeforeRefs) != 2 || string(change.BeforeRefs[1].SubmissionID) != subID {
					t.Fatal(change)
				}
				return
			}

			var reviewSubID string
			if scenario == "reviewed" {
				executor := f.s.cfg.Executor
				executor.Submitter = f.s.cfg.Flow
				executor.OnHelpBlock = f.s.cfg.Flow.RecordHelpBlock
				defer executor.Close()
				scheduler := runtime.NewWakeupScheduler(f.b.DB, f.b.DB, executor, f.b.ServiceGeneration)
				n, err := scheduler.StepOnce(t.Context())
				p24Must(t, err)
				executor.Close()
				if n != 1 {
					t.Fatal("expected one review launch", n)
				}
				reviewTask := get("/api/v1/tasks/" + created["review_task_id"].(string))
				if reviewTask["active_submission"] == nil {
					stderr, _ := os.ReadFile(filepath.Join(f.dir, "logs", runID, "stderr.log"))
					t.Fatalf("review CLI did not deliver; stderr %s", stderr)
				}
				sub := reviewTask["active_submission"].(map[string]any)
				reviewSubID = sub["id"].(string)
				if sub["base_snapshot_hash"] != "" || sub["result_snapshot_hash"] != "" || sub["patch_object_hash"] != "" {
					t.Fatal(sub)
				}
			} else {
				reviewSubID = p16Deliver(t, f, runID)
			}
			source = get(path)
			if source["business_state"] != "awaiting_acceptance" {
				t.Fatal(source)
			}
			submissionPath := "/api/v1/submissions/" + subID
			p24ReviewValidity(t, get(submissionPath), reviewSubID, true)
			p24ReviewValidity(t, source, reviewSubID, true)
			accept["expected_revision"], accept["review_submission_id"] = source["current_revision"], reviewSubID
			if scenario == "old_review" {
				returned := post("return", "return-author", map[string]any{"expected_revision": source["current_revision"], "expected_spec_revision": spec, "submission_id": subID, "reason": "重新验证"}, 200)
				reassigned := post("assign", "reassign-author", map[string]any{"expected_revision": returned["current_revision"], "expected_spec_revision": returned["spec_revision"],
					"member_id": author["member_id"], "appointment_revision_id": author["appointment_revision_id"], "unknown_quota_ack": true}, 200)
				second := p16Deliver(t, f, reassigned["run_id"].(string))
				source = get(path)
				if second == subID || source["business_state"] != "submitted" {
					t.Fatal(source, second)
				}
				p24ReviewValidity(t, source, reviewSubID, false)
				p24ReviewValidity(t, get(submissionPath), reviewSubID, false)
				accept["expected_revision"], accept["expected_spec_revision"], accept["submission_id"] = source["current_revision"], source["spec_revision"], second
				expect(t, f.req("POST", path+"/accept", jsonBody(accept), "old-evidence", false, nil), 409, "input_changed")
				return
			}
			post("accept", "accept-reviewed", accept, 200)
			if got := get(path); got["business_state"] != "accepted" {
				t.Fatal(got)
			}
		})
	}
}

func p24ReviewValidity(t *testing.T, detail map[string]any, subID string, valid bool) {
	t.Helper()
	for _, item := range detail["reviews"].([]any) {
		review := item.(map[string]any)
		if review["review_submission_id"] == subID {
			if review["valid"] != valid {
				t.Fatal(review)
			}
			return
		}
	}
	t.Fatal("review missing", subID, detail["reviews"])
}

func p24Must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestP24ReviewCLI(t *testing.T) {
	if os.Getenv("XINGHE_P24_REVIEW_HELPER") != "1" {
		return
	}
	prompt, err := io.ReadAll(os.Stdin)
	p24Must(t, err)
	if !strings.Contains(string(prompt), "review_copies.json") {
		t.Fatal("missing review copy metadata instruction")
	}
	raw, err := os.ReadFile(filepath.Join("in", "review_copies.json"))
	p24Must(t, err)
	var copies runtime.ReviewCopyPaths
	p24Must(t, json.Unmarshal(raw, &copies))
	if copies.ReviewCopyDir != "" || copies.TestCopyDir != "" {
		t.Fatal("directory-free author input unexpectedly created copies")
	}
	raw, err = os.ReadFile(filepath.Join("in", "protocol.json"))
	p24Must(t, err)
	var protocol map[string]any
	p24Must(t, json.Unmarshal(raw, &protocol))
	if protocol["purpose"] != "review" || len(protocol["input_refs"].([]any)) != 2 {
		t.Fatal(protocol)
	}
	report := "hello\n"
	result := map[string]any{"outcome": "completed", "summary": "checked", "checks": []any{}, "artifacts": []any{},
		"block_reason": nil, "block_evidence_refs": []any{},
		"report": map[string]any{"path": "report.md", "sha256": digest(report), "size": len(report), "media_type": "text/markdown"}}
	for _, key := range []string{"schema_version", "run_id", "task_id", "task_revision_id", "spec_revision", "member_id",
		"appointment_revision_id", "lease_epoch", "service_generation", "input_refs", "binding_version", "target_submission_id"} {
		result[key] = protocol[key]
	}
	p24Must(t, os.WriteFile(filepath.Join("out", "report.md"), []byte(report), 0600))
	p24Must(t, os.WriteFile(filepath.Join("out", "result.json"), []byte(jsonBody(result)), 0600))
	fmt.Println("review fixture delivered")
	os.Exit(0)
}
