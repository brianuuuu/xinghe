package runtime

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
)

const (
	defaultCodexAPIBase = "https://chatgpt.com"
	maxSmallFileBytes   = 1 << 20
	maxLocalScanFiles   = 24
	maxLocalScanBytes   = 16 << 20
	maxLocalLineBytes   = 2 << 20
)

type codexAuth struct {
	Token    string
	Account  string
	Label    string
	Kind     string // "chatgpt" | "api_key" | "missing" | "invalid" | "unsupported"
	Location string
}

func clearBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

func resolveCodexHome(override string) string {
	if strings.TrimSpace(override) != "" {
		return strings.TrimSpace(override)
	}
	if env := strings.TrimSpace(os.Getenv("CODEX_HOME")); env != "" {
		return env
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".codex")
}

func readSmallFile(path string, capBytes int64) ([]byte, bool) {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() || info.Size() > capBytes {
		return nil, false
	}
	data, err := os.ReadFile(path)
	if err != nil || int64(len(data)) > capBytes {
		return nil, false
	}
	return data, true
}

func codexConfigUsesKeyring(home string) bool {
	raw, ok := readSmallFile(filepath.Join(home, "config.toml"), 256<<10)
	if !ok {
		return false
	}
	scanner := bufio.NewScanner(strings.NewReader(string(raw)))
	for scanner.Scan() {
		line := scanner.Text()
		if idx := strings.IndexByte(line, '#'); idx >= 0 {
			line = line[:idx]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") {
			break // Only root-level cli_auth_credentials_store applies.
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		if strings.TrimSpace(k) == "cli_auth_credentials_store" {
			lv := strings.ToLower(v)
			return strings.Contains(lv, "keyring") || strings.Contains(lv, "auto")
		}
	}
	return false
}

func decodeJWTPayload(token string) map[string]any {
	parts := strings.Split(token, ".")
	if len(parts) < 2 || len(parts[1]) == 0 || len(parts[1]) > 65536 {
		return nil
	}
	decoded, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		if decoded, err = base64.URLEncoding.DecodeString(parts[1]); err != nil {
			return nil
		}
	}
	var out map[string]any
	if json.Unmarshal(decoded, &out) != nil {
		return nil
	}
	return out
}

func maskEmail(email string) string {
	at := strings.IndexByte(email, '@')
	if at < 0 {
		return "已登录 ChatGPT"
	}
	prefix := email[:at]
	if len(prefix) > 2 {
		prefix = prefix[:2]
	}
	return prefix + "***" + email[at:]
}

func nestedString(m map[string]any, keys ...string) string {
	cur := any(m)
	for _, k := range keys {
		obj, ok := cur.(map[string]any)
		if !ok {
			return ""
		}
		cur = obj[k]
	}
	s, _ := cur.(string)
	return s
}

func readCodexAuth(home string) codexAuth {
	a := codexAuth{Kind: "missing", Location: "auth.json"}
	if home == "" {
		return a
	}
	authPath := filepath.Join(home, "auth.json")
	var raw map[string]any
	if data, ok := readSmallFile(authPath, maxSmallFileBytes); ok {
		_ = json.Unmarshal(data, &raw)
		clearBytes(data)
	}
	if raw == nil || codexConfigUsesKeyring(home) {
		if credBytes, ok := readWindowsCodexCredential(home); ok {
			var cred map[string]any
			if json.Unmarshal(credBytes, &cred) == nil && cred != nil {
				raw = cred
				a.Location = "Windows 凭据管理器"
			}
			clearBytes(credBytes)
		}
	}
	if raw == nil {
		if _, err := os.Stat(authPath); err == nil {
			a.Kind = "invalid"
		}
		return a
	}
	a.Token = nestedString(raw, "tokens", "access_token")
	a.Account = nestedString(raw, "tokens", "account_id")
	if a.Token == "" {
		if nestedString(raw, "OPENAI_API_KEY") != "" {
			a.Kind = "api_key"
		} else {
			a.Kind = "unsupported"
		}
		return a
	}
	a.Kind = "chatgpt"
	idClaims := decodeJWTPayload(nestedString(raw, "tokens", "id_token"))
	accessClaims := decodeJWTPayload(a.Token)
	if a.Account == "" {
		a.Account = nestedString(accessClaims, "https://api.openai.com/auth", "chatgpt_account_id")
	}
	email := nestedString(idClaims, "email")
	if email == "" {
		email = nestedString(accessClaims, "https://api.openai.com/profile", "email")
	}
	a.Label = maskEmail(email)
	return a
}

func isPrintableASCII(s string) bool {
	if len(s) >= 32768 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 32 || s[i] >= 127 {
			return false
		}
	}
	return true
}

func newHarnessHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 12 * time.Second,
		Transport: &http.Transport{
			Proxy:           systemProxyFunc,
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func jsonFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		if !math.IsNaN(x) && !math.IsInf(x, 0) {
			return x, true
		}
	case json.Number:
		if f, err := x.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return f, true
		}
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(x), 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return f, true
		}
	}
	return 0, false
}

func jsonInt64(m map[string]any, key string) (int64, bool) {
	if m == nil {
		return 0, false
	}
	f, ok := jsonFloat(m[key])
	if !ok || f < 0 || f >= 9e15 {
		return 0, false
	}
	return int64(f), true
}

func formatCodexWindowName(name string, seconds int64) string {
	if name == "主要额度" || name == "周期额度" {
		switch seconds {
		case 18000:
			return "5 小时额度"
		case 604800:
			return "每周额度"
		}
		if seconds > 0 {
			return fmt.Sprintf("%d 分钟额度", seconds/60)
		}
	}
	return name
}

func parseCodexWindow(obj map[string]any, name string, local bool, observed time.Time) (domain.QuotaWindow, bool) {
	if obj == nil {
		return domain.QuotaWindow{}, false
	}
	used, ok := jsonFloat(obj["used_percent"])
	if !ok || used < 0 || used > 100 {
		return domain.QuotaWindow{}, false
	}
	var secs int64
	if local {
		if mins, ok := jsonInt64(obj, "window_minutes"); ok {
			secs = mins * 60
		}
	} else {
		secs, _ = jsonInt64(obj, "limit_window_seconds")
	}
	var resetAt *time.Time
	resetKey := "reset_at"
	if local {
		resetKey = "resets_at"
	}
	if ts, ok := jsonInt64(obj, resetKey); ok && ts > 0 {
		t := time.Unix(ts, 0).UTC()
		resetAt = &t
	} else if !local {
		if after, ok := jsonInt64(obj, "reset_after_seconds"); ok && after > 0 {
			t := observed.Add(time.Duration(after) * time.Second).UTC()
			resetAt = &t
		}
	}
	rem := math.Max(0, math.Min(100, 100-used))
	return domain.QuotaWindow{
		Name:             formatCodexWindowName(name, secs),
		UsedPercent:      math.Round(used*10) / 10,
		RemainingPercent: math.Round(rem*10) / 10,
		WindowSeconds:    secs,
		ResetAt:          resetAt,
	}, true
}

func parseCodexQuotaMap(j map[string]any, local bool, observed time.Time) domain.HarnessQuota {
	obs := observed.UTC()
	q := domain.HarnessQuota{
		Source:     "online",
		ObservedAt: &obs,
	}
	if local {
		q.Source = "local"
	}
	if s, ok := j["plan_type"].(string); ok {
		q.PlanType = s
	}
	rateMap := j
	if !local {
		rateMap, _ = j["rate_limit"].(map[string]any)
	}
	addWindow := func(v any, name string) {
		if len(q.Windows) >= 16 {
			return
		}
		if obj, ok := v.(map[string]any); ok {
			if w, valid := parseCodexWindow(obj, name, local, obs); valid {
				q.Windows = append(q.Windows, w)
			}
		}
	}
	if rateMap != nil {
		if local {
			addWindow(rateMap["primary"], "主要额度")
			addWindow(rateMap["secondary"], "周期额度")
		} else {
			addWindow(rateMap["primary_window"], "主要额度")
			addWindow(rateMap["secondary_window"], "周期额度")
		}
		if lr, ok := rateMap["limit_reached"].(bool); ok && lr {
			q.LimitReached = true
		}
		if allowed, ok := rateMap["allowed"].(bool); ok && !allowed {
			q.LimitReached = true
		}
	}
	if !local {
		if extras, ok := j["additional_rate_limits"].([]any); ok {
			for _, item := range extras {
				entry, ok := item.(map[string]any)
				if !ok {
					continue
				}
				name, _ := entry["limit_name"].(string)
				if name == "" {
					name, _ = entry["metered_feature"].(string)
				}
				if name == "" {
					name = "附加额度"
				}
				if er, ok := entry["rate_limit"].(map[string]any); ok {
					addWindow(er["primary_window"], name)
					addWindow(er["secondary_window"], name+" · 周期")
				}
				if len(q.Windows) >= 16 {
					break
				}
			}
		}
		if cr, ok := j["code_review_rate_limit"].(map[string]any); ok {
			addWindow(cr["primary_window"], "代码审查")
			addWindow(cr["secondary_window"], "代码审查 · 周期")
		}
	}
	if credits, ok := j["credits"].(map[string]any); ok {
		q.HasCredits, _ = credits["has_credits"].(bool)
		q.Unlimited, _ = credits["unlimited"].(bool)
		if bal, ok := jsonFloat(credits["balance"]); ok && bal >= 0 {
			q.CreditBalance = fmt.Sprintf("%.2f", bal)
		}
	}
	return q
}

