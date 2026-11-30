// Package server owns the authenticated HTTP boundary.
package server

import (
	"net/http"
	"sync"
	"time"

	"github.com/brianuuuu/xinghe/internal/docflow"
	"github.com/brianuuuu/xinghe/internal/runtime"
	"github.com/brianuuuu/xinghe/internal/store"
)

type Config struct {
	Hosts               []string
	Origins             []string
	Sessions            store.SessionStore
	Backups             store.BackupStore
	Flow                *docflow.Service
	Processes           *runtime.ProcessManager
	Probe               store.SQLiteProbeReport
	BootstrapCredential string
}
type Server struct {
	cfg            Config
	mu             sync.Mutex
	bootstrapHash  string
	bootstrapUntil time.Time
	attempts       int
	window         time.Time
}

func New(cfg Config) *Server {
	h := digest(cfg.BootstrapCredential)
	if cfg.BootstrapCredential == "" {
		h = ""
	}
	cfg.BootstrapCredential = ""
	return &Server{cfg: cfg, bootstrapHash: h, bootstrapUntil: time.Now().Add(10 * time.Minute)}
}
func (s *Server) Handler() http.Handler { return http.HandlerFunc(s.serve) }
