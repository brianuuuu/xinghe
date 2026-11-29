package domain_test

import (
	"errors"
	"github.com/brianuuuu/xinghe/internal/domain"
	"strings"
	"testing"
)

func TestSHA256Hex(t *testing.T) {
	for _, value := range []string{strings.Repeat("0", 64), strings.Repeat("abcdef01", 8)} {
		if err := domain.ValidateSHA256Hex(value); err != nil {
			t.Fatal(err)
		}
	}
	for _, value := range []string{"", strings.Repeat("a", 63), strings.Repeat("a", 65), strings.Repeat("A", 64), strings.Repeat("g", 64), strings.Repeat("a", 63) + "\n", strings.Repeat("é", 32)} {
		if err := domain.ValidateSHA256Hex(value); err == nil {
			t.Errorf("accepted %q", value)
		}
	}
}
func TestRelativeSafePath(t *testing.T) {
	for _, value := range []string{"report.md", "dir/report.md", "中文/说明.md", "folder with spaces/a.txt", ".gitignore", "foo..bar", "com10.txt", "auxiliary.txt"} {
		if err := domain.ValidateRelativeSafePath(value); err != nil {
			t.Errorf("rejected %q: %v", value, err)
		}
	}
	for _, value := range []string{"", "/root", "C:/x", "C:x", `\\server\share`, `dir\file`, "../x", "a/../b", "./a", "a//b", "a/", "a\x00b", "x:stream", "CON", "con.txt", "dir/NUL.json", "PRN", "AUX", "COM1", "LPT9.txt", "COM¹.txt", "LPT²", "con .txt", "CONIN$", "CONOUT$", "foo.", "foo ", "a\nb", "a?b", "a*b", "a|b", "a<b"} {
		t.Run(value, func(t *testing.T) {
			err := domain.ValidateRelativeSafePath(value)
			var app *domain.AppError
			if !errors.As(err, &app) || app.Code != domain.ErrInvalidRequest {
				t.Fatalf("unsafe path accepted or wrong error: %v", err)
			}
		})
	}
}
func TestFileScopePattern(t *testing.T) {
	for _, value := range []string{"main.go", "src/**", "src/*.go", "*", "*.md", "src/*/test.go", "文档/说明.md", ".gitignore"} {
		if err := domain.ValidateFileScopePattern(value); err != nil {
			t.Errorf("rejected %q: %v", value, err)
		}
	}
	for _, value := range []string{"", "/src/**", "C:/src/*", `\\server\share`, `src\*`, "../*", "src/../*", "!src/**", "src/**/a", "**", "a**b", "src/***", "${HOME}/a", "~/a", "$(cmd)", "`cmd`", "a;cmd", "a|cmd", "a&cmd", "[ab].go", "{a,b}", "a?.go", "all source files", "src/\tfile", "src/\u00a0file", "src/", "src//a", "./src", "NUL/*", "a\x00b"} {
		if err := domain.ValidateFileScopePattern(value); err == nil {
			t.Errorf("accepted %q", value)
		}
	}
}