func fetchCodexUsage(ctx context.Context, client *http.Client, baseURL string, auth codexAuth) (domain.HarnessQuota, int, error) {
	if !isPrintableASCII(auth.Token) || !isPrintableASCII(auth.Account) {
		return domain.HarnessQuota{}, 0, fmt.Errorf("登录凭据格式异常，请重新登录 Codex")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/backend-api/wham/usage", nil)
	if err != nil {
		return domain.HarnessQuota{}, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+auth.Token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Xinghe/1.0")
	if auth.Account != "" {
		req.Header.Set("ChatGPT-Account-Id", auth.Account)
	}
	resp, err := client.Do(req)
	if err != nil {
		return domain.HarnessQuota{}, 0, fmt.Errorf("网络连接失败，请检查网络或系统代理")
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		switch resp.StatusCode {
		case http.StatusUnauthorized:
			return domain.HarnessQuota{}, 0, fmt.Errorf("Codex 登录已过期，请重新登录")
		case http.StatusForbidden:
			return domain.HarnessQuota{}, 0, fmt.Errorf("额度接口拒绝访问（403）")
		case http.StatusTooManyRequests:
			retry := 300
			if raw := strings.TrimSpace(resp.Header.Get("Retry-After")); raw != "" {
				if n, err := strconv.Atoi(raw); err == nil {
					if n < 60 {
						n = 60
					} else if n > 3600 {
						n = 3600
					}
					retry = n
				}
			}
			return domain.HarnessQuota{}, retry, fmt.Errorf("额度请求过于频繁（429），已自动退避")
		default:
			return domain.HarnessQuota{}, 0, fmt.Errorf("额度服务暂不可用（HTTP %d）", resp.StatusCode)
		}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSmallFileBytes+1))
	if err != nil || len(body) > maxSmallFileBytes {
		return domain.HarnessQuota{}, 0, fmt.Errorf("读取额度响应失败")
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil || payload == nil {
		return domain.HarnessQuota{}, 0, fmt.Errorf("无法解析额度响应")
	}
	returnedAccount, _ := payload["account_id"].(string)
	if returnedAccount == "" {
		returnedAccount, _ = payload["accountId"].(string)
	}
	if returnedAccount != "" && auth.Account != "" && returnedAccount != auth.Account {
		return domain.HarnessQuota{}, 0, fmt.Errorf("返回账户与当前登录不一致")
	}
	q := parseCodexQuotaMap(payload, false, time.Now().UTC())
	q.AccountLabel = auth.Label
	if len(q.Windows) == 0 {
		return q, 0, fmt.Errorf("此账户未返回可用额度窗口")
	}
	return q, 0, nil
}

func scanCodexLocalQuota(home string) (domain.HarnessQuota, bool) {
	if home == "" {
		return domain.HarnessQuota{}, false
	}
	type candidate struct {
		path string
		mod  time.Time
	}
	cutoff := time.Now().Add(-31 * 24 * time.Hour)
	var files []candidate
	for _, sub := range []string{"sessions", "archived_sessions"} {
		root := filepath.Join(home, sub)
		_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil || d == nil || d.IsDir() || filepath.Ext(p) != ".jsonl" {
				return nil
			}
			info, err := d.Info()
			if err != nil || info.ModTime().Before(cutoff) {
				return nil
			}
			files = append(files, candidate{path: p, mod: info.ModTime()})
			return nil
		})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
	if len(files) > maxLocalScanFiles {
		files = files[:maxLocalScanFiles]
	}

	var best domain.HarnessQuota
	var bestTime time.Time
	var bytesRead int64
	for _, file := range files {
		if bytesRead >= maxLocalScanBytes {
			break
		}
		f, err := os.Open(file.path)
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 64<<10), maxLocalLineBytes)
		for scanner.Scan() {
			line := scanner.Bytes()
			bytesRead += int64(len(line)) + 1
			if bytesRead >= maxLocalScanBytes {
				break
			}
			if !strings.Contains(string(line), `"token_count"`) || !strings.Contains(string(line), `"rate_limits"`) {
				continue
			}
			var row map[string]any
			if json.Unmarshal(line, &row) != nil {
				continue
			}
			if row["type"] != "event_msg" {
				continue
			}
			payload, _ := row["payload"].(map[string]any)
			if payload == nil || payload["type"] != "token_count" {
				continue
			}
			rl, _ := payload["rate_limits"].(map[string]any)
			if rl == nil {
				continue
			}
			tsStr, _ := row["timestamp"].(string)
			when, err := time.Parse(time.RFC3339Nano, tsStr)
			if err != nil {
				continue
			}
			if !bestTime.IsZero() && when.Before(bestTime) {
				continue
			}
			parsed := parseCodexQuotaMap(rl, true, when.UTC())
			if len(parsed.Windows) > 0 {
				best = parsed
				bestTime = when
			}
		}
		_ = f.Close()
		// Stop early once we found a fresh snapshot from the most recent session file.
		if !bestTime.IsZero() && time.Since(bestTime) < 24*time.Hour {
			break
		}
	}
	return best, len(best.Windows) > 0
}

