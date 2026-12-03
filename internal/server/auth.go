package server

import (
	"crypto/subtle"
	"net/http"
	"strings"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

func (s *Server) exchange(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	if now.Sub(s.window) >= time.Minute {
		s.window = now
		s.attempts = 0
	}
	s.attempts++
	if s.attempts > 10 {
		w.Header().Set("Retry-After", "60")
		s.respond(w, r, 0, nil, failure(domain.ErrRateLimited))
		return
	}
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decode(w, r, &body); err != nil {
		s.respond(w, r, 0, nil, err)
		return
	}
	userOK := subtle.ConstantTimeCompare([]byte(strings.TrimSpace(body.Username)), []byte(s.adminUsername)) == 1
	passOK := subtle.ConstantTimeCompare([]byte(digest(body.Password)), []byte(s.adminPassHash)) == 1
	if !userOK || !passOK {
		s.respond(w, r, 0, nil, failure(domain.ErrUnauthorized))
		return
	}
	token, csrf := RandomCredential(), RandomCredential()
	g, e := s.cfg.Sessions.ServiceGeneration(r.Context())
	if e != nil {
		s.respond(w, r, 0, nil, e)
		return
	}
	a := store.AdminSession{ID: domain.SessionID("S-" + RandomCredential()), PrincipalID: domain.PrincipalID(s.adminUsername), TokenHash: digest(token), CSRFHash: digest(csrf), CreatedAt: now, ExpiresAt: now.Add(12 * time.Hour), ServiceGeneration: g}
	if e = s.cfg.Sessions.CreateAdminSession(r.Context(), a); e != nil {
		s.respond(w, r, 0, nil, e)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "xinghe_session", Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil, Expires: a.ExpiresAt})
	s.respond(w, r, 201, map[string]any{"principal_id": a.PrincipalID, "csrf_token": csrf, "token": token, "expires_at": a.ExpiresAt, "service_generation": g}, nil)
}
