package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func appendSSE(t *testing.T, f *fixture, n int, topic domain.OutboxTopic) int64 {
	t.Helper()
	v, e := f.b.DB.Transact(context.Background(), domain.CommandContext{}, func(r store.TxRepository) error {
		return r.AppendOutbox(domain.OutboxEvent{CauseID: fmt.Sprintf("test/%s/%d", topic, n), Topic: topic, EventType: "task.updated", AggregateType: "task", AggregateID: "T-test", Payload: domain.OutboxPayload{Revision: int64(n)}, CreatedAt: time.Now().UTC()})
	})
	if e != nil {
		t.Fatal(e)
	}
	return v.OutboxSeq
}
func sseClient(t *testing.T, f *fixture, last string) (*bufio.Reader, *http.Response) {
	t.Helper()
	ts := httptest.NewServer(f.s.Handler())
	t.Cleanup(ts.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, "GET", ts.URL+"/api/v1/events", nil)
	req.Host = "127.0.0.1:8787"
	req.Header.Set("Authorization", "Bearer "+f.token)
	if last != "" {
		req.Header.Set("Last-Event-ID", last)
	}
	res, e := ts.Client().Do(req)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { res.Body.Close() })
	return bufio.NewReader(res.Body), res
}
func readFrame(t *testing.T, r *bufio.Reader) map[string]string {
	t.Helper()
	m := map[string]string{}
	for {
		line, e := r.ReadString('\n')
		if e != nil {
			t.Fatalf("frame: %v (%v)", e, m)
		}
		line = strings.TrimSuffix(line, "\n")
		if line == "" {
			return m
		}
		k, v, _ := strings.Cut(line, ":")
		m[k] = strings.TrimSpace(v)
	}
}
func startBroadcast(t *testing.T, s *Server) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.RunSSE(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
}
func TestSSEReplayLiveContract(t *testing.T) {
	f := setup(t)
	f.login(t)
	f.s.cfg.SSEBufferSize = 512
	contract, e := os.ReadFile("../../docs/EXECUTION_PLAN.md")
	if e != nil || !strings.Contains(string(contract), `"schema_version":1,"event_id":"4:128"`) {
		t.Fatal("C.3 fixture missing", e)
	}
	seqs := []int64{}
	for i := 1; i <= 30; i++ {
		seqs = append(seqs, appendSSE(t, f, i, domain.OutboxTopicSSEBroadcast))
		appendSSE(t, f, i, domain.OutboxTopicExportRevision)
	}
	// Advance the live cursor before connection: replay must remain independent.
	if e = f.s.BroadcastOnce(context.Background()); e != nil {
		t.Fatal(e)
	}
	gen := f.b.ServiceGeneration
	r, res := sseClient(t, f, fmt.Sprintf("%d:0", gen))
	if res.Header.Get("Content-Type") != "text/event-stream; charset=utf-8" || res.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatal(res.Header)
	}
	startBroadcast(t, f.s)
	for i := 31; i <= 60; i++ {
		seqs = append(seqs, appendSSE(t, f, i, domain.OutboxTopicSSEBroadcast))
	}
	seen := map[string]bool{}
	for _, seq := range seqs {
		frame := readFrame(t, r)
		want := fmt.Sprintf("%d:%d", gen, seq)
		if frame["id"] != want || seen[want] || frame["event"] != "task.updated" {
			t.Fatalf("order/duplicate: %v want %s", frame, want)
		}
		seen[want] = true
		var payload map[string]any
		if json.Unmarshal([]byte(frame["data"]), &payload) != nil {
			t.Fatal(frame)
		}
		for _, key := range []string{"schema_version", "event_id", "seq", "service_generation", "type", "cause_id", "occurred_at", "aggregate", "data"} {
			if _, ok := payload[key]; !ok {
				t.Fatalf("C.3 missing %s", key)
			}
		}
		if payload["event_id"] != want || payload["schema_version"] != float64(1) {
			t.Fatal(payload)
		}
	}
	res.Body.Close()
	// A second connection replays from its own old cursor, despite the global ack.
	r2, res2 := sseClient(t, f, fmt.Sprintf("%d:%d", gen, seqs[3]))
	defer res2.Body.Close()
	for _, seq := range seqs[4:] {
		if frame := readFrame(t, r2); frame["id"] != fmt.Sprintf("%d:%d", gen, seq) {
			t.Fatal(frame)
		}
	}
}
func TestSSEResetCursors(t *testing.T) {
	f := setup(t)
	f.login(t)
	high := appendSSE(t, f, 1, domain.OutboxTopicSSEBroadcast)
	f.s.cfg.SSEMinReplaySeq = high
	for _, tc := range []struct{ cursor, reason string }{{"bad", "invalid_cursor"}, {"1:-1", "invalid_cursor"}, {fmt.Sprintf("%d:0", f.b.ServiceGeneration+1), "generation_mismatch"}, {fmt.Sprintf("%d:%d", f.b.ServiceGeneration, high+1), "future_cursor"}, {fmt.Sprintf("%d:0", f.b.ServiceGeneration), "expired_cursor"}} {
		t.Run(tc.reason, func(t *testing.T) {
			r, res := sseClient(t, f, tc.cursor)
			defer res.Body.Close()
			frame := readFrame(t, r)
			if frame["event"] != "reset_required" || !strings.Contains(frame["data"], tc.reason) || frame["id"] != "" {
				t.Fatal(frame)
			}
			if _, e := r.ReadByte(); e == nil {
				t.Fatal("reset did not close")
			}
		})
	}
}
func TestSSEHeartbeatAndRevocation(t *testing.T) {
	f := setup(t)
	f.login(t)
	f.s.cfg.SSEHeartbeatInterval = 10 * time.Millisecond
	r, res := sseClient(t, f, "")
	defer res.Body.Close()
	frame := readFrame(t, r)
	if frame[""] != "ping" || frame["id"] != "" {
		t.Fatal(frame)
	}
	session, e := f.b.DB.VerifyAdminSession(context.Background(), digest(f.token), time.Now())
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.b.DB.RevokeAdminSession(context.Background(), session.ID, time.Now()); e != nil {
		t.Fatal(e)
	}
	for {
		_, e = r.ReadString('\n')
		if e != nil {
			break
		}
	}
	seq, e := f.b.DB.ReadAtSeq(context.Background())
	if e != nil || seq != 0 {
		t.Fatal("heartbeat advanced seq", seq, e)
	}
}

