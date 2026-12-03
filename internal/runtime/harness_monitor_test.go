package runtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
)

func makeTestJWT(claims map[string]any) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256"}`))
	body, _ := json.Marshal(claims)
	return header + "." + base64.RawURLEncoding.EncodeToString(body) + ".sig"
}

func TestCodexAuthAndQuotaParsing(t *testing.T) {
	home := t.TempDir()
	access := makeTestJWT(map[string]any{
		"sub": "user-123",
		"https://api.openai.com/auth": map[string]any{
			"chatgpt_account_id": "acct-42",
		},
	})
	idToken := makeTestJWT(map[string]any{
		"email": "alice@example.com",
	})
	authJSON, _ := json.Marshal(map[string]any{
		"tokens": map[string]any{
			"access_token": access,
			"id_token":     idToken,
		},
	})
	if err := os.WriteFile(filepath.Join(home, "auth.json"), authJSON, 0600); err != nil {
		t.Fatal(err)
	}

	auth := readCodexAuth(home)
	if auth.Kind != "chatgpt" || auth.Account != "acct-42" || auth.Label != "al***@example.com" {
		t.Fatalf("unexpected auth: %+v", auth)
	}

	modelsCache := `{
		"client_version": "0.172.0",
		"models": [
			{"slug":"hidden-model","display_name":"Hidden","visibility":"hide","priority":0},
			{"slug":"gpt-6.2-sol","display_name":"GPT-6.2-Sol","visibility":"list","priority":2,"default_reasoning_level":"medium","supported_reasoning_levels":[{"effort":"low","description":"fast"},{"effort":"medium","description":"balanced"},{"effort":"high","description":"deep"}]},
			{"slug":"gpt-6.2-astra","display_name":"GPT-6.2-Astra","visibility":"list","priority":1,"default_reasoning_level":"low","supported_reasoning_levels":[{"effort":"low"},{"effort":"xhigh"}]}
		]
	}`
	if err := os.WriteFile(filepath.Join(home, "models_cache.json"), []byte(modelsCache), 0600); err != nil {
		t.Fatal(err)
	}

	reset5h := time.Now().Add(3 * time.Hour).Unix()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+access || r.Header.Get("ChatGPT-Account-Id") != "acct-42" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/backend-api/wham/usage":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"account_id": "acct-42",
				"plan_type":  "plus",
				"rate_limit": map[string]any{
					"allowed":       true,
					"limit_reached": false,
					"primary_window": map[string]any{
						"used_percent":         14.5,
						"limit_window_seconds": 18000,
						"reset_at":             reset5h,
					},
					"secondary_window": map[string]any{
						"used_percent":         62.0,
						"limit_window_seconds": 604800,
						"reset_after_seconds":  86400,
					},
				},
				"credits": map[string]any{
					"has_credits": true,
					"unlimited":   false,
					"balance":     12.5,
				},
			})
		case "/backend-api/codex/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(modelsCache))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	mon := NewHarnessMonitor(
		NewProcessManager(),
		WithCodexHome(home),
		WithCodexAPIBase(srv.URL),
		WithHarnessHTTPClient(srv.Client()),
	)
	snap, backoff := mon.collectCodex(context.Background(), domain.HarnessSnapshot{}, true)
	if !backoff.IsZero() {
		t.Fatalf("unexpected backoff: %v", backoff)
	}
	if snap.Quota.Source != "online" || snap.Quota.PlanType != "plus" || snap.Quota.CreditBalance != "12.50" {
		t.Fatalf("unexpected quota: %+v", snap.Quota)
	}
	if len(snap.Quota.Windows) != 2 || snap.Quota.Windows[0].Name != "5 小时额度" || snap.Quota.Windows[0].RemainingPercent != 85.5 || snap.Quota.Windows[1].Name != "每周额度" {
		t.Fatalf("unexpected windows: %+v", snap.Quota.Windows)
	}
	if snap.ModelsSource != "online" || len(snap.Models) != 2 || snap.Models[0].ID != "gpt-6.2-astra" || snap.Models[1].ID != "gpt-6.2-sol" {
		t.Fatalf("unexpected models: source=%s models=%+v", snap.ModelsSource, snap.Models)
	}
	if len(snap.Models[1].ReasoningEfforts) != 3 || snap.Models[1].DefaultReasoningEffort != "medium" {
		t.Fatalf("unexpected reasoning efforts: %+v", snap.Models[1])
	}
}

func TestCodexLocalSessionQuotaFallbackAnd429Backoff(t *testing.T) {
	home := t.TempDir()
	access := makeTestJWT(map[string]any{"sub": "u-1"})
	authJSON, _ := json.Marshal(map[string]any{
		"tokens": map[string]any{"access_token": access, "account_id": "acct-1"},
	})
	if err := os.WriteFile(filepath.Join(home, "auth.json"), authJSON, 0600); err != nil {
		t.Fatal(err)
	}
	sessionsDir := filepath.Join(home, "sessions", "2026", "12")
	if err := os.MkdirAll(sessionsDir, 0700); err != nil {
		t.Fatal(err)
	}
	line := `{"timestamp":"2026-12-03T12:00:00Z","type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":35,"window_minutes":300,"resets_at":1796309000}}}}` + "\n"
	if err := os.WriteFile(filepath.Join(sessionsDir, "rollout.jsonl"), []byte(line), 0600); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "180")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	mon := NewHarnessMonitor(NewProcessManager(), WithCodexHome(home), WithCodexAPIBase(srv.URL), WithHarnessHTTPClient(srv.Client()))
	snap, backoff := mon.collectCodex(context.Background(), domain.HarnessSnapshot{}, true)
	if backoff.IsZero() {
		t.Fatal("expected 429 backoff timestamp")
	}
	if snap.Quota.Source != "local" || len(snap.Quota.Windows) != 1 || snap.Quota.Windows[0].RemainingPercent != 65 {
		t.Fatalf("expected local fallback snapshot, got %+v", snap.Quota)
	}
}

func TestAntigravityModelAndEffortParsing(t *testing.T) {
	help := "  --effort  Reasoning effort for the current CLI session (low|medium|high|xhigh|max)\n"
	efforts := parseAntigravityEfforts(help)
	if len(efforts) != 5 || efforts[0] != "low" || efforts[4] != "max" {
		t.Fatalf("unexpected efforts: %+v", efforts)
	}
	output := "Fetching available models...\ngemini-4-neon-high\tGemini 4 Neon (High)\nclaude-opus-5-5-medium\tClaude Opus 5.5 (Medium)\ngemini-pro-orchestrator\tOrchestrator (Carbon)\n"
	models := parseAntigravityModels(output, efforts)
	if len(models) != 3 {
		t.Fatalf("expected 3 models, got %+v", models)
	}
	if models[0].ID != "gemini-4-neon-high" || models[0].DefaultReasoningEffort != "high" || len(models[0].ReasoningEfforts) != 5 {
		t.Fatalf("unexpected first model: %+v", models[0])
	}
	if models[2].ID != "gemini-pro-orchestrator" || models[2].DefaultReasoningEffort != "" {
		t.Fatalf("unexpected orchestrator model: %+v", models[2])
	}
}
