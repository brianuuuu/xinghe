package server

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/brianuuuu/xinghe/internal/domain"
)

func RandomCredential() string {
	var b [32]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
func digest(s string) string              { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
func failure(code domain.ErrorCode) error { return &domain.AppError{Code: code} }

type apiError struct {
	Code      domain.ErrorCode `json:"code"`
	Message   string           `json:"message"`
	Details   any              `json:"details"`
	Retryable bool             `json:"retryable"`
}
type metadata struct {
	RequestID         string `json:"request_id"`
	ServiceGeneration int64  `json:"service_generation"`
	ReadAtSeq         *int64 `json:"read_at_seq,omitempty"`
}
type envelope struct {
	OK    bool      `json:"ok"`
	Data  any       `json:"data"`
	Error *apiError `json:"error"`
	Meta  metadata  `json:"meta"`
}

func (s *Server) respond(w http.ResponseWriter, r *http.Request, status int, data any, err error) {
	g, e := s.cfg.Sessions.ServiceGeneration(r.Context())
	if e != nil && err == nil {
		err = e
	}
	m := metadata{RequestID: w.Header().Get("X-Request-ID"), ServiceGeneration: g}
	if r.Method == "GET" && err == nil {
		seq, e := s.cfg.Sessions.ReadAtSeq(r.Context())
		if e != nil {
			err = e
		} else {
			m.ReadAtSeq = &seq
			if page, ok := data.(map[string]any); ok {
				if snapshot, ok := page["read_at_seq"].(int64); ok {
					m.ReadAtSeq = &snapshot
				}
			}
		}
	}
	if r.Method == "GET" && err == nil {
		if snapshot, ok := r.Context().Value(snapshotKey{}).(readSnapshot); ok {
			m.ReadAtSeq = &snapshot.seq
			m.ServiceGeneration = snapshot.generation
		}
		if page, ok := data.(map[string]any); ok {
			if gen, ok := page["service_generation"].(int64); ok {
				m.ServiceGeneration = gen
			}
		}
	}
	out := envelope{OK: err == nil, Data: data, Meta: m}
	if err != nil {
		code := domain.ErrStorageUnavailable
		var a *domain.AppError
		if errors.As(err, &a) && a.Code.Valid() {
			code = a.Code
		}
		status = code.HTTPStatus()
		out.Data = nil
		out.Error = &apiError{Code: code, Message: string(code), Details: struct{}{}, Retryable: code == domain.ErrStorageUnavailable || code == domain.ErrRateLimited}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(out)
}
