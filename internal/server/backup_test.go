package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brianuuuu/xinghe/internal/store"
)

func setupBackup(t *testing.T) *fixture {
	t.Helper()
	f := setup(t)
	m, err := store.NewBackupManager(f.b.DB, f.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	f.s.cfg.Backups = m
	return f
}
func awaitBackup(t *testing.T, f *fixture, id string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		v := data(t, f.req("GET", "/api/v1/backups/"+id, "", "", false, nil), 200)
		if v["status"] == "completed" {
			return v
		}
		if v["status"] == "failed" {
			t.Fatal(v)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("backup did not complete")
	return nil
}
func TestBackupEndpointsSecurity(t *testing.T) {
	f := setupBackup(t)
	routes := []string{"GET /api/v1/backups", "POST /api/v1/backups", "GET /api/v1/backups/id", "POST /api/v1/backups/id/restore"}
	for _, route := range routes {
		method, path, _ := strings.Cut(route, " ")
		expect(t, f.req(method, path, "{}", "", false, nil), 401, "unauthorized")
	}
	f.login(t)
	for _, route := range routes {
		method, path, _ := strings.Cut(route, " ")
		expect(t, f.req(method, path, "{}", "security", false, map[string]string{"Host": "evil.test"}), 403, "forbidden_host")
		expect(t, f.req(method, path, "{}", "security", false, map[string]string{"Origin": "http://evil.test"}), 403, "forbidden_origin")
		if method == "POST" {
			expect(t, f.req(method, path, "{}", "", false, nil), 428, "precondition_required")
			expect(t, f.req(method, path, "{}", "security", true, nil), 403, "forbidden_origin")
			expect(t, f.req(method, path, "{}", "security", true, map[string]string{"Origin": "http://127.0.0.1:5173"}), 403, "forbidden")
		}
	}
	expect(t, f.req("POST", "/api/v1/backups", `{}`, "empty", false, nil), 400, "invalid_request")
	expect(t, f.req("POST", "/api/v1/backups", `{"reason":"test","unknown":1}`, "unknown", false, nil), 400, "invalid_request")
	expect(t, f.req("GET", "/api/v1/backups/absent", "", "", false, nil), 404, "not_found")
}
func TestBackupEndpointsRoundTripReplay(t *testing.T) {
	f := setupBackup(t)
	f.login(t)
	headers := map[string]string{"Origin": "http://127.0.0.1:5173", "X-CSRF-Token": f.csrf}
	first := data(t, f.req("POST", "/api/v1/backups", `{"reason":"HTTP drill"}`, "backup", true, headers), 202)
	if first["status"] != "queued" {
		t.Fatal(first)
	}
	id := first["job_id"].(string)
	again := data(t, f.req("POST", "/api/v1/backups", `{ "reason" : "HTTP drill" }`, "backup", true, headers), 202)
	if fmt.Sprint(first) != fmt.Sprint(again) {
		t.Fatal("not exact replay", first, again)
	}
	expect(t, f.req("POST", "/api/v1/backups", `{"reason":"changed"}`, "backup", true, headers), 409, "idempotency_conflict")
	detail := awaitBackup(t, f, id)
	list := data(t, f.req("GET", "/api/v1/backups", "", "", true, nil), 200)
	if len(list["items"].([]any)) != 1 || detail["manifest_hash"] == "" {
		t.Fatal(list, detail)
	}
	for _, v := range []any{first, detail, list} {
		raw, _ := json.Marshal(v)
		for _, secret := range []string{f.token, f.csrf, f.credential, f.dir} {
			if strings.Contains(string(raw), secret) {
				t.Fatal("backup response leaks secret or path")
			}
		}
	}
	root, err := os.MkdirTemp("", "xinghe-p07-http-restore-")
	if err != nil {
		t.Fatal(err)
	}
	t.Log("retained HTTP restore:", root)
	dst := filepath.Join(root, "new")
	body, _ := json.Marshal(map[string]any{"destination": dst, "confirm_new_location": true})
	path := "/api/v1/backups/" + id + "/restore"
	expect(t, f.req("POST", path, `{"destination":"unused","confirm_new_location":false}`, "no-confirm", true, headers), 400, "invalid_request")
	restored := data(t, f.req("POST", path, string(body), "restore", true, headers), 202)
	replay := data(t, f.req("POST", path, string(body), "restore", true, headers), 202)
	if fmt.Sprint(restored) != fmt.Sprint(replay) || restored["status"] != "completed" || restored["service_generation"].(float64) != float64(f.b.ServiceGeneration+1) {
		t.Fatal(restored, replay)
	}
	changed, _ := json.Marshal(map[string]any{"destination": filepath.Join(root, "other"), "confirm_new_location": true})
	expect(t, f.req("POST", path, string(changed), "restore", true, headers), 409, "idempotency_conflict")
	expect(t, f.req("POST", path, string(body), "nonempty", true, headers), 400, "invalid_request")
	db, err := store.Open(context.Background(), store.OpenOptions{Path: filepath.Join(dst, "runtime.sqlite")})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.VerifyAdminSession(context.Background(), digest(f.token), time.Now()); err == nil {
		t.Fatal("restored session accepted")
	}
	// The current service and its original session remain usable.
	data(t, f.req("GET", "/api/v1/health", "", "", false, nil), 200)
}
