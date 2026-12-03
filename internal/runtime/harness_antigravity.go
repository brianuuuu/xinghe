package runtime

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
)

var agyEffortPattern = regexp.MustCompile(`--effort\b[^\n]*\(([a-z|]+)\)`)

func parseAntigravityEfforts(helpOutput string) []string {
	if m := agyEffortPattern.FindStringSubmatch(helpOutput); len(m) == 2 {
		parts := strings.Split(m[1], "|")
		var out []string
		for _, p := range parts {
			if e := strings.TrimSpace(p); e != "" {
				out = append(out, e)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return []string{"low", "medium", "high", "xhigh", "max"}
}

func inferSuffixEffort(modelID string) string {
	for _, suffix := range []string{"xhigh", "high", "medium", "low", "max", "ultra"} {
		if strings.HasSuffix(strings.ToLower(modelID), "-"+suffix) {
			return suffix
		}
	}
	return ""
}

func parseAntigravityModels(output string, cliEfforts []string) []domain.HarnessModel {
	if len(cliEfforts) == 0 {
		cliEfforts = []string{"low", "medium", "high", "xhigh", "max"}
	}
	defaultOptions := make([]domain.ReasoningEffortOption, 0, len(cliEfforts))
	for _, e := range cliEfforts {
		defaultOptions = append(defaultOptions, domain.ReasoningEffortOption{Effort: e})
	}

	var models []domain.HarnessModel
	seen := map[string]bool{}
	for _, rawLine := range strings.Split(output, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(strings.ToLower(line), "fetching ") {
			continue
		}
		id, display, ok := strings.Cut(line, "\t")
		if !ok {
			fields := strings.Fields(line)
			if len(fields) == 0 || strings.Contains(fields[0], ":") {
				continue
			}
			id = fields[0]
			if len(fields) > 1 {
				display = strings.Join(fields[1:], " ")
			}
		}
		id = strings.TrimSpace(id)
		display = strings.TrimSpace(display)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if display == "" {
			display = id
		}
		def := inferSuffixEffort(id)
		models = append(models, domain.HarnessModel{
			ID:                     id,
			DisplayName:            display,
			DefaultReasoningEffort: def,
			ReasoningEfforts:       append([]domain.ReasoningEffortOption(nil), defaultOptions...),
		})
	}
	return models
}

func runCLIOutput(ctx context.Context, pm *ProcessManager, ep Entrypoint, args ...string) (string, error) {
	runCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	h, err := pm.StartNative(runCtx, ep, args, "", 0, strings.NewReader(""))
	if err != nil {
		return "", err
	}
	defer pm.Forget(h)
	out, err := pm.Wait(runCtx, h)
	if err != nil {
		return "", err
	}
	if out.ExitCode == nil || *out.ExitCode != 0 {
		return "", entryError(errExitNonZero)
	}
	return strings.TrimSpace(string(out.Stdout)), nil
}

var errExitNonZero = errors.New("CLI command exited with non-zero status")
