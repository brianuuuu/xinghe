package runtime

import (
	"context"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
)

const defaultHarnessSyncInterval = 2 * time.Minute

type HarnessMonitorOption func(*HarnessMonitor)

func WithHarnessSyncInterval(d time.Duration) HarnessMonitorOption {
	return func(m *HarnessMonitor) {
		if d > 0 {
			m.interval = d
		}
	}
}

func WithCodexHome(path string) HarnessMonitorOption {
	return func(m *HarnessMonitor) {
		m.codexHome = path
	}
}

func WithCodexAPIBase(baseURL string) HarnessMonitorOption {
	return func(m *HarnessMonitor) {
		if strings.TrimSpace(baseURL) != "" {
			m.codexBaseURL = strings.TrimSpace(baseURL)
		}
	}
}

func WithHarnessHTTPClient(client *http.Client) HarnessMonitorOption {
	return func(m *HarnessMonitor) {
		if client != nil {
			m.client = client
		}
	}
}

type HarnessMonitor struct {
	pm           *ProcessManager
	client       *http.Client
	codexBaseURL string
	codexHome    string
	interval     time.Duration
	fetchCodex   func(ctx context.Context, prev domain.HarnessSnapshot, force bool) (domain.HarnessSnapshot, time.Time)
	fetchAgy     func(ctx context.Context, prev domain.HarnessSnapshot) domain.HarnessSnapshot

	mu           sync.RWMutex
	snapshots    map[domain.Harness]domain.HarnessSnapshot
	codexBackoff time.Time
	refreshMu    sync.Mutex
	wg           sync.WaitGroup
}

func resolveHarnessInterval() time.Duration {
	raw := strings.TrimSpace(os.Getenv("XINGHE_HARNESS_SYNC_INTERVAL"))
	if raw == "" {
		return defaultHarnessSyncInterval
	}
	if secs, err := strconv.Atoi(raw); err == nil && secs > 0 {
		d := time.Duration(secs) * time.Second
		if d < 30*time.Second {
			return 30 * time.Second
		}
		if d > 30*time.Minute {
			return 30 * time.Minute
		}
		return d
	}
	if d, err := time.ParseDuration(raw); err == nil && d > 0 {
		if d < 30*time.Second {
			return 30 * time.Second
		}
		if d > 30*time.Minute {
			return 30 * time.Minute
		}
		return d
	}
	return defaultHarnessSyncInterval
}

func NewHarnessMonitor(pm *ProcessManager, opts ...HarnessMonitorOption) *HarnessMonitor {
	if pm == nil {
		pm = NewProcessManager()
	}
	m := &HarnessMonitor{
		pm:           pm,
		client:       newHarnessHTTPClient(),
		codexBaseURL: defaultCodexAPIBase,
		interval:     resolveHarnessInterval(),
		snapshots: map[domain.Harness]domain.HarnessSnapshot{
			domain.HarnessCodex: {
				Harness:      domain.HarnessCodex,
				ModelsSource: "none",
				Quota:        domain.HarnessQuota{Source: "missing"},
			},
			domain.HarnessAntigravity: {
				Harness:      domain.HarnessAntigravity,
				ModelsSource: "none",
				Quota:        domain.HarnessQuota{Source: "unsupported"},
			},
		},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(m)
		}
	}
	m.fetchCodex = m.collectCodex
	m.fetchAgy = m.collectAntigravity
	return m
}

func (m *HarnessMonitor) Start(ctx context.Context) {
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.syncAll(ctx, false)
		ticker := time.NewTicker(m.interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.syncAll(ctx, false)
			}
		}
	}()
}

func (m *HarnessMonitor) Close() {
	m.wg.Wait()
}

func (m *HarnessMonitor) Snapshots() []domain.HarnessSnapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return []domain.HarnessSnapshot{
		cloneHarnessSnapshot(m.snapshots[domain.HarnessCodex]),
		cloneHarnessSnapshot(m.snapshots[domain.HarnessAntigravity]),
	}
}

func (m *HarnessMonitor) Refresh(ctx context.Context) []domain.HarnessSnapshot {
	m.syncAll(ctx, true)
	return m.Snapshots()
}

func (m *HarnessMonitor) syncAll(ctx context.Context, force bool) {
	if ctx.Err() != nil {
		return
	}
	m.refreshMu.Lock()
	defer m.refreshMu.Unlock()

	m.mu.RLock()
	prevCodex := cloneHarnessSnapshot(m.snapshots[domain.HarnessCodex])
	prevAgy := cloneHarnessSnapshot(m.snapshots[domain.HarnessAntigravity])
	backoffUntil := m.codexBackoff
	m.mu.RUnlock()

	var codexSnap, agySnap domain.HarnessSnapshot
	var nextBackoff time.Time
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if !force && !backoffUntil.IsZero() && time.Now().Before(backoffUntil) {
			codexSnap = prevCodex
			nextBackoff = backoffUntil
			return
		}
		codexSnap, nextBackoff = m.fetchCodex(ctx, prevCodex, force)
	}()
	go func() {
		defer wg.Done()
		agySnap = m.fetchAgy(ctx, prevAgy)
	}()
	wg.Wait()

	if ctx.Err() != nil {
		return
	}
	m.mu.Lock()
	m.snapshots[domain.HarnessCodex] = codexSnap
	m.snapshots[domain.HarnessAntigravity] = agySnap
	m.codexBackoff = nextBackoff
	m.mu.Unlock()
}

