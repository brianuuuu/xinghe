package server

import (
	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
	"net/http"
)

func (s *Server) exports(w http.ResponseWriter, r *http.Request, a store.AdminSession, p []string) {
	if s.cfg.Exports == nil {
		s.respond(w, r, 0, nil, failure(domain.ErrNotReady))
		return
	}
	if len(p) == 2 && p[1] == "full" && r.Method == "POST" {
		var b struct {
			ProjectID string
			Reason    string
		}
		if e := decodeWire(w, r, &b); e != nil {
			s.respond(w, r, 0, nil, e)
			return
		}
		v, e := s.cfg.Exports.RequestFullExport(r.Context(), command(r, a, b), b.ProjectID, b.Reason)
		s.respond(w, r, 202, v, e)
		return
	}
	if len(p) == 3 && p[1] == "full" && r.Method == "GET" {
		v, e := s.cfg.Exports.GetFullExport(r.Context(), p[2])
		count := 0
		ref := ""
		if v.Manifest != nil {
			count = v.Manifest.VerifiedCount
			ref = "exports/full/" + v.JobID
		}
		s.respond(w, r, 200, map[string]any{"job_id": v.JobID, "status": v.Status, "manifest": v.Manifest, "verified_count": count, "download_ref": ref, "errors": v.Errors}, e)
		return
	}
	s.respond(w, r, 0, nil, failure(domain.ErrNotFound))
}
