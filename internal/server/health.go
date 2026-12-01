package server

import (
	"context"
	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
	"net/http"
	"time"
)

func (s *Server) probeMember(w http.ResponseWriter, r *http.Request, a store.AdminSession, id string) {
	if r.Method != "POST" {
		s.respond(w, r, 0, nil, failure(domain.ErrNotFound))
		return
	}
	var b struct{ ExpectedVersion int64 }
	if e := decodeWire(w, r, &b); e != nil {
		s.respond(w, r, 0, nil, e)
		return
	}
	if b.ExpectedVersion < 1 {
		s.respond(w, r, 0, nil, failure(domain.ErrPreconditionRequired))
		return
	}
	if s.cfg.Executor == nil {
		s.respond(w, r, 0, nil, failure(domain.ErrNotReady))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	v, e := s.cfg.Flow.ProbeMember(ctx, command(r, a, b), domain.MemberID(id), b.ExpectedVersion, s.cfg.Executor.ProbeHarness)
	s.respond(w, r, 200, map[string]any{"probe_id": v.ProbeID, "capabilities": wire(v.Probe)}, e)
}
func (s *Server) cliHealth(ctx context.Context) (map[string]any, []string) {
	probes := map[string]any{}
	reasons := []string{}
	for _, h := range []domain.Harness{domain.HarnessCodex, domain.HarnessAntigravity} {
		state := map[string]any{"status": "unavailable"}
		if s.cfg.Executor != nil {
			c, cancel := context.WithTimeout(ctx, 3*time.Second)
			v, e := s.cfg.Executor.ProbeHarness(c, h, domain.CLIConfig{Harness: h})
			cancel()
			if e == nil {
				state = map[string]any{"status": "ready", "capabilities": wire(v)}
			}
		}
		if state["status"] != "ready" {
			reasons = append(reasons, string(h)+"_unavailable")
		}
		probes[string(h)] = state
	}
	return probes, reasons
}
