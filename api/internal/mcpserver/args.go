package mcpserver

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The reading of a tool's nested arguments: each value is read at its path
// (questions[0].options[2].label), so a refusal names exactly what to fix.

// field is a string at key of m, trimmed, or why it is refused. An optional
// one that is absent, null or blank is "".
func field(m map[string]any, key, path string, max int, required bool) (string, string) {
	v, ok := m[key]
	if !ok || v == nil {
		if required {
			return "", path + " is required."
		}
		return "", ""
	}
	s, ok := v.(string)
	if !ok {
		return "", path + " must be text."
	}
	s = strings.TrimSpace(s)
	if s == "" {
		if required {
			return "", path + " is required."
		}
		return "", ""
	}
	if n := utf8.RuneCountInString(s); n > max {
		return "", path + " is at most " + strconv.Itoa(max) + " characters; this one is " + strconv.Itoa(n) + "."
	}
	if why := markupProblem(path, s); why != "" {
		return "", why
	}
	return s, ""
}

// flag is a boolean at key of m, false where absent, or why it is refused.
func flag(m map[string]any, key, path string) (bool, string) {
	v, ok := m[key]
	if !ok || v == nil {
		return false, ""
	}
	b, ok := v.(bool)
	if !ok {
		return false, path + " must be true or false."
	}
	return b, ""
}

// flagOr is the boolean at key of m, or otherwise when it is absent, or why it is refused.
func flagOr(m map[string]any, key, path string, otherwise bool) (bool, string) {
	if v, ok := m[key]; !ok || v == nil {
		return otherwise, ""
	}
	return flag(m, key, path)
}

// list is an array at key of m of min to max items, or why it is refused.
func list(m map[string]any, key, path string, min, max int) ([]any, string) {
	v, ok := m[key]
	if !ok || v == nil {
		return nil, path + " is required."
	}
	items, ok := v.([]any)
	if !ok {
		return nil, path + " must be a list."
	}
	switch {
	case min == max && len(items) != min:
		return nil, fmt.Sprintf("%s holds exactly %d; this one holds %d.", path, min, len(items))
	case len(items) < min:
		return nil, fmt.Sprintf("%s holds at least %d; this one holds %d.", path, min, len(items))
	case len(items) > max:
		return nil, fmt.Sprintf("%s holds at most %d; this one holds %d.", path, max, len(items))
	}
	return items, ""
}

// object is v as a JSON object, or why it is refused.
func object(v any, path string) (map[string]any, string) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, path + " must be an object."
	}
	return m, ""
}

// unexpectedAt says m names no key but the allowed ones.
func unexpectedAt(m map[string]any, path string, allowed ...string) string {
	for k := range m {
		known := false
		for _, a := range allowed {
			known = known || k == a
		}
		if !known {
			return path + " takes no field " + cleanName(k) + "."
		}
	}
	return ""
}

// cut is s at most max characters, an ellipsis where it was cut.
func cut(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max-1]) + "…"
}
