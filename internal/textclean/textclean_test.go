package textclean

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCleanAndTruncate(t *testing.T) {
	bad := strings.Repeat("a", 9) + "中" // byte 10 cuts mid-rune after slicing
	cut := bad[:10]
	if utf8.ValidString(cut) {
		t.Fatal("precondition: expected invalid UTF-8 slice")
	}
	cleaned := Clean(cut + "\x00")
	if !utf8.ValidString(cleaned) || strings.ContainsRune(cleaned, '\x00') {
		t.Fatalf("Clean returned unsafe string: %q", cleaned)
	}
	long := strings.Repeat("汉", 500)
	b := TruncateBytes(long, 1000)
	if len(b) > 1000 || !utf8.ValidString(b) {
		t.Fatalf("TruncateBytes invalid len=%d", len(b))
	}
	if got := TruncateRunes(cut, 100); !utf8.ValidString(got) || strings.ContainsRune(got, '\x00') {
		t.Fatalf("TruncateRunes must clean even when rune count under limit: %q", got)
	}
}

func TestJSONBSanitizesNULAndWrapsNonJSON(t *testing.T) {
	raw := []byte(`{"content":"a\u0000b","big":9007199254740993}`)
	out := JSONB(raw)
	if !json.Valid(out) || strings.Contains(string(out), `\u0000`) || strings.Contains(string(out), `\u0000`) {
		t.Fatalf("JSONB not clean: %s", out)
	}
	var decoded map[string]any
	if err := json.Unmarshal(out, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["content"] != "ab" {
		t.Fatalf("expected NUL stripped, got %q", decoded["content"])
	}
	if !strings.Contains(string(out), "9007199254740993") {
		t.Fatalf("expected json.Number precision preserved: %s", out)
	}
	htmlOut := JSONB([]byte(`<html>502 Bad Gateway</html>`))
	if !json.Valid(htmlOut) || !strings.Contains(string(htmlOut), "502 Bad Gateway") {
		t.Fatalf("non-JSON should be wrapped: %s", htmlOut)
	}
	if got := JSONBOrFallback([]byte("not json"), "[]"); string(got) != "[]" {
		t.Fatalf("fallback = %s", got)
	}
}
