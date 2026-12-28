// Package textclean provides UTF-8/NUL-safe string and JSON sanitizers for PostgreSQL text/jsonb columns.
package textclean

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"unicode/utf8"
)

// Clean removes NUL bytes (rejected by PostgreSQL text and jsonb) and strips invalid UTF-8 byte sequences.
func Clean(s string) string {
	if !strings.ContainsRune(s, '\x00') && utf8.ValidString(s) {
		return s
	}
	s = strings.ReplaceAll(s, "\x00", "")
	return strings.ToValidUTF8(s, "")
}

// TruncateRunes cleans s and caps it to max runes without ever returning invalid UTF-8.
func TruncateRunes(s string, max int) string {
	s = Clean(s)
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

// TruncateBytes cleans s and caps it to maxBytes on a rune boundary.
func TruncateBytes(s string, maxBytes int) string {
	s = Clean(s)
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	s = s[:maxBytes]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// JSONB returns valid JSON safe for PostgreSQL jsonb (no \u0000 escapes or invalid UTF-8).
// Non-JSON input (such as an HTML 502 gateway body) is wrapped in {"raw": "..."}; empty input returns {}.
func JSONB(raw []byte) []byte {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return []byte("{}")
	}
	if clean, ok := cleanJSONBytes(trimmed); ok {
		return clean
	}
	b, _ := json.Marshal(map[string]string{"raw": Clean(string(trimmed))})
	return b
}

// JSONBOrFallback is like JSONB, but falls back to fallbackJSON when input is not valid JSON.
func JSONBOrFallback(raw []byte, fallbackJSON string) []byte {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return []byte(fallbackJSON)
	}
	if clean, ok := cleanJSONBytes(trimmed); ok {
		return clean
	}
	return []byte(fallbackJSON)
}

func cleanJSONBytes(raw []byte) ([]byte, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, false
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, false
	}
	b, err := json.Marshal(cleanValue(v))
	if err != nil {
		return nil, false
	}
	return b, true
}

func cleanValue(v any) any {
	switch x := v.(type) {
	case string:
		return Clean(x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = cleanValue(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[Clean(k)] = cleanValue(val)
		}
		return out
	default:
		return v
	}
}
