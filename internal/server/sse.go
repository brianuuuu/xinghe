package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

type subscription struct {
	events   chan domain.OutboxEvent
	overflow chan struct{}
	failed   bool
	ready    bool
	floor    int64
}

// BroadcastOnce advances only the global live-dispatch cursor. Replay never uses it.
func (s *Server) BroadcastOnce(ctx context.Context) error {
	cursor, err := s.cfg.Outbox.Cursor(ctx, domain.ConsumerSSE)
	if err != nil {
		return err
	}
	events, err := s.cfg.Outbox.ReadAfter(ctx, domain.ConsumerSSE, cursor, 200)
	if err != nil {
		return err
	}
	for _, event := range events {
		s.sseMu.Lock()
		for sub := range s.subscribers {
			if !sub.failed && sub.ready && event.Seq > sub.floor {
				select {
				case sub.events <- event:
				default:
					sub.failed = true
					close(sub.overflow)
				}
			}
		}
		s.sseMu.Unlock()
		if err = s.cfg.Outbox.Ack(ctx, domain.ConsumerSSE, cursor, event.Seq); err != nil {
			return err
		}
		cursor = event.Seq
	}
	return nil
}

func (s *Server) RunSSE(ctx context.Context) error {
	if s.cfg.Outbox == nil {
		return failure(domain.ErrNotReady)
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := s.BroadcastOnce(ctx); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (s *Server) events(w http.ResponseWriter, r *http.Request, a store.AdminSession) {
	if s.cfg.Outbox == nil {
		s.respond(w, r, 0, nil, failure(domain.ErrNotReady))
		return
	}
	// Register before observing the database high-water mark to close the handoff race.
	sub := &subscription{events: make(chan domain.OutboxEvent, s.cfg.SSEBufferSize), overflow: make(chan struct{})}
	s.sseMu.Lock()
	s.subscribers[sub] = struct{}{}
	s.sseMu.Unlock()
	defer func() { s.sseMu.Lock(); delete(s.subscribers, sub); s.sseMu.Unlock() }()
	high, err := s.cfg.Sessions.ReadAtSeq(r.Context())
	if err != nil {
		s.respond(w, r, 0, nil, err)
		return
	}
	generation, err := s.cfg.Sessions.ServiceGeneration(r.Context())
	if err != nil {
		s.respond(w, r, 0, nil, err)
		return
	}
	start := high
	reason := ""
	raw := r.Header.Get("Last-Event-ID")
	if raw == "" {
		raw = r.URL.Query().Get("last_event_id")
	}
	if raw != "" {
		parts := strings.Split(raw, ":")
		if len(parts) != 2 {
			reason = "invalid_cursor"
		} else {
			g, e1 := strconv.ParseInt(parts[0], 10, 64)
			n, e2 := strconv.ParseInt(parts[1], 10, 64)
			digits := func(v string) bool {
				if v == "" {
					return false
				}
				for _, c := range v {
					if c < '0' || c > '9' {
						return false
					}
				}
				return true
			}
			switch {
			case e1 != nil || e2 != nil || !digits(parts[0]) || !digits(parts[1]):
				reason = "invalid_cursor"
			case g != generation:
				reason = "generation_mismatch"
			case n > high:
				reason = "future_cursor"
			case n < s.cfg.SSEMinReplaySeq:
				reason = "expired_cursor"
			default:
				start = n
			}
		}
	}
	s.sseMu.Lock()
	sub.floor = start
	sub.ready = true
	s.sseMu.Unlock()
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	reset := func(reason string) {
		b, _ := json.Marshal(map[string]any{"schema_version": 1, "type": "reset_required", "service_generation": generation, "reason": reason})
		_, _ = fmt.Fprintf(w, "event: reset_required\ndata: %s\n\n", b)
		_ = rc.Flush()
	}
	if reason != "" {
		reset(reason)
		return
	}
	if rc.Flush() != nil {
		return
	}
	last := start
	send := func(ev domain.OutboxEvent) bool {
		if ev.Seq <= last {
			return true
		}
		select {
		case <-sub.overflow:
			reset("slow_client_overflow")
			return false
		default:
		}
		id := fmt.Sprintf("%d:%d", generation, ev.Seq)
		b, e := json.Marshal(map[string]any{"schema_version": 1, "event_id": id, "seq": ev.Seq, "service_generation": generation, "type": ev.EventType, "cause_id": ev.CauseID, "occurred_at": ev.CreatedAt, "aggregate": map[string]any{"type": ev.AggregateType, "id": ev.AggregateID, "revision": ev.Payload.Revision}, "data": wire(ev.Payload)})
		if e != nil {
			return false
		}
		if _, e = fmt.Fprintf(w, "id: %s\nevent: %s\ndata: %s\n\n", id, ev.EventType, b); e != nil {
			return false
		}
		if rc.Flush() != nil {
			return false
		}
		last = ev.Seq
		return true
	}
	heartbeat := time.NewTicker(s.cfg.SSEHeartbeatInterval)
	defer heartbeat.Stop()
	valid := func() bool {
		g, e := s.cfg.Sessions.ServiceGeneration(r.Context())
		if e != nil {
			return false
		}
		if g != generation {
			generation = g
			reset("generation_mismatch")
			return false
		}
		_, e = s.cfg.Sessions.VerifyAdminSession(r.Context(), a.TokenHash, time.Now())
		return e == nil
	}
	for {
		page, e := s.cfg.Outbox.ReadAfter(r.Context(), domain.ConsumerSSE, last, 200)
		if e != nil {
			return
		}
		for _, ev := range page {
			if !send(ev) {
				return
			}
		}
		if len(page) < 200 {
			break
		}
		if !valid() {
			return
		}
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case <-sub.overflow:
			reset("slow_client_overflow")
			return
		case ev := <-sub.events:
			if !send(ev) {
				return
			}
		case <-heartbeat.C:
			if !valid() {
				return
			}
			if _, e := fmt.Fprint(w, ": ping\n\n"); e != nil {
				return
			}
			if rc.Flush() != nil {
				return
			}
		}
	}
}
