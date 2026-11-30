package server

import (
	"crypto/subtle"
	"net/http"
	"strings"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

func contains(xs []string, v string) bool {
	for _, x := range xs {
		if x == v && x != "" && x != "*" && x != "null" {
			return true
		}
	}
	return false
}
func writing(method string) bool {
	return method == "POST" || method == "PUT" || method == "PATCH" || method == "DELETE"
}
func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Request-ID", "REQ-"+RandomCredential())
	fail := func(c domain.ErrorCode) { s.respond(w, r, 0, nil, failure(c)) }
	if !contains(s.cfg.Hosts, r.Host) {
		fail(domain.ErrForbiddenHost)
		return
	}
	origins, present := r.Header["Origin"]
	origin := r.Header.Get("Origin")
	if present && (len(origins) != 1 || !contains(s.cfg.Origins, origin)) {
		fail(domain.ErrForbiddenOrigin)
		return
	}
	if r.URL.Path == "/api/v1/auth/session" && r.Method == "POST" {
		s.exchange(w, r)
		return
	}
	var session store.AdminSession
	token := ""
	bearer := false
	if auth := r.Header.Get("Authorization"); auth != "" {
		if !strings.HasPrefix(auth, "Bearer ") {
			fail(domain.ErrUnauthorized)
			return
		}
		token = strings.TrimPrefix(auth, "Bearer ")
		bearer = true
	} else if c, e := r.Cookie("xinghe_session"); e == nil {
		token = c.Value
	}
	if token == "" {
		fail(domain.ErrUnauthorized)
		return
	}
	var err error
	session, err = s.cfg.Sessions.VerifyAdminSession(r.Context(), digest(token), time.Now())
	if err != nil {
		s.respond(w, r, 0, nil, err)
		return
	}
	if writing(r.Method) && (!bearer || present) {
		if !contains(s.cfg.Origins, origin) {
			fail(domain.ErrForbiddenOrigin)
			return
		}
		if subtle.ConstantTimeCompare([]byte(digest(r.Header.Get("X-CSRF-Token"))), []byte(session.CSRFHash)) != 1 {
			fail(domain.ErrForbidden)
			return
		}
	}
	if writing(r.Method) && strings.TrimSpace(r.Header.Get("Idempotency-Key")) == "" {
		fail(domain.ErrPreconditionRequired)
		return
	}
	if len(r.Header.Get("Idempotency-Key")) > 200 {
		fail(domain.ErrInvalidRequest)
		return
	}
	s.route(w, r, session)
}
