package runtime

import (
	"context"
	"github.com/brianuuuu/xinghe/internal/domain"
	"io"
	"path/filepath"
	"regexp"
	"strings"
)

var bearerSecret = regexp.MustCompile(`(?i)\bBearer\s+[^\s,;"']+`)
var namedSecret = regexp.MustCompile(`(?i)(["']?(?:api[_-]?key|access[_-]?token|refresh[_-]?token|token|password|passwd|cookie|set-cookie|bootstrap[_-]?credential|authorization|secret)["']?\s*[:=]\s*)(?:"[^"\r\n]*"|'[^'\r\n]*'|[^\s,;]+)`)
var cookieSecret = regexp.MustCompile(`(?i)(?:set-cookie|cookie)\s*[:=].*`)
var rawAPISecret = regexp.MustCompile(`\b(?:sk-|sk_)[A-Za-z0-9_-]{8,}`)

func RedactLog(line string) string {
	line = cookieSecret.ReplaceAllString(line, "cookie: [REDACTED]")
	line = bearerSecret.ReplaceAllString(line, "Bearer [REDACTED]")
	line = namedSecret.ReplaceAllString(line, "${1}[REDACTED]")
	return rawAPISecret.ReplaceAllString(line, "[REDACTED]")
}

// ReadRunLog uses the same ancestor, reparse-point, hardlink and identity checks as candidate collection.
func ReadRunLog(ctx context.Context, dataDir string, id domain.RunID, stream string) ([]byte, error) {
	if domain.ValidateRelativeSafePath(string(id)) != nil || strings.ContainsAny(string(id), `/\`) || (stream != "stdout" && stream != "stderr") {
		return nil, &domain.AppError{Code: domain.ErrForbidden}
	}
	root, e := filepath.Abs(dataDir)
	if e != nil {
		return nil, e
	}
	return readDraft(ctx, filepath.Join(root, "logs", string(id)), stream+".log")
}

// Buffer complete lines so secrets split across pipe writes are never emitted in pieces.
type redactedWriter struct {
	out      io.Writer
	pending  string
	dropping bool
}

func (w *redactedWriter) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		i := strings.IndexByte(string(p), '\n')
		if i < 0 {
			if !w.dropping {
				w.pending += string(p)
				if len(w.pending) > 65536 {
					w.pending = ""
					w.dropping = true
				}
			}
			break
		}
		line := "[overlong log line omitted]"
		if !w.dropping && len(w.pending)+i <= 65536 {
			line = RedactLog(w.pending + string(p[:i]))
		}
		if _, e := io.WriteString(w.out, line+"\n"); e != nil {
			return 0, e
		}
		w.pending = ""
		w.dropping = false
		p = p[i+1:]
	}
	return n, nil
}
func (w *redactedWriter) flush() {
	if w.pending != "" || w.dropping {
		_, _ = w.Write([]byte("\n"))
	}
}
