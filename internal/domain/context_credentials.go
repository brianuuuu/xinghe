package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

var contextCredentialPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?is)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(?:-----END [A-Z ]*PRIVATE KEY-----|$)`),
	regexp.MustCompile(`(?i)\b(?:set-cookie|cookie)[\x60"']?\s*[:=][^\r\n]*`),
	regexp.MustCompile(`(?i)\bauthorization["']?\s*[:=]\s*["']?Basic\s+[^\s,;"'<>]+`),
	regexp.MustCompile(`(?i)\bBearer\s+[^\s,;"'<>]+`),
	regexp.MustCompile(`(?i)\b(?:[a-z0-9_-]*(?:api[_-]?key|token|password|passwd|secret)|bootstrap[_-]?credential|xinghe[_-]?session|csrf|authorization|x-csrf-token)[\x60"']?\s*[:=]\s*(?:"(?:\\.|[^"\\])*"|'[^']*'|\x60[^\x60]*\x60|[^\s,;"'<>]+)`),
	regexp.MustCompile(`(?i)\bsk[-_][a-z0-9_-]+`),
	regexp.MustCompile(`\beyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\b`),
}

var hexCredentialRun = regexp.MustCompile(`[0-9a-f]{64,}`)

func ContextCredentialScrubber(disallowed, credentialHashes []string) func(string) string {
	scrub := KnownCredentialScrubber(disallowed, credentialHashes)
	return func(value string) string {
		value = scrub(value)
		for _, pattern := range contextCredentialPatterns {
			value = pattern.ReplaceAllString(value, "[REDACTED]")
		}
		return value
	}
}

// KnownCredentialScrubber removes configured values and both forms of session credentials.
func KnownCredentialScrubber(disallowed, credentialHashes []string) func(string) string {
	const redacted = "[REDACTED]"
	var literals []string
	for _, value := range append(slices.Clone(disallowed), credentialHashes...) {
		if value != "" {
			quoted, _ := json.Marshal(value)
			literals = append(literals, value, string(quoted[1:len(quoted)-1]))
		}
	}
	slices.SortFunc(literals, func(a, b string) int { return len(b) - len(a) })
	pairs := make([]string, 0, 2*len(literals))
	for _, value := range literals {
		pairs = append(pairs, value, redacted)
	}
	replace := strings.NewReplacer(pairs...)
	hashes := make(map[string]bool, len(credentialHashes))
	for _, hash := range credentialHashes {
		if hash != "" {
			hashes[hash] = true
		}
	}
	return func(value string) string {
		value = replace.Replace(value)
		if len(hashes) != 0 {
			// Admin sessions and CSRF tokens use 32 random bytes in lowercase hex.
			value = hexCredentialRun.ReplaceAllStringFunc(value, func(run string) string {
				for i := 0; i+64 <= len(run); i++ {
					digest := sha256.Sum256([]byte(run[i : i+64]))
					if hashes[hex.EncodeToString(digest[:])] {
						return redacted
					}
				}
				return run
			})
		}
		return value
	}
}
