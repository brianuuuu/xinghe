// Package server owns the authenticated HTTP boundary.
package server

import (
	"net/http"
	"strings"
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
	Harnesses            *runtime.HarnessMonitor
	Probe                store.SQLiteProbeReport
	AdminUsername        string
	AdminPassword        string
}
type Server struct {
	sseMu         sync.Mutex
	subscribers   map[*subscription]struct{}
	cfg           Config
	mu            sync.Mutex
	adminUsername string
	adminPassHash string
	attempts      int
	window        time.Time
}

func New(cfg Config) *Server {
	if cfg.Transactions == nil {
		cfg.Transactions, _ = cfg.Sessions.(store.TxStore)
	}
	if cfg.Outbox == nil {
		cfg.Outbox, _ = cfg.Sessions.(store.OutboxStore)
	}
	username := strings.TrimSpace(cfg.AdminUsername)
	if username == "" {
		username = "admin"
	}
	password := cfg.AdminPassword
	if password == "" {
		password = "admin"
	}
	cfg.AdminUsername = username
	cfg.AdminPassword = ""
	if cfg.SSEBufferSize <= 0 {
		cfg.SSEBufferSize = 64
	}
	if cfg.SSEHeartbeatInterval <= 0 {
		cfg.SSEHeartbeatInterval = 15 * time.Second
	}
	return &Server{
		cfg:           cfg,
		subscribers:   make(map[*subscription]struct{}),
		adminUsername: username,
		adminPassHash: digest(password),
	}
}
func (s *Server) Handler() http.Handler { return http.HandlerFunc(s.serve) }
