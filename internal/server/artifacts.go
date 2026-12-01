package server

import (
	"bytes"
	"errors"
	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
	"io"
	"mime"
	"net/http"
	"strconv"
)

const maxArtifactBytes = 50 << 20

func (s *Server) artifacts(w http.ResponseWriter, r *http.Request, a store.AdminSession, p []string) {
	if s.cfg.Objects == nil {
		s.respond(w, r, 0, nil, failure(domain.ErrNotReady))
		return
	}
	if len(p) == 1 && r.Method == "POST" {
		if r.ContentLength > maxArtifactBytes {
			s.respond(w, r, 0, nil, failure(domain.ErrPayloadTooLarge))
			return
		}
		media, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
		hash := r.Header.Get("X-Content-SHA256")
		if e != nil || r.ContentLength < 0 || domain.ValidateSHA256Hex(hash) != nil {
			s.respond(w, r, 0, nil, failure(domain.ErrInvalidRequest))
			return
		}
		reader := http.MaxBytesReader(w, r.Body, maxArtifactBytes)
		body, e := io.ReadAll(reader)
		var tooLarge *http.MaxBytesError
		if errors.As(e, &tooLarge) {
			e = failure(domain.ErrPayloadTooLarge)
		}
		if e != nil {
			s.respond(w, r, 0, nil, e)
			return
		}
		if int64(len(body)) != r.ContentLength {
			s.respond(w, r, 0, nil, failure(domain.ErrInvalidRequest))
			return
		}
		expect := domain.ObjectExpectation{SHA256: hash, Size: r.ContentLength, MediaType: media}
		ref, e := s.cfg.Flow.UploadArtifact(r.Context(), command(r, a, expect), bytes.NewReader(body), expect)
		s.respond(w, r, 201, map[string]any{"sha256": ref.SHA256, "size": ref.Size, "media_type": ref.MediaType}, e)
		return
	}
	if len(p) == 2 && r.Method == "GET" {
		hash := p[1]
		q := r.URL.Query()
		rid, sid := q.Get("revision_id"), q.Get("submission_id")
		if (rid == "") == (sid == "") || domain.ValidateSHA256Hex(hash) != nil {
			s.respond(w, r, 0, nil, failure(domain.ErrForbidden))
			return
		}
		closure := store.NewReferenceClosure()
		ref := domain.FixedRef{RevisionID: domain.RevisionID(rid), SubmissionID: domain.SubmissionID(sid)}
		e := s.view(r, func(repo store.ReadRepository) error { return closure.Collect(repo, []domain.FixedRef{ref}) })
		if e == nil {
			e = closure.Verify(r.Context(), s.cfg.Objects)
		}
		if _, ok := closure.Objects[hash]; e != nil || !ok {
			s.respond(w, r, 0, nil, failure(domain.ErrForbidden))
			return
		}
		f, e := s.cfg.Objects.OpenVerified(r.Context(), domain.ObjectRef{SHA256: hash})
		if e != nil {
			s.respond(w, r, 0, nil, e)
			return
		}
		defer f.Close()
		// Conservative allowlist: serving every attachment as binary is safe for all types.
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Disposition", "attachment; filename="+hash)
		w.Header().Set("ETag", `"`+hash+`"`)
		if size := closure.Objects[hash]; size != nil {
			w.Header().Set("Content-Length", strconv.FormatInt(*size, 10))
		}
		_, _ = io.Copy(w, f)
		return
	}
	s.respond(w, r, 0, nil, failure(domain.ErrNotFound))
}
