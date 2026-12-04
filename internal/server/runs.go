package server

import (
	"encoding/base64"
	"encoding/json"
	"github.com/brianuuuu/xinghe/internal/docflow"
	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/runtime"
	"github.com/brianuuuu/xinghe/internal/store"
	"net/http"
	"os"
	"strconv"
	"strings"
)

func (s *Server) runs(w http.ResponseWriter, r *http.Request, a store.AdminSession, p []string) {
	var run domain.Run
	var lease *domain.Lease
	var trace *domain.RunTrace
	var harness domain.Harness
	logs := len(p) == 3 && p[2] == "logs" && r.Method == http.MethodGet
	streamView := len(p) == 3 && p[2] == "stream" && r.Method == http.MethodGet
	var scrub func(string) string
	e := s.view(r, func(repo store.ReadRepository) error {
		var e error
		run, e = repo.Run(domain.RunID(p[1]))
		if e != nil {
			return e
		}
		trace, _ = repo.RunTrace(run.ID)
		if logs || streamView {
			hashes, err := repo.AdminCredentialHashes()
			if err != nil {
				return err
			}
			authority, err := repo.Authority(domain.AuthorityQuery{MemberID: run.MemberID})
			if err != nil {
				return err
			}
			harness = authority.Member.Harness
			scrub = domain.KnownCredentialScrubber([]string{runtime.EnvCredentialValue(authority.Member.CLIConfig.CredentialRef)}, hashes)
			return nil
		}
		if run.TaskID != "" {
			a, e := repo.Authority(domain.AuthorityQuery{TaskID: run.TaskID})
			if e != nil {
				return e
			}
			lease = a.Lease
		}
		return nil
	})
	if e != nil {
		s.respond(w, r, 0, nil, e)
		return
	}
	if len(p) == 2 && r.Method == "GET" {
		v := wire(run).(map[string]any)
		delete(v, "authorization_key")
		v["lease"] = wire(lease)
		v["trace"] = wire(trace)
		v["errors"] = []domain.ErrorCode{}
		if run.LastErrorCode != "" {
			v["errors"] = []domain.ErrorCode{run.LastErrorCode}
		}
		s.respond(w, r, 200, v, nil)
		return
	}
	if streamView {
		stdout, errOut := runtime.ReadRunLog(r.Context(), s.cfg.DataDir, run.ID, "stdout")
		if errOut != nil && !os.IsNotExist(errOut) {
			s.respond(w, r, 0, nil, failure(domain.ErrForbidden))
			return
		}
		stderr, errErr := runtime.ReadRunLog(r.Context(), s.cfg.DataDir, run.ID, "stderr")
		if errErr != nil && !os.IsNotExist(errErr) {
			s.respond(w, r, 0, nil, failure(domain.ErrForbidden))
			return
		}
		entries := runtime.ParseStreamLogs(harness, stdout, stderr, scrub)
		s.respond(w, r, 200, map[string]any{
			"run_id":  run.ID,
			"state":   run.State,
			"harness": harness,
			"entries": entries,
			"trace":   wire(trace),
		}, nil)
		return
	}
	if len(p) == 3 && p[2] == "stop" && r.Method == "POST" {
		var b struct{ Reason string }
		if e := decodeWire(w, r, &b); e != nil {
			s.respond(w, r, 0, nil, e)
			return
		}
		_, e = s.cfg.Flow.StopRun(r.Context(), command(r, a, b), run.ID, b.Reason)
		if e == nil {
			e = s.view(r, func(repo store.ReadRepository) error { var e error; run, e = repo.Run(run.ID); return e })
		}
		s.respond(w, r, 200, map[string]any{"run_id": run.ID, "state": run.State}, e)
		return
	}
	if len(p) == 3 && p[2] == "resolve" && r.Method == "POST" {
		var b docflow.ResolveUnknownRunRequest
		if e := decodeWire(w, r, &b); e != nil {
			s.respond(w, r, 0, nil, e)
			return
		}
		cmd := command(r, a, b)
		b.RunID = run.ID
		v, e := s.cfg.Flow.ResolveUnknownRun(r.Context(), cmd, b)
		s.commitResponse(w, r, 200, v, e)
		return
	}
	if logs {
		s.runLogs(w, r, run.ID, scrub)
		return
	}
	s.respond(w, r, 0, nil, failure(domain.ErrNotFound))
}

type logCursor struct {
	Scope  string
	Stdout int
	Stderr int
}

func (s *Server) runLogs(w http.ResponseWriter, r *http.Request, id domain.RunID, scrub func(string) string) {
	stream := r.URL.Query().Get("stream")
	if stream == "" {
		stream = "all"
	}
	if stream != "all" && stream != "stdout" && stream != "stderr" {
		s.respond(w, r, 0, nil, failure(domain.ErrInvalidRequest))
		return
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, e := strconv.Atoi(raw)
		if e != nil || n < 1 || n > 200 {
			s.respond(w, r, 0, nil, failure(domain.ErrInvalidRequest))
			return
		}
		limit = n
	}
	cursor := logCursor{Scope: digest(string(id) + "\n" + stream)}
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		b, e := base64.RawURLEncoding.DecodeString(raw)
		var c logCursor
		if e != nil || json.Unmarshal(b, &c) != nil || c.Scope != cursor.Scope || c.Stdout < 0 || c.Stderr < 0 {
			s.respond(w, r, 0, nil, failure(domain.ErrInvalidRequest))
			return
		}
		cursor = c
	}
	lines := []any{}
	more := false
	for _, name := range []string{"stdout", "stderr"} {
		if stream != "all" && stream != name {
			continue
		}
		b, e := runtime.ReadRunLog(r.Context(), s.cfg.DataDir, id, name)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			s.respond(w, r, 0, nil, failure(domain.ErrForbidden))
			return
		}
		all := strings.Split(string(b), "\n")
		all = all[:len(all)-1] // Only complete lines have stable offsets.
		offset := &cursor.Stdout
		if name == "stderr" {
			offset = &cursor.Stderr
		}
		if *offset > len(all) {
			s.respond(w, r, 0, nil, failure(domain.ErrInvalidRequest))
			return
		}
		for *offset < len(all) && len(lines) < limit {
			line := scrub(strings.TrimSuffix(all[*offset], "\r"))
			lines = append(lines, map[string]any{"stream": name, "line": *offset, "text": runtime.RedactLog(line)})
			*offset++
		}
		if *offset < len(all) {
			more = true
		}
	}
	next := ""
	if more {
		b, _ := json.Marshal(cursor)
		next = base64.RawURLEncoding.EncodeToString(b)
	}
	s.respond(w, r, 200, map[string]any{"lines": lines, "next_cursor": next}, nil)
}