type codexModelCachePayload struct {
	ClientVersion string `json:"client_version"`
	Models        []struct {
		Slug                    string `json:"slug"`
		DisplayName             string `json:"display_name"`
		Description             string `json:"description"`
		Visibility              string `json:"visibility"`
		Priority                *int   `json:"priority"`
		DefaultReasoningLevel   string `json:"default_reasoning_level"`
		SupportedReasoningLevel []struct {
			Effort      string `json:"effort"`
			Description string `json:"description"`
		} `json:"supported_reasoning_levels"`
	} `json:"models"`
}

func parseCodexModelsJSON(raw []byte) ([]domain.HarnessModel, string, error) {
	var payload codexModelCachePayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, "", err
	}
	type ranked struct {
		model    domain.HarnessModel
		priority int
		index    int
	}
	var list []ranked
	for i, item := range payload.Models {
		if strings.TrimSpace(item.Slug) == "" || item.Visibility == "hide" {
			continue
		}
		display := strings.TrimSpace(item.DisplayName)
		if display == "" {
			display = item.Slug
		}
		var efforts []domain.ReasoningEffortOption
		for _, lv := range item.SupportedReasoningLevel {
			if e := strings.TrimSpace(lv.Effort); e != "" {
				efforts = append(efforts, domain.ReasoningEffortOption{Effort: e, Description: strings.TrimSpace(lv.Description)})
			}
		}
		prio := 10000 + i
		if item.Priority != nil {
			prio = *item.Priority
		}
		list = append(list, ranked{
			model: domain.HarnessModel{
				ID:                     strings.TrimSpace(item.Slug),
				DisplayName:            display,
				Description:            strings.TrimSpace(item.Description),
				DefaultReasoningEffort: strings.TrimSpace(item.DefaultReasoningLevel),
				ReasoningEfforts:       efforts,
			},
			priority: prio,
			index:    i,
		})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].priority != list[j].priority {
			return list[i].priority < list[j].priority
		}
		return list[i].index < list[j].index
	})
	out := make([]domain.HarnessModel, len(list))
	for i := range list {
		out[i] = list[i].model
	}
	return out, strings.TrimSpace(payload.ClientVersion), nil
}

func extractSemver(raw string) string {
	for _, tok := range strings.Fields(raw) {
		trimmed := strings.TrimPrefix(strings.Trim(tok, "(),;"), "v")
		parts := strings.Split(trimmed, ".")
		if len(parts) >= 2 {
			if _, err := strconv.Atoi(parts[0]); err == nil {
				return trimmed
			}
		}
	}
	return ""
}

func fetchCodexModels(ctx context.Context, client *http.Client, baseURL string, auth codexAuth, home, cliVersion string) ([]domain.HarnessModel, string, string) {
	var cachedModels []domain.HarnessModel
	var cacheClientVersion string
	if home != "" {
		if raw, ok := readSmallFile(filepath.Join(home, "models_cache.json"), 4<<20); ok {
			if models, cv, err := parseCodexModelsJSON(raw); err == nil {
				cachedModels = models
				cacheClientVersion = cv
			}
		}
	}

	ver := extractSemver(cliVersion)
	if ver == "" {
		ver = cacheClientVersion
	}
	if auth.Kind == "chatgpt" && isPrintableASCII(auth.Token) && ver != "" {
		endpoint := strings.TrimRight(baseURL, "/") + "/backend-api/codex/models?client_version=" + url.QueryEscape(ver)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err == nil {
			req.Header.Set("Authorization", "Bearer "+auth.Token)
			req.Header.Set("Accept", "application/json")
			req.Header.Set("User-Agent", "Xinghe/1.0")
			if auth.Account != "" {
				req.Header.Set("ChatGPT-Account-Id", auth.Account)
			}
			if resp, err := client.Do(req); err == nil {
				defer resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					if body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20)); err == nil {
						if models, _, err := parseCodexModelsJSON(body); err == nil && len(models) > 0 {
							return models, "online", ""
						}
					}
				}
			}
		}
	}
	if len(cachedModels) > 0 {
		return cachedModels, "cache", ""
	}
	return nil, "none", "未发现 Codex 模型列表"
}