type blockedSSEWriter struct {
	*httptest.ResponseRecorder
	entered, release chan struct{}
	once             sync.Once
}

func (w *blockedSSEWriter) Flush() {
	w.once.Do(func() { close(w.entered); <-w.release })
	w.ResponseRecorder.Flush()
}
func TestSSEOverflowIsolated(t *testing.T) {
	f := setup(t)
	f.login(t)
	f.s.cfg.SSEBufferSize = 1
	w := &blockedSSEWriter{ResponseRecorder: httptest.NewRecorder(), entered: make(chan struct{}), release: make(chan struct{})}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req := httptest.NewRequest("GET", "http://127.0.0.1:8787/api/v1/events", nil).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer "+f.token)
	done := make(chan struct{})
	go func() { defer close(done); f.s.Handler().ServeHTTP(w, req) }()
	<-w.entered
	for i := 1; i <= 3; i++ {
		appendSSE(t, f, i, domain.OutboxTopicSSEBroadcast)
	}
	if e := f.s.BroadcastOnce(ctx); e != nil {
		t.Fatal(e)
	}
	close(w.release)
	<-done
	if !strings.Contains(w.Body.String(), `"reason":"slow_client_overflow"`) {
		t.Fatal(w.Body.String())
	}
	r, res := sseClient(t, f, fmt.Sprintf("%d:0", f.b.ServiceGeneration))
	defer res.Body.Close()
	for i := 0; i < 3; i++ {
		if frame := readFrame(t, r); frame["event"] != "task.updated" {
			t.Fatal(frame)
		}
	}
}

type changingGeneration struct {
	store.SessionStore
	generation atomic.Int64
}

func (s *changingGeneration) ServiceGeneration(context.Context) (int64, error) {
	return s.generation.Load(), nil
}
func TestSSELiveGenerationChange(t *testing.T) {
	f := setup(t)
	f.login(t)
	sessions := &changingGeneration{SessionStore: f.b.DB}
	sessions.generation.Store(f.b.ServiceGeneration)
	f.s.cfg.Sessions = sessions
	f.s.cfg.SSEHeartbeatInterval = 5 * time.Millisecond
	r, res := sseClient(t, f, "")
	defer res.Body.Close()
	sessions.generation.Add(1)
	for {
		frame := readFrame(t, r)
		if frame["event"] == "reset_required" {
			if !strings.Contains(frame["data"], "generation_mismatch") {
				t.Fatal(frame)
			}
			break
		}
	}
	if _, e := r.ReadByte(); e == nil {
		t.Fatal("generation reset did not close")
	}
}
