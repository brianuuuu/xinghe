package domain

import (
	"strings"
	"unicode"
)

func invalidField(message string) error { return &AppError{Code: ErrInvalidRequest, Message: message} }

func ValidateSHA256Hex(value string) error {
	if len(value) != 64 {
		return invalidField("SHA-256 must contain 64 lowercase hexadecimal characters")
	}
	for _, c := range value {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return invalidField("SHA-256 must contain 64 lowercase hexadecimal characters")
		}
	}
	return nil
}

// ValidateRelativeSafePath performs lexical checks only. The runtime must also
// resolve symlinks/junctions and verify real containment before opening a path.
// Protocol paths use slash separators on every platform.
func ValidateRelativeSafePath(value string) error {
	if value == "" || strings.ContainsAny(value, "\\:*?\"<>|\x00") {
		return invalidField("unsafe relative path")
	}
	for _, c := range value {
		if unicode.IsControl(c) {
			return invalidField("control character in path")
		}
	}
	for _, part := range strings.Split(value, "/") {
		if err := validatePathComponent(part); err != nil {
			return err
		}
	}
	return nil
}
func validatePathComponent(part string) error {
	if part == "" || part == "." || part == ".." || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
		return invalidField("empty or ambiguous path component")
	}
	base := strings.ToUpper(strings.TrimRight(strings.SplitN(part, ".", 2)[0], " ."))
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$", "CLOCK$":
		return invalidField("reserved Windows device name")
	}
	if strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT") {
		suffix := base[3:]
		if len(suffix) == 1 && suffix[0] >= '1' && suffix[0] <= '9' || suffix == "¹" || suffix == "²" || suffix == "³" {
			return invalidField("reserved Windows device name")
		}
	}
	return nil
}

// ValidateFileScopePattern accepts exact paths, single-level stars, and a final
// directory /**. It intentionally does not implement shell or gitignore syntax.
func ValidateFileScopePattern(value string) error {
	if value == "" || strings.ContainsAny(value, "\\:!?[]{}$`~;|&()<>\"'\x00") {
		return invalidField("unsupported file_scope pattern")
	}
	for _, c := range value {
		if unicode.IsSpace(c) || unicode.IsControl(c) {
			return invalidField("whitespace in file_scope pattern")
		}
	}
	parts := strings.Split(value, "/")
	for i, part := range parts {
		if part == "**" {
			if i == 0 || i != len(parts)-1 {
				return invalidField("recursive wildcard must follow a directory and be final")
			}
			continue
		}
		if strings.Contains(part, "**") {
			return invalidField("unsupported recursive wildcard")
		}
		if err := validatePathComponent(part); err != nil {
			return err
		}
	}
	return nil
}
