package server

import (
	"net/http"

	"github.com/brianuuuu/xinghe/internal/domain"
)

func (s *Server) harnessSnapshots() []any {
	if s.cfg.Harnesses == nil {
		return []any{}
	}
	snaps := s.cfg.Harnesses.Snapshots()
	items := make([]any, 0, len(snaps))
	for _, snap := range snaps {
		items = append(items, wire(snap))
	}
	return items
}

func (s *Server) harnessRoute(w http.ResponseWriter, r *http.Request, parts []string) bool {
	if len(parts) == 0 || parts[0] != "harnesses" {
		return false
	}
	switch {
	case len(parts) == 1 && r.Method == http.MethodGet:
		s.respond(w, r, http.StatusOK, map[string]any{"items": s.harnessSnapshots()}, nil)
		return true
	case len(parts) == 2 && parts[1] == "refresh" && r.Method == http.MethodPost:
		if s.cfg.Harnesses == nil {
			s.respond(w, r, http.StatusOK, map[string]any{"items": []any{}}, nil)
			return true
		}
		snaps := s.cfg.Harnesses.Refresh(r.Context())
		items := make([]any, 0, len(snaps))
		for _, snap := range snaps {
			items = append(items, wire(snap))
		}
		s.respond(w, r, http.StatusOK, map[string]any{"items": items}, nil)
		return true
	default:
		s.respond(w, r, 0, nil, failure(domain.ErrNotFound))
		return true
	}
}
