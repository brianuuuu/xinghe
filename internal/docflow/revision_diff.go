package docflow

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/brianuuuu/xinghe/internal/domain"
)

type FieldDiff struct {
	Field    string
	From, To any
}
type SectionDiff struct{ Section, From, To string }
type RevisionDiff struct {
	FromRevisionID, ToRevisionID domain.RevisionID
	Fields                       []FieldDiff
	Sections                     []SectionDiff
	UnifiedDiff                  string
}

// ComputeRevisionDiff compares immutable revisions, never their current heads.
func ComputeRevisionDiff(from, to domain.Revision) RevisionDiff {
	d := RevisionDiff{FromRevisionID: from.ID, ToRevisionID: to.ID}
	var a, b map[string]any
	rawA, _ := json.Marshal(from.Structured)
	rawB, _ := json.Marshal(to.Structured)
	_ = json.Unmarshal(rawA, &a)
	_ = json.Unmarshal(rawB, &b)
	var walk func(string, any, any)
	walk = func(path string, x, y any) {
		if reflect.DeepEqual(x, y) {
			return
		}
		xm, xok := x.(map[string]any)
		ym, yok := y.(map[string]any)
		if xok && yok {
			keys := map[string]bool{}
			for k := range xm {
				keys[k] = true
			}
			for k := range ym {
				keys[k] = true
			}
			names := []string{}
			for k := range keys {
				names = append(names, k)
			}
			sort.Strings(names)
			for _, k := range names {
				next := k
				if path != "" {
					next = path + "." + k
				}
				walk(next, xm[k], ym[k])
			}
			return
		}
		d.Fields = append(d.Fields, FieldDiff{path, x, y})
	}
	walk("", a, b)
	sections := func(v domain.Revision) map[string]string {
		_, body, err := ParseFrontmatter(v.RawMarkdown)
		if err != nil {
			return map[string]string{"body": v.RawMarkdown}
		}
		if v.DocType == domain.DocTypeTask || v.DocType == domain.DocTypeReviewTask {
			parts, _ := taskSections(body)
			return parts
		}
		return map[string]string{"body": body}
	}
	sa, sb := sections(from), sections(to)
	keys := map[string]bool{}
	for k := range sa {
		keys[k] = true
	}
	for k := range sb {
		keys[k] = true
	}
	names := []string{}
	for k := range keys {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		if sa[k] != sb[k] {
			d.Sections = append(d.Sections, SectionDiff{k, sa[k], sb[k]})
		}
	}
	if from.RawMarkdown != to.RawMarkdown {
		d.UnifiedDiff = unifiedLines(string(from.ID), string(to.ID), from.RawMarkdown, to.RawMarkdown)
	}
	return d
}

// A complete-context unified hunk uses bounded memory and remains applicable
// even for very large documents; common prefix/suffix lines retain context.
func unifiedLines(from, to, a, b string) string {
	lines := func(s string) []string {
		if s == "" {
			return nil
		}
		return strings.SplitAfter(s, "\n")
	}
	x, y := lines(a), lines(b)
	if len(x) > 0 && x[len(x)-1] == "" {
		x = x[:len(x)-1]
	}
	if len(y) > 0 && y[len(y)-1] == "" {
		y = y[:len(y)-1]
	}
	prefix := 0
	for prefix < len(x) && prefix < len(y) && x[prefix] == y[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(x)-prefix && suffix < len(y)-prefix && x[len(x)-1-suffix] == y[len(y)-1-suffix] {
		suffix++
	}
	var out strings.Builder
	startX, startY := 1, 1
	if len(x) == 0 {
		startX = 0
	}
	if len(y) == 0 {
		startY = 0
	}
	fmt.Fprintf(&out, "--- %s\n+++ %s\n@@ -%d,%d +%d,%d @@\n", from, to, startX, len(x), startY, len(y))
	emit := func(mark string, line string) {
		out.WriteString(mark + line)
		if !strings.HasSuffix(line, "\n") {
			out.WriteString("\n\\ No newline at end of file\n")
		}
	}
	for _, line := range x[:prefix] {
		emit(" ", line)
	}
	for _, line := range x[prefix : len(x)-suffix] {
		emit("-", line)
	}
	for _, line := range y[prefix : len(y)-suffix] {
		emit("+", line)
	}
	for _, line := range x[len(x)-suffix:] {
		emit(" ", line)
	}
	return out.String()
}
