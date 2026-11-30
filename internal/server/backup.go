package server

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

func (s *Server) backupRoute(w http.ResponseWriter, r *http.Request, a store.AdminSession, parts []string) {
	if s.cfg.Backups == nil {
		s.respond(w, r, 0, nil, failure(domain.ErrNotReady))
		return
	}
	if r.Method == "GET" {
		if len(parts) == 1 {
			v, e := s.cfg.Backups.ListBackups(r.Context())
			s.respond(w, r, 200, map[string]any{"items": v}, e)
			return
		}
		if len(parts) == 2 && parts[1] != "" {
			v, e := s.cfg.Backups.GetBackup(r.Context(), parts[1])
			s.respond(w, r, 200, v, e)
			return
		}
	}
	if r.Method == "POST" && (len(parts) == 1 || len(parts) == 3 && parts[1] != "" && parts[2] == "restore") {
		var b struct {
			Reason      string `json:"reason,omitempty"`
			Destination string `json:"destination,omitempty"`
			Confirm     bool   `json:"confirm_new_location,omitempty"`
		}
		if e := decode(w, r, &b); e != nil {
			s.respond(w, r, 0, nil, e)
			return
		}
		canonical, _ := json.Marshal(b)
		cmd := domain.CommandContext{PrincipalID: a.PrincipalID, IdempotencyKey: r.Header.Get("Idempotency-Key"), RequestSHA256: digest("POST\n" + strings.Join(parts, "/") + "\n" + string(canonical))}
		if len(parts) == 1 {
			if b.Destination != "" || b.Confirm {
				s.respond(w, r, 0, nil, failure(domain.ErrInvalidRequest))
				return
			}
			v, e := s.cfg.Backups.RequestBackup(r.Context(), cmd, b.Reason)
			s.respond(w, r, 202, v, e)
			return
		}
		if b.Reason != "" {
			s.respond(w, r, 0, nil, failure(domain.ErrInvalidRequest))
			return
		}
		v, e := s.cfg.Backups.RestoreBackupCommand(r.Context(), cmd, parts[1], b.Destination, b.Confirm)
		s.respond(w, r, 202, v, e)
		return
	}
	s.respond(w, r, 0, nil, failure(domain.ErrNotFound))
}
