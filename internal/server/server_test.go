package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brianuuuu/xinghe/internal/docflow"
	"github.com/brianuuuu/xinghe/internal/runtime"
	"github.com/brianuuuu/xinghe/internal/store"
)

type fixture struct {
	s                            *Server
	b                            *store.BootstrapResult
	dir, credential, token, csrf string
	cookie                       *http.Cookie
}

func setup(t *testing.T) *fixture {
	t.Helper()
	dir, e := os.MkdirTemp("", "xinghe-p06-server-")
	if e != nil {
		t.Fatal(e)
	}
	t.Log("retained database:", dir)
	b, e := store.Bootstrap(context.Background(), store.BootstrapOptions{DataDir: dir})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { b.Close() })
	o, e := store.NewObjectStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	credential := RandomCredential()
	s := New(Config{Hosts: []string{"127.0.0.1:8787"}, Origins: []string{"http://127.0.0.1:8173"}, Sessions: b.DB, Flow: docflow.NewService(b.DB, o), Probe: b.Probe, AdminUsername: "admin", AdminPassword: credential})
	return &fixture{s: s, b: b, dir: dir, credential: credential}
}
func (f *fixture) req(method, path, body, key string, cookie bool, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1:8787"+path, strings.NewReader(body))
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	if cookie && f.cookie != nil {
		r.AddCookie(f.cookie)
	} else if f.token != "" {
		r.Header.Set("Authorization", "Bearer "+f.token)
	}
	for k, v := range headers {
		if k == "Host" {
			r.Host = v
		} else {
			r.Header.Set(k, v)
		}
	}
	w := httptest.NewRecorder()
	f.s.Handler().ServeHTTP(w, r)
	return w
}
func expect(t *testing.T, w *httptest.ResponseRecorder, status int, code string) map[string]any {
	t.Helper()
	if w.Code != status {
		t.Fatalf("want %d got %d: %s", status, w.Code, w.Body.String())
	}
	if w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatal("missing security headers")
	}
	var v map[string]any
	if e := json.Unmarshal(w.Body.Bytes(), &v); e != nil {
		t.Fatal(e)
	}
	if len(v) != 4 {
		t.Fatal("envelope", v)
	}
	if code != "" {
		if v["error"].(map[string]any)["code"] != code {
			t.Fatal(v)
		}
	}
	return v
}
func data(t *testing.T, w *httptest.ResponseRecorder, status int) map[string]any {
	return expect(t, w, status, "")["data"].(map[string]any)
}
func (f *fixture) login(t *testing.T) {
	t.Helper()
	w := f.req("POST", "/api/v1/auth/session", `{"username":"admin","password":"`+f.credential+`"}`, "", false, nil)
	v := data(t, w, 201)
	f.token = v["token"].(string)
	f.csrf = v["csrf_token"].(string)
	f.cookie = w.Result().Cookies()[0]
	if !f.cookie.HttpOnly || f.cookie.Path != "/" || f.cookie.SameSite != http.SameSiteStrictMode {
		t.Fatal("unsafe cookie")
	}
}
func TestAllEndpointsRequireSession(t *testing.T) {
	f := setup(t)
	for _, route := range []string{"GET /api/v1/health", "GET /api/v1/projects", "GET /api/v1/drafts", "POST /api/v1/drafts", "GET /api/v1/drafts/a", "PATCH /api/v1/drafts/a", "DELETE /api/v1/drafts/a", "POST /api/v1/drafts/a/publish", "POST /api/v1/tasks", "GET /api/v1/tasks", "GET /api/v1/tasks/a", "GET /api/v1/revisions/a", "GET /api/v1/auth/session", "DELETE /api/v1/auth/session", "GET /api/health"} {
		method, path, _ := strings.Cut(route, " ")
		expect(t, f.req(method, path, "{}", "", false, nil), 401, "unauthorized")
	}
}
func TestLoginRateLimitAndDefaultCredentials(t *testing.T) {
	f := setup(t)
	var wg sync.WaitGroup
	statuses := make(chan int, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses <- f.req("POST", "/api/v1/auth/session", `{"username":"admin","password":"`+f.credential+`"}`, "", false, nil).Code
		}()
	}
	wg.Wait()
	close(statuses)
	for status := range statuses {
		if status != 201 {
			t.Fatalf("want 201 got %d", status)
		}
	}
	for i := 0; i < 8; i++ {
		expect(t, f.req("POST", "/api/v1/auth/session", `{"username":"admin","password":"bad"}`, "", false, nil), 401, "unauthorized")
	}
	w := f.req("POST", "/api/v1/auth/session", `{"username":"admin","password":"bad"}`, "", false, nil)
	expect(t, w, 429, "rate_limited")
	if w.Header().Get("Retry-After") == "" {
		t.Fatal("missing retry-after")
	}
	defaultSrv := New(Config{Hosts: []string{"127.0.0.1:8787"}, Sessions: f.b.DB, Probe: f.b.Probe})
	req := httptest.NewRequest("POST", "http://127.0.0.1:8787/api/v1/auth/session", strings.NewReader(`{"username":"admin","password":"admin"}`))
	rec := httptest.NewRecorder()
	defaultSrv.Handler().ServeHTTP(rec, req)
	v := data(t, rec, 201)
	if v["principal_id"] != "admin" {
		t.Fatal(v)
	}
}
func TestSecurityBoundary(t *testing.T) {
	f := setup(t)
	f.login(t)
	expect(t, f.req("GET", "/api/v1/health", "", "", false, map[string]string{"Host": "evil.test:8787"}), 403, "forbidden_host")
	for _, origin := range []string{"http://evil.test", "null", "*", "", "http://127.0.0.1:8173.evil.test"} {
		expect(t, f.req("GET", "/api/v1/health", "", "", false, map[string]string{"Origin": origin}), 403, "forbidden_origin")
	}
	expect(t, f.req("POST", "/api/v1/drafts", "{}", "k", true, nil), 403, "forbidden_origin")
	for _, csrf := range []string{"", "wrong"} {
		expect(t, f.req("POST", "/api/v1/drafts", "{}", "k", true, map[string]string{"Origin": "http://127.0.0.1:8173", "X-CSRF-Token": csrf}), 403, "forbidden")
	}
	data(t, f.req("POST", "/api/v1/drafts", "{}", "good", true, map[string]string{"Origin": "http://127.0.0.1:8173", "X-CSRF-Token": f.csrf}), 201)
	data(t, f.req("GET", "/api/v1/health", "", "", false, nil), 200)
	data(t, f.req("GET", "/api/v1/health", "", "", true, nil), 200)
}
func TestGenerationAndLogout(t *testing.T) {
	f := setup(t)
	f.login(t)
	session, e := f.b.DB.VerifyAdminSession(context.Background(), digest(f.token), time.Now())
	if e != nil {
		t.Fatal(e)
	}
	expect(t, f.req("DELETE", "/api/v1/auth/session", "", "", false, nil), 428, "precondition_required")
	v := data(t, f.req("DELETE", "/api/v1/auth/session", "", "logout", true, map[string]string{"Origin": "http://127.0.0.1:8173", "X-CSRF-Token": f.csrf}), 200)
	at, e := f.b.DB.RevokeAdminSession(context.Background(), session.ID, time.Now().Add(time.Hour))
	if e != nil || at.Format(time.RFC3339Nano) != v["revoked_at"] {
		t.Fatal("revoked row must remain, timestamp immutable", at, e)
	}
	for _, cookie := range []bool{false, true} {
		expect(t, f.req("GET", "/api/v1/health", "", "", cookie, nil), 401, "unauthorized")
	}
	f2 := setup(t)
	f2.login(t)
	if e = f2.b.Close(); e != nil {
		t.Fatal(e)
	}
	b, e := store.Bootstrap(context.Background(), store.BootstrapOptions{DataDir: f2.dir})
	if e != nil {
		t.Fatal(e)
	}
	defer b.Close()
	f2.s.cfg.Sessions = b.DB
	expect(t, f2.req("GET", "/api/v1/auth/session", "", "", false, nil), 401, "unauthorized")
}
func TestNoMembersEndToEnd(t *testing.T) {
	f := setup(t)
	f.login(t)
	data(t, f.req("GET", "/api/v1/health", "", "", false, nil), 200)
	p := data(t, f.req("GET", "/api/v1/projects", "", "", false, nil), 200)
	if p["items"].([]any)[0].(map[string]any)["project_id"] != "P-inbox" {
		t.Fatal(p)
	}
	expect(t, f.req("POST", "/api/v1/drafts", "{}", "", false, nil), 428, "precondition_required")
	d := data(t, f.req("POST", "/api/v1/drafts", `{"partial_fields":{"title":"初稿"}}`, "draft", false, nil), 201)
	id := d["draft_id"].(string)
	patch := `{"expected_version":1,"patch":{"title":"任务","goal":"完成切片","acceptance_criteria":["验证原稿"]},"raw_markdown":"# 原稿\r\n<script>alert(1)</script>\n"}`
	data(t, f.req("PATCH", "/api/v1/drafts/"+id, patch, "patch", false, nil), 200)
	expect(t, f.req("PATCH", "/api/v1/drafts/"+id, patch, "conflict", false, nil), 409, "version_conflict")
	expect(t, f.req("PATCH", "/api/v1/drafts/"+id, `{}`, "missing-version", false, nil), 428, "precondition_required")
	published := data(t, f.req("POST", "/api/v1/drafts/"+id+"/publish", `{"expected_version":2}`, "publish", false, nil), 201)
	replay := data(t, f.req("POST", "/api/v1/drafts/"+id+"/publish", `{ "expected_version" : 2 }`, "publish", false, nil), 201)
	if fmt.Sprint(published) != fmt.Sprint(replay) {
		t.Fatal(published, replay)
	}
	expect(t, f.req("POST", "/api/v1/drafts/"+id+"/publish", `{"expected_version":3}`, "publish", false, nil), 409, "idempotency_conflict")
	tid := published["task_id"].(string)
	rid := published["revision_id"].(string)
	data(t, f.req("GET", "/api/v1/tasks/"+tid, "", "", false, nil), 200)
	v := data(t, f.req("GET", "/api/v1/revisions/"+rid+"?format=json", "", "", false, nil), 200)
	w := f.req("GET", "/api/v1/revisions/"+rid+"?format=markdown", "", "", false, nil)
	if w.Code != 200 || w.Body.String() != v["raw_markdown"] || w.Header().Get("Content-Disposition") == "" {
		t.Fatal("raw bytes mismatch")
	}
	d2 := data(t, f.req("POST", "/api/v1/drafts", "{}", "discard-create", false, nil), 201)
	did := d2["draft_id"].(string)
	data(t, f.req("DELETE", "/api/v1/drafts/"+did, `{"expected_version":1}`, "discard", false, nil), 200)
	discarded := data(t, f.req("GET", "/api/v1/drafts/"+did, "", "", false, nil), 200)
	if discarded["status"] != "discarded" {
		t.Fatal(discarded)
	}
	page := data(t, f.req("GET", "/api/v1/tasks", "", "", false, nil), 200)
	if len(page["items"].([]any)) != 1 {
		t.Fatal(page)
	}
	direct := `{"spec":{"title":"直接发布","goal":"目标","acceptance_criteria":["完成"]}}`
	first := data(t, f.req("POST", "/api/v1/tasks", direct, "direct", false, nil), 201)
	again := data(t, f.req("POST", "/api/v1/tasks", direct, "direct", false, nil), 201)
	if first["task_id"] != again["task_id"] {
		t.Fatal("duplicate publication")
	}
}
func TestExpiredSessionAndInvalidLogin(t *testing.T) {
	f := setup(t)
	expect(t, f.req("POST", "/api/v1/auth/session", `{"username":"wrong","password":"`+f.credential+`"}`, "", false, nil), 401, "unauthorized")
	expect(t, f.req("POST", "/api/v1/auth/session", `{"username":"admin","password":""}`, "", false, nil), 401, "unauthorized")
	e := f.b.DB.CreateAdminSession(context.Background(), store.AdminSession{ID: "S-expired", PrincipalID: "admin", TokenHash: digest("expired"), CSRFHash: digest("csrf"), CreatedAt: time.Now().Add(-2 * time.Hour), ExpiresAt: time.Now().Add(-time.Hour), ServiceGeneration: f.b.ServiceGeneration})
	if e != nil {
		t.Fatal(e)
	}
	f.token = "expired"
	expect(t, f.req("GET", "/api/v1/health", "", "", false, nil), 401, "unauthorized")
}

