package domain

import (
	"net/mail"
	"strings"
	"unicode"
)

type MemberHandle struct {
	ID   MemberID
	Name string
}

// DirectedMentions recognizes @ followed by a Unicode word (including - and _)
// at a word boundary. Email local parts run directly into @. Markdown fences
// and matched backtick spans are treated as quoted material.
func DirectedMentions(body string) []string {
	if !strings.ContainsRune(body, '@') {
		return nil
	}
	var tokens []string
	var prose strings.Builder
	var fence byte
	var width int
	flush := func() {
		tokens = append(tokens, proseMentions(prose.String())...)
		prose.Reset()
	}
	for line := range strings.SplitSeq(body, "\n") {
		line = strings.TrimSuffix(line, "\r")
		trimmed := strings.TrimLeft(line, " ")
		if len(line)-len(trimmed) <= 3 && len(trimmed) >= 3 && (trimmed[0] == '`' || trimmed[0] == '~') {
			marker := trimmed[0]
			n := len(trimmed) - len(strings.TrimLeft(trimmed, string(marker)))
			if fence == 0 && n >= 3 && (marker != '`' || !strings.ContainsRune(trimmed[n:], '`')) {
				flush()
				fence, width = marker, n
				continue
			}
			if marker == fence && n >= width && strings.TrimSpace(trimmed[n:]) == "" {
				fence = 0
				continue
			}
		}
		if fence == 0 {
			prose.WriteString(line)
			prose.WriteByte('\n')
		}
	}
	flush()
	return tokens
}

func proseMentions(prose string) []string {
	runes := []rune(prose)
	// Index matching inline delimiters in one backwards pass. Unmatched
	// backticks are ordinary punctuation and cannot hide a mention.
	ends := map[int]int{}
	next := map[int]int{}
	for i := len(runes); i > 0; {
		i--
		if runes[i] != '`' {
			continue
		}
		end := i + 1
		for i > 0 && runes[i-1] == '`' {
			i--
		}
		n := end - i
		ends[i] = next[n]
		next[n] = end
	}
	var tokens []string
	for i := 0; i < len(runes); i++ {
		if end := ends[i]; end > 0 {
			i = end - 1
			continue
		}
		if runes[i] != '@' || i > 0 && !(unicode.IsSpace(runes[i-1]) || unicode.IsPunct(runes[i-1]) || unicode.IsSymbol(runes[i-1])) {
			continue
		}
		end := mentionWordEnd(runes, i+1)
		if end > i+1 {
			if strings.ContainsRune(string(runes[i+1:end]), '.') && emailBeforeMention(runes, i, end) {
				i = end - 1
				continue
			}
			tokens = append(tokens, string(runes[i+1:end]))
			i = end - 1
		}
	}
	return tokens
}

func mentionWordEnd(runes []rune, start int) int {
	word := func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) || r == '-' || r == '_'
	}
	end := start
	for end < len(runes) && (word(runes[end]) || runes[end] == '.' && end > start && end+1 < len(runes) && word(runes[end+1])) {
		end++
	}
	return end
}

// Dot-domain mailboxes also allow punctuation (such as +) and a quoted
// local part immediately before @. A standalone @word remains a mention.
func emailBeforeMention(runes []rune, at, end int) bool {
	if at == 0 {
		return false
	}
	start := at
	if runes[at-1] == '"' {
		for start = at - 2; start >= 0; start-- {
			if runes[start] == '"' && (start == 0 || runes[start-1] != '\\') {
				break
			}
		}
		if start < 0 {
			return false
		}
	} else {
		for start > 0 {
			r := runes[start-1]
			if !unicode.IsLetter(r) && !unicode.IsNumber(r) && !strings.ContainsRune(".!#$%&'*+-/=?^_`{|}~", r) {
				break
			}
			start--
		}
	}
	if start == at {
		return false
	}
	_, err := mail.ParseAddress(string(runes[start:end]))
	return err == nil
}

// ValidateDirectedMentions allows admin and the one member participating in
// the exchange. An ambiguous name or unknown handle cannot authorize routing.
func ValidateDirectedMentions(memberID MemberID, body string, members []MemberHandle) error {
	for _, token := range DirectedMentions(body) {
		if strings.EqualFold(token, "admin") {
			continue
		}
		allowed := memberID != "" && strings.EqualFold(token, string(memberID))
		for _, member := range members {
			// A multiword display name can start with the same token as
			// another member's handle. Treat that token as ambiguous.
			name := []rune(strings.TrimSpace(member.Name))
			head := string(name[:mentionWordEnd(name, 0)])
			if strings.EqualFold(token, string(member.ID)) || strings.EqualFold(token, head) {
				if member.ID != memberID {
					allowed = false
					break
				}
				allowed = true
			}
		}
		if !allowed {
			return &AppError{Code: ErrForbiddenCrossMember, Message: "cross-member mention"}
		}
	}
	return nil
}

func ValidateMemberRoute(senderID MemberID, targetType TargetType, targetID, body string, members []MemberHandle) error {
	if targetType != TargetTypeAdmin || targetID != "admin" {
		return &AppError{Code: ErrForbiddenCrossMember, Message: "member output must target admin"}
	}
	return ValidateDirectedMentions(senderID, body, members)
}
