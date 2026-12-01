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
	Executor             *runtime.RunExecutor
	Transactions         store.TxStore
	Outbox               store.OutboxStore
	Objects              store.ObjectStore
	Exports              *store.ExportManager
	DataDir              string
	SSEBufferSize        int
	SSEMinReplaySeq      int64
	SSEHeartbeatInterval time.Duration
	Hosts                []string
	Origins              []string
	Sessions             store.SessionStore
	Backups              store.BackupStore
	Flow                 *docflow.Service
	Processes            *runtime.ProcessManager
	Probe                store.SQLiteProbeReport
	BootstrapCredential  string
}
type Server struct {
	sseMu          sync.Mutex
	subscribers    map[*subscription]struct{}
	cfg            Config
	mu             sync.Mutex
	bootstrapHash  string
	bootstrapUntil time.Time
	attempts       int
	window         time.Time
}

func New(cfg Config) *Server {
	if cfg.Transactions == nil {
		cfg.Transactions, _ = cfg.Sessions.(store.TxStore)
	}
	if cfg.Outbox == nil {
		cfg.Outbox, _ = cfg.Sessions.(store.OutboxStore)
	}
	h := digest(cfg.BootstrapCredential)
	if cfg.BootstrapCredential == "" {
		h = ""
	}
	cfg.BootstrapCredential = ""
	if cfg.SSEBufferSize <= 0 {
		cfg.SSEBufferSize = 64
	}
	if cfg.SSEHeartbeatInterval <= 0 {
		cfg.SSEHeartbeatInterval = 15 * time.Second
	}
	return &Server{cfg: cfg, subscribers: make(map[*subscription]struct{}), bootstrapHash: h, bootstrapUntil: time.Now().Add(10 * time.Minute)}
}
func (s *Server) Handler() http.Handler { return http.HandlerFunc(s.serve) }