var checkInheritedCredential = func() {}

func TestCredentialProcessHelper(t *testing.T) {
	if os.Getenv("XINGHE_TEST_P06_HELPER") != "1" {
		return
	}
	checkInheritedCredential()
	_ = json.NewEncoder(os.Stdout).Encode(os.Environ())
	os.Exit(0)
}
func TestCredentialsExcludedFromProcess(t *testing.T) {
	f := setup(t)
	f.login(t)
	t.Setenv("XINGHE_TEST_P06_HELPER", "1")
	t.Setenv("XINGHE_BOOTSTRAP_CREDENTIAL", f.credential)
	t.Setenv("XINGHE_SESSION_TOKEN", f.token)
	t.Setenv("XINGHE_CSRF_TOKEN", f.csrf)
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	pm := runtime.NewProcessManager()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	h, e := pm.StartNative(ctx, runtime.Entrypoint{Executable: exe}, []string{"-test.run=^TestCredentialProcessHelper$"}, "", f.b.ServiceGeneration, nil)
	if e != nil {
		t.Fatal(e)
	}
	output, e := pm.Wait(ctx, h)
	if e != nil {
		t.Fatal(e)
	}
	encoded, _ := json.Marshal(h)
	for _, secret := range []string{f.credential, f.token, f.csrf} {
		if strings.Contains(string(output.Stdout), secret) || strings.Contains(string(encoded), secret) {
			t.Fatal("credential leaked")
		}
	}
	if !output.Stop.ConfirmedStopped {
		t.Fatal("uncontained process")
	}
}
