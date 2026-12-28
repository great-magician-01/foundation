package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/great-magician-01/foundation/internal/ai"
	"github.com/great-magician-01/foundation/internal/cloud"
	"github.com/great-magician-01/foundation/internal/provider"
	webassets "github.com/great-magician-01/foundation/web"
)

func testServer() http.Handler {
	return testServerWithDeps(nil)
}

func testServerWithDeps(mutate func(*Deps)) http.Handler {
	deps := Deps{
		Router:   provider.NewRouter(provider.RouterOptions{}),
		AI:       ai.NewClient("https://example.com", "", "deepseek-chat", time.Second, nil),
		Cloud:    cloud.NewClient("", "", time.Second),
		Location: time.UTC,
		Static:   webassets.Handler(),
	}
	if mutate != nil {
		mutate(&deps)
	}
	return New(deps).Handler()
}

func testRequest(method, target string, body io.Reader) *http.Request {
	req := httptest.NewRequest(method, target, body)
	req.Host = "127.0.0.1:16893"
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	return req
}

func TestHealthAndMethodGuard(t *testing.T) {
	h := testServer()
	req := testRequest(http.MethodGet, "/api/health", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"ok"`) || w.Header().Get("X-Request-Id") == "" {
		t.Fatalf("unexpected health response: code=%d body=%s", w.Code, w.Body.String())
	}
	if w.Header().Get("Content-Security-Policy") == "" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing security headers")
	}
	for _, method := range []string{http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions} {
		req = testRequest(method, "/api/health", strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "text/plain")
		w = httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s /api/health status = %d, want 405", method, w.Code)
		}
		if !strings.Contains(w.Body.String(), "method_not_allowed") {
			t.Fatalf("%s error body missing code: %s", method, w.Body.String())
		}
	}
	req = testRequest(http.MethodPost, "/api/health", strings.NewReader(`{}`))
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/health status = %d, want 405", w.Code)
	}
	req = testRequest(http.MethodGet, "/api/does-not-exist", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("unknown API status = %d, want 404", w.Code)
	}
	var env apiErrorEnvelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil || env.Error.Code != "not_found" {
		t.Fatalf("unexpected 404 body: %s", w.Body.String())
	}
}

func TestSPAFallbackAndStaticAssets(t *testing.T) {
	h := testServer()
	req := testRequest(http.MethodGet, "/runs/abc", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `<div id="root">`) {
		t.Fatalf("SPA fallback failed: code=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Header().Get("Cache-Control"), "no-cache") {
		t.Fatalf("index.html should not be cached long-term: %q", w.Header().Get("Cache-Control"))
	}
	req = testRequest(http.MethodGet, "/assets/missing-file.js", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing asset status = %d, want 404", w.Code)
	}
	req = testRequest(http.MethodPost, "/runs/abc", strings.NewReader(`{}`))
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST static path status = %d, want 405", w.Code)
	}
	req = testRequest(http.MethodGet, "/favicon.svg", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "<svg") {
		t.Fatalf("favicon failed: code=%d body=%s", w.Code, w.Body.String())
	}
}

func TestHostGuard(t *testing.T) {
	h := testServer()

	for _, tc := range []struct {
		host string
		want int
	}{
		{"evil.example", http.StatusForbidden},
		{"evil.example:16893", http.StatusForbidden},
		{"8.8.8.8:16893", http.StatusForbidden},
		{"localhost:16893", http.StatusOK},
		{"nas.localhost:5173", http.StatusOK},
		{"[::1]:16893", http.StatusOK},
		{"192.168.1.20:16893", http.StatusOK},
		{"10.0.0.5:16893", http.StatusOK},
		{"172.16.0.2:16893", http.StatusOK},
		{"169.254.10.1:16893", http.StatusOK},
		{"mynas.local:16893", http.StatusOK},
		{"nas.lan", http.StatusOK},
		{"box.internal:16893", http.StatusOK},
		{"router.home.arpa", http.StatusOK},
	} {
		req := testRequest(http.MethodGet, "/api/health", nil)
		req.Host = tc.host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Fatalf("Host %q status = %d, want %d (body=%s)", tc.host, w.Code, tc.want, w.Body.String())
		}
		if tc.want == http.StatusForbidden && !strings.Contains(w.Body.String(), "forbidden_host") {
			t.Fatalf("Host %q expected forbidden_host body, got %s", tc.host, w.Body.String())
		}
	}

	// Static path with disallowed host also returns 403.
	req := testRequest(http.MethodGet, "/runs/abc", nil)
	req.Host = "evil.example"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("static evil host status = %d, want 403", w.Code)
	}

	// Explicitly configured custom domains are allowed (with or without port).
	custom := testServerWithDeps(func(d *Deps) {
		d.AllowedHosts = []string{"news.mycorp.com"}
	})
	for _, host := range []string{"news.mycorp.com", "NEWS.MYCORP.COM:16893"} {
		req = testRequest(http.MethodGet, "/api/health", nil)
		req.Host = host
		w = httptest.NewRecorder()
		custom.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("AllowedHosts host %q status = %d, want 200", host, w.Code)
		}
	}
}

func TestAPIWriteGuard(t *testing.T) {
	h := testServer()

	// 1) text/plain with valid JSON + cross-site Origin -> 415 (Content-Type checked first).
	req := testRequest(http.MethodPost, "/api/runs/start", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusUnsupportedMediaType || !strings.Contains(w.Body.String(), "unsupported_media_type") {
		t.Fatalf("text/plain cross-site status = %d body=%s, want 415 unsupported_media_type", w.Code, w.Body.String())
	}

	// 2) application/json + cross-site Origin -> 403 forbidden_origin.
	req = testRequest(http.MethodPost, "/api/runs/start", strings.NewReader(`{}`))
	req.Header.Set("Origin", "https://evil.example")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "forbidden_origin") {
		t.Fatalf("cross-origin JSON status = %d body=%s, want 403 forbidden_origin", w.Code, w.Body.String())
	}

	// 3) application/json + Sec-Fetch-Site: cross-site (no Origin) -> 403 forbidden_origin.
	req = testRequest(http.MethodPost, "/api/runs/start", strings.NewReader(`{}`))
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "forbidden_origin") {
		t.Fatalf("Sec-Fetch-Site cross-site status = %d body=%s, want 403", w.Code, w.Body.String())
	}

	// 4) Guard chain lets private IP + same-origin Origin + JSON POST reach handler.
	s := New(Deps{Location: time.UTC})
	guarded := s.hostGuardMiddleware(s.apiMethodGuard(s.apiWriteGuard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"reached": true})
	}))))
	req = testRequest(http.MethodPost, "/api/runs/start", strings.NewReader(`{}`))
	req.Host = "192.168.1.20:16893"
	req.Header.Set("Origin", "http://192.168.1.20:16893")
	w = httptest.NewRecorder()
	guarded.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"reached":true`) {
		t.Fatalf("same-origin private POST status = %d body=%s, want 200 reached", w.Code, w.Body.String())
	}

	// 5) Same-origin via Sec-Fetch-Site with different Origin port (e.g. dev proxy) is allowed.
	req = testRequest(http.MethodPost, "/api/runs/start", strings.NewReader(`{}`))
	req.Host = "127.0.0.1:16893"
	req.Header.Set("Origin", "http://127.0.0.1:5173")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	w = httptest.NewRecorder()
	guarded.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("same-origin Sec-Fetch-Site POST status = %d, want 200", w.Code)
	}

	// 6) Non-browser curl POST without Origin or Sec-Fetch-Site passes with JSON Content-Type.
	req = testRequest(http.MethodPost, "/api/runs/start", strings.NewReader(`{}`))
	w = httptest.NewRecorder()
	guarded.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("curl-style JSON POST status = %d, want 200", w.Code)
	}

	// 7) GET is not subject to Content-Type requirement.
	req = testRequest(http.MethodGet, "/api/health", nil)
	req.Header.Set("Content-Type", "text/plain")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET with text/plain Content-Type status = %d, want 200", w.Code)
	}
}
