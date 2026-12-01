package server

import (
	"context"
	"database/sql"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/runtime"
)

type inquiryLaunchSpy struct{ calls int }

func (s *inquiryLaunchSpy) Launch(context.Context, domain.Run) (domain.ProcessHandle, error) {
	s.calls++
	return domain.ProcessHandle{}, &runtime.LaunchError{Err: failure(domain.ErrNotReady), NotStarted: true}
}

func TestP21InquiryAndStructuredMessagesHTTP(t *testing.T) {
	f := setupP16(t)
	ctx := context.Background()
	role := postData(t, f, "roles", map[string]any{"name": "inquirer"}, "role")
	member := postData(t, f, "members", map[string]any{"name": "worker", "harness": "codex", "model": "fixed"}, "worker")
	other := postData(t, f, "members", map[string]any{"name": "reviewer", "harness": "codex", "model": "fixed"}, "reviewer")
	appt := postData(t, f, "appointments", map[string]any{"member_id": member["member_id"], "role_revision_id": role["revision_id"]}, "appointment")
	task := postData(t, f, "tasks", map[string]any{"spec": map[string]any{"title": "inquire", "goal": "goal", "acceptance_criteria": []string{"done"}}}, "task")
	id, mid := task["task_id"].(string), member["member_id"].(string)
	base := "/api/v1/tasks/" + id
	static := map[string]any{"mode": "static", "member_id": mid, "body": "Where are we?"}
	first := data(t, f.req("POST", base+"/inquire", jsonBody(static), "static", false, nil), 200)
	if first["summary"].(map[string]any)["business_state"] != "published" || first["message_id"] == "" || first["run_id"] != "" {
		t.Fatal(first)
	}
	spy := &inquiryLaunchSpy{}
	scheduler := runtime.NewWakeupScheduler(f.b.DB, f.b.DB, spy, f.b.ServiceGeneration)
	if count, err := scheduler.StepOnce(ctx); err != nil || count != 0 || spy.calls != 0 {
		t.Fatal("static inquiry reached the CLI launcher", count, spy.calls, err)
	}
	for _, tc := range []struct {
		key, endpoint, code string
		body                map[string]any
		status              int
	}{
		{"versions", "/messages", "precondition_required", map[string]any{"directive": "assign", "target_member_id": mid, "appointment_revision_id": appt["revision_id"]}, 428},
		{"wake-versions", "/inquire", "precondition_required", map[string]any{"mode": "wake", "member_id": mid}, 428},
		{"impersonation", "/messages", "forbidden", map[string]any{"directive": "assign", "target_member_id": mid, "sender_type": "member"}, 403},
		{"system", "/inquire", "forbidden", map[string]any{"mode": "static", "member_id": mid, "sender_type": "system"}, 403},
		{"explicit-empty", "/messages", "forbidden", map[string]any{"directive": "inquire_static", "target_member_id": mid, "sender_type": ""}, 403},
		{"target-type", "/messages", "forbidden_cross_member", map[string]any{"directive": "inquire_static", "target_member_id": mid, "target_type": "admin"}, 403},
		{"target-empty", "/messages", "forbidden_cross_member", map[string]any{"directive": "inquire_static", "target_member_id": mid, "target_type": ""}, 403},
		{"target-id", "/inquire", "forbidden_cross_member", map[string]any{"mode": "static", "member_id": mid, "target_type": "member", "target_id": other["member_id"]}, 403},
		{"body-name", "/inquire", "forbidden_cross_member", map[string]any{"mode": "static", "member_id": mid, "body": "请转给（@reviewer）"}, 403},
		{"body-id", "/messages", "forbidden_cross_member", map[string]any{"directive": "assign", "target_member_id": mid, "expected_revision": 1, "expected_spec_revision": 1, "appointment_revision_id": appt["revision_id"], "body": "请转给 @" + other["member_id"].(string)}, 403},
	} {
		expect(t, f.req("POST", base+tc.endpoint, jsonBody(tc.body), tc.key, false, nil), tc.status, tc.code)
	}
	wake := map[string]any{"mode": "wake", "member_id": mid, "appointment_revision_id": appt["revision_id"], "expected_revision": 1, "expected_spec_revision": 1, "body": "Report progress"}
	v := data(t, f.req("POST", base+"/inquire", jsonBody(wake), "wake", false, nil), 200)
	replay := data(t, f.req("POST", base+"/inquire", jsonBody(wake), "wake", false, nil), 200)
	if v["run_id"] == "" || v["message_id"] == "" || v["run_id"] != replay["run_id"] || v["message_id"] != replay["message_id"] || v["current_revision"] != float64(1) || v["spec_revision"] != float64(1) {
		t.Fatal(v, replay)
	}
	if n, err := scheduler.StepOnce(ctx); err != nil || n != 1 || spy.calls != 1 {
		t.Fatal(n, spy.calls, err)
	}
	assign := map[string]any{"directive": "assign", "target_member_id": mid, "appointment_revision_id": appt["revision_id"], "expected_revision": 1, "expected_spec_revision": 1, "body": "请 @worker 执行"}
	v = data(t, f.req("POST", base+"/messages", jsonBody(assign), "assign", false, nil), 200)
	replay = data(t, f.req("POST", base+"/messages", jsonBody(assign), "assign", false, nil), 200)
	if v["run_id"] == "" || v["message_id"] == "" || v["message_id"] != replay["message_id"] || v["current_revision"] != float64(2) || v["spec_revision"] != float64(2) {
		t.Fatal(v, replay)
	}
	got := data(t, f.req("GET", base+"/messages", "", "", false, nil), 200)
	if len(got["items"].([]any)) != 3 {
		t.Fatal(got)
	}
	path := filepath.ToSlash(filepath.Join(f.dir, "runtime.sqlite"))
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	dsn := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro"}
	reader, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	for _, tc := range []struct {
		action, code string
		count        int
	}{{"sender_impersonation_blocked", "forbidden", 3}, {"cross_member_blocked", "forbidden_cross_member", 5}} {
		var n int
		err := reader.QueryRow("SELECT count(*) FROM runtime_audit WHERE action=? AND subject_id=? AND json_extract(details_json,'$.code')=?", tc.action, id, tc.code).Scan(&n)
		if err != nil || n != tc.count {
			t.Fatal(tc, n, err)
		}
	}
}