func (m *HarnessMonitor) collectCodex(ctx context.Context, prev domain.HarnessSnapshot, _ bool) (domain.HarnessSnapshot, time.Time) {
	now := time.Now().UTC()
	snap := domain.HarnessSnapshot{
		Harness:      domain.HarnessCodex,
		ModelsSource: "none",
		SyncedAt:     &now,
	}

	if ep, err := ResolveEntrypoint(domain.CLIConfig{Harness: domain.HarnessCodex}); err == nil {
		if ver, err := runCLIOutput(ctx, m.pm, ep, "--version"); err == nil && ver != "" {
			snap.CLIVersion = ver
			snap.Available = true
		}
	}

	home := resolveCodexHome(m.codexHome)
	auth := readCodexAuth(home)
	defer func() { auth.Token = "" }()

	models, modelsSource, modelsErr := fetchCodexModels(ctx, m.client, m.codexBaseURL, auth, home, snap.CLIVersion)
	snap.Models = models
	snap.ModelsSource = modelsSource
	snap.ModelsError = modelsErr

	var backoff time.Time
	switch auth.Kind {
	case "chatgpt":
		quota, retryAfter, err := fetchCodexUsage(ctx, m.client, m.codexBaseURL, auth)
		if err == nil {
			snap.Quota = quota
		} else {
			if retryAfter > 0 {
				backoff = time.Now().Add(time.Duration(retryAfter) * time.Second)
			}
			// Preserve same-account online snapshot in memory if available, else fall back to local session JSONL.
			if prev.Quota.Source == "online" && prev.Quota.AccountLabel == auth.Label && len(prev.Quota.Windows) > 0 {
				snap.Quota = prev.Quota
				snap.Quota.Error = err.Error()
			} else if local, ok := scanCodexLocalQuota(home); ok {
				local.AccountLabel = auth.Label
				local.Error = err.Error()
				snap.Quota = local
			} else {
				snap.Quota = domain.HarnessQuota{
					Source:       "error",
					AccountLabel: auth.Label,
					Error:        err.Error(),
				}
			}
		}
	case "api_key":
		snap.Quota = domain.HarnessQuota{
			Source: "api_key",
			Error:  "API Key 模式无 ChatGPT 订阅额度",
		}
	default:
		if local, ok := scanCodexLocalQuota(home); ok {
			snap.Quota = local
		} else {
			snap.Quota = domain.HarnessQuota{
				Source: auth.Kind,
				Error:  "未检测到 Codex ChatGPT 登录凭据",
			}
		}
	}
	return snap, backoff
}

func (m *HarnessMonitor) collectAntigravity(ctx context.Context, prev domain.HarnessSnapshot) domain.HarnessSnapshot {
	now := time.Now().UTC()
	snap := domain.HarnessSnapshot{
		Harness:      domain.HarnessAntigravity,
		ModelsSource: "none",
		Quota: domain.HarnessQuota{
			Source: "unsupported",
		},
		SyncedAt: &now,
	}

	ep, err := ResolveEntrypoint(domain.CLIConfig{Harness: domain.HarnessAntigravity})
	if err != nil {
		snap.ModelsError = "未检测到 agy CLI"
		if len(prev.Models) > 0 {
			snap.Models = prev.Models
			snap.ModelsSource = prev.ModelsSource
		}
		return snap
	}
	if ver, err := runCLIOutput(ctx, m.pm, ep, "--version"); err == nil && ver != "" {
		snap.CLIVersion = ver
		snap.Available = true
	}
	helpOut, _ := runCLIOutput(ctx, m.pm, ep, "--help")
	efforts := parseAntigravityEfforts(helpOut)

	modelsOut, err := runCLIOutput(ctx, m.pm, ep, "models")
	if err != nil {
		snap.ModelsError = "获取 Antigravity 模型列表失败"
		if len(prev.Models) > 0 {
			snap.Models = prev.Models
			snap.ModelsSource = prev.ModelsSource
		}
		return snap
	}
	models := parseAntigravityModels(modelsOut, efforts)
	if len(models) > 0 {
		snap.Models = models
		snap.ModelsSource = "cli"
		snap.Available = true
	} else if len(prev.Models) > 0 {
		snap.Models = prev.Models
		snap.ModelsSource = prev.ModelsSource
	} else {
		snap.ModelsError = "未解析到可用模型"
	}
	return snap
}

func cloneHarnessSnapshot(s domain.HarnessSnapshot) domain.HarnessSnapshot {
	out := s
	if len(s.Models) > 0 {
		out.Models = make([]domain.HarnessModel, len(s.Models))
		for i, item := range s.Models {
			m := item
			if len(item.ReasoningEfforts) > 0 {
				m.ReasoningEfforts = append([]domain.ReasoningEffortOption(nil), item.ReasoningEfforts...)
			}
			out.Models[i] = m
		}
	}
	if len(s.Quota.Windows) > 0 {
		out.Quota.Windows = make([]domain.QuotaWindow, len(s.Quota.Windows))
		for i, w := range s.Quota.Windows {
			cw := w
			if w.ResetAt != nil {
				t := *w.ResetAt
				cw.ResetAt = &t
			}
			out.Quota.Windows[i] = cw
		}
	}
	if s.Quota.ObservedAt != nil {
		t := *s.Quota.ObservedAt
		out.Quota.ObservedAt = &t
	}
	if s.SyncedAt != nil {
		t := *s.SyncedAt
		out.SyncedAt = &t
	}
	return out
}
