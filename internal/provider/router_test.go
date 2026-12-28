package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/great-magician-01/foundation/internal/model"
)

type fakeRecorder struct {
	mu    sync.Mutex
	calls []model.ProviderCall
}

func (r *fakeRecorder) InsertProviderCall(_ context.Context, call model.ProviderCall) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, call)
	return nil
}

func (r *fakeRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

type fakeUsageSink struct {
	mu    sync.Mutex
	usage []model.ProviderUsage
}

func (s *fakeUsageSink) UpsertProviderUsage(_ context.Context, u model.ProviderUsage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.usage = append(s.usage, u)
	return nil
}

type testBackend struct {
	server *httptest.Server

	mu             sync.Mutex
	tavilySearch   int
	tavilyExtract  int
	tavilyUsage    int
	deepseekSearch int
	deepseekFetch  int

	tavilySearchHandler  func(w http.ResponseWriter, r *http.Request, call int)
	tavilyExtractHandler func(w http.ResponseWriter, r *http.Request, call int)
	usageUsed            int64
	usageLimit           int64
	deepseekSearchTitle  string
	deepseekFetchContent string
}

func newTestBackend(t *testing.T) *testBackend {
	t.Helper()
	b := &testBackend{usageUsed: 10, usageLimit: 100, deepseekSearchTitle: "DeepSeek result", deepseekFetchContent: "# fetched from deepseek"}
	mux := http.NewServeMux()
	mux.HandleFunc("/usage", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("usage method = %s", r.Method)
		}
		if r.Header.Get("Authorization") != "Bearer tavily-key" {
			t.Errorf("bad tavily auth header")
		}
		b.mu.Lock()
		b.tavilyUsage++
		used, limit := b.usageUsed, b.usageLimit
		b.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"key":     map[string]any{"usage": used, "limit": limit},
			"account": map[string]any{"current_plan": "Researcher", "plan_usage": used, "plan_limit": limit},
		})
	})
	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tavily-key" {
			t.Errorf("bad tavily auth header")
		}
		b.mu.Lock()
		b.tavilySearch++
		call := b.tavilySearch
		h := b.tavilySearchHandler
		b.mu.Unlock()
		if h != nil {
			h(w, r, call)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{{"title": "Tavily result", "url": "https://example.com/a", "content": "tavily snippet", "score": 0.9, "published_date": "2026-12-26"}}})
	})
	mux.HandleFunc("/extract", func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		b.tavilyExtract++
		call := b.tavilyExtract
		h := b.tavilyExtractHandler
		b.mu.Unlock()
		if h != nil {
			h(w, r, call)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{{"url": "https://example.com/a", "raw_content": "# tavily full text"}}})
	})
	mux.HandleFunc("/v1/tools/search", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer deepseek-key" {
			t.Errorf("bad deepseek auth header")
		}
		b.mu.Lock()
		b.deepseekSearch++
		title := b.deepseekSearchTitle
		b.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"type": "text", "results": []map[string]any{{"title": title, "url": "https://deepseek.example/news", "snippet": "ds snippet", "summary": "ds summary", "site_name": "DS News", "date": "2026-12-26T08:00:00+08:00", "authority": 3, "rerank_score": 2.2}}})
	})
	mux.HandleFunc("/v1/tools/fetch", func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		b.deepseekFetch++
		content := b.deepseekFetchContent
		b.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"title": "Fetched page", "content": content})
	})
	b.server = httptest.NewServer(mux)
	t.Cleanup(b.server.Close)
	return b
}

func (b *testBackend) router(rec *fakeRecorder, sink *fakeUsageSink) *Router {
	return NewRouter(RouterOptions{
		TavilyAPIKey: "tavily-key", TavilyBaseURL: b.server.URL,
		DeepSeekAPIKey: "deepseek-key", DeepSeekBaseURL: b.server.URL,
		Timeout: 2 * time.Second, Recorder: rec, UsageSink: sink,
		Retry: RetryPolicy{MaxAttempts: 2, BaseDelay: time.Millisecond, MaxDelay: 5 * time.Millisecond},
	})
}

func (b *testBackend) counts() (tavilySearch, deepseekSearch, deepseekFetch int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.tavilySearch, b.deepseekSearch, b.deepseekFetch
}

func TestRouterCanBeReconfiguredAtRuntime(t *testing.T) {
	b := newTestBackend(t)
	r := NewRouter(RouterOptions{TavilyBaseURL: b.server.URL, DeepSeekBaseURL: b.server.URL, Timeout: 2 * time.Second, Retry: RetryPolicy{MaxAttempts: 1, BaseDelay: time.Millisecond, MaxDelay: time.Millisecond}})
	if _, err := r.Search(context.Background(), SearchRequest{RunID: "run-none", Query: "q", MaxResults: 1}); !errors.Is(err, ErrNoSearchProvider) {
		t.Fatalf("expected ErrNoSearchProvider, got %v", err)
	}
	r.Configure("tavily-key", "")
	resp, err := r.Search(context.Background(), SearchRequest{RunID: "run-tavily", Query: "q", MaxResults: 1})
	if err != nil || resp.Provider != "tavily" {
		t.Fatalf("after enabling Tavily: provider=%s err=%v", resp.Provider, err)
	}
	r.Configure("", "deepseek-key")
	resp, err = r.Search(context.Background(), SearchRequest{RunID: "run-deepseek", Query: "q", MaxResults: 1})
	if err != nil || resp.Provider != "deepseek" || resp.Results[0].Title != "DeepSeek result" {
		t.Fatalf("after switching to DeepSeek: resp=%+v err=%v", resp, err)
	}
	r.Configure("", "")
	if _, err := r.Search(context.Background(), SearchRequest{RunID: "run-cleared", Query: "q", MaxResults: 1}); !errors.Is(err, ErrNoSearchProvider) {
		t.Fatalf("expected ErrNoSearchProvider after clearing keys, got %v", err)
	}
}

func TestRouterPrefersTavilyWhenQuotaAvailable(t *testing.T) {
	b := newTestBackend(t)
	rec := &fakeRecorder{}
	sink := &fakeUsageSink{}
	r := b.router(rec, sink)
	r.PrepareRun(context.Background(), "run-1")
	resp, err := r.Search(context.Background(), SearchRequest{RunID: "run-1", Query: "AI news", MaxResults: 5})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if resp.Provider != "tavily" || len(resp.Results) != 1 || resp.Results[0].Title != "Tavily result" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if resp.Results[0].PublishedAt == nil || resp.Results[0].Score == nil {
		t.Fatalf("expected parsed date and score: %+v", resp.Results[0])
	}
	if len(sink.usage) != 1 || sink.usage[0].Used != 10 || sink.usage[0].Limit != 100 || sink.usage[0].Remaining != 90 {
		t.Fatalf("unexpected usage: %+v", sink.usage)
	}
	ts, ds, _ := b.counts()
	if ts != 1 || ds != 0 {
		t.Fatalf("counts tavily=%d deepseek=%d", ts, ds)
	}
	for _, call := range rec.calls {
		if strings.Contains(string(call.RequestPayload), "tavily-key") || strings.Contains(string(call.RequestPayload), "Bearer") {
			t.Fatalf("credential leaked into recorded payload: %s", call.RequestPayload)
		}
	}
}

func TestRouterFallsBackWhenQuotaExhausted(t *testing.T) {
	b := newTestBackend(t)
	b.usageUsed, b.usageLimit = 100, 100
	rec := &fakeRecorder{}
	sink := &fakeUsageSink{}
	r := b.router(rec, sink)
	r.PrepareRun(context.Background(), "run-quota")
	resp, err := r.Search(context.Background(), SearchRequest{RunID: "run-quota", Query: "AI news", MaxResults: 5})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if resp.Provider != "deepseek" || len(resp.Results) != 1 || resp.Results[0].Title != "DeepSeek result" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if resp.Results[0].Authority == nil || *resp.Results[0].Authority != 3 || resp.Results[0].SiteName != "DS News" {
		t.Fatalf("deepseek fields missing: %+v", resp.Results[0])
	}
	ts, ds, _ := b.counts()
	if ts != 0 || ds != 1 {
		t.Fatalf("counts tavily=%d deepseek=%d, want 0/1", ts, ds)
	}
	fetch, err := r.Fetch(context.Background(), FetchRequest{RunID: "run-quota", URL: "https://deepseek.example/news"})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if fetch.Provider != "deepseek" || fetch.ContentHash == "" || !strings.Contains(fetch.ContentMarkdown, "deepseek") {
		t.Fatalf("unexpected fetch: %+v", fetch)
	}
}

func TestRouterRetries429ThenSucceeds(t *testing.T) {
	b := newTestBackend(t)
	b.tavilySearchHandler = func(w http.ResponseWriter, r *http.Request, call int) {
		if call == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"detail":{"error":"rate limited"}}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{{"title": "Second try", "url": "https://example.com/b"}}})
	}
	r := b.router(&fakeRecorder{}, &fakeUsageSink{})
	resp, err := r.Search(context.Background(), SearchRequest{RunID: "run-429", Query: "q", MaxResults: 5})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if resp.Provider != "tavily" || resp.Results[0].Title != "Second try" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	ts, ds, _ := b.counts()
	if ts != 2 || ds != 0 {
		t.Fatalf("counts tavily=%d deepseek=%d, want 2/0", ts, ds)
	}
}

func TestRouterFallsBackAfterPersistent5xxAndDisablesTavily(t *testing.T) {
	b := newTestBackend(t)
	b.tavilySearchHandler = func(w http.ResponseWriter, r *http.Request, call int) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"message":"upstream down"}`))
	}
	r := b.router(&fakeRecorder{}, &fakeUsageSink{})
	for i := 0; i < 2; i++ {
		resp, err := r.Search(context.Background(), SearchRequest{RunID: "run-5xx", Query: fmt.Sprintf("q%d", i), MaxResults: 5})
		if err != nil {
			t.Fatalf("Search #%d: %v", i, err)
		}
		if resp.Provider != "deepseek" {
			t.Fatalf("provider = %s, want deepseek", resp.Provider)
		}
	}
	ts, ds, _ := b.counts()
	if ts != 2 || ds != 2 {
		t.Fatalf("counts tavily=%d deepseek=%d, want 2/2 (tavily must stay disabled after first fallback)", ts, ds)
	}
}

func TestRouterDoesNotFallbackOn400(t *testing.T) {
	b := newTestBackend(t)
	b.tavilySearchHandler = func(w http.ResponseWriter, r *http.Request, call int) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"detail":{"error":"bad query"}}`))
	}
	r := b.router(&fakeRecorder{}, &fakeUsageSink{})
	for i := 0; i < 2; i++ {
		_, err := r.Search(context.Background(), SearchRequest{RunID: "run-400", Query: "q", MaxResults: 5})
		if err == nil {
			t.Fatalf("expected error")
		}
		apiErr, ok := AsAPIError(err)
		if !ok || apiErr.HTTPStatus != 400 || FallbackEligible(err) {
			t.Fatalf("unexpected error: %#v", err)
		}
	}
	ts, ds, _ := b.counts()
	if ts != 2 || ds != 0 {
		t.Fatalf("counts tavily=%d deepseek=%d, want 2/0", ts, ds)
	}
}

func TestRouterExtract404FallsBackPerURLWithoutDisablingTavily(t *testing.T) {
	b := newTestBackend(t)
	b.tavilyExtractHandler = func(w http.ResponseWriter, r *http.Request, call int) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"detail":{"error":"page gone"}}`))
	}
	r := b.router(&fakeRecorder{}, &fakeUsageSink{})
	out404, err := r.Fetch(context.Background(), FetchRequest{RunID: "run-fetch-404", URL: "https://example.com/missing"})
	if err != nil || out404.Provider != "deepseek" {
		t.Fatalf("expected successful deepseek per-URL fallback, out=%+v err=%v", out404, err)
	}
	if FallbackEligible(&APIError{HTTPStatus: 404}) {
		t.Fatalf("404 FallbackEligible semantics should remain false")
	}
	_, _, df := b.counts()
	if df != 1 {
		t.Fatalf("deepseek fetch called %d times, want 1 per-URL fallback", df)
	}

	// A subsequent healthy Tavily extraction must still use Tavily (Tavily must not be disabled for the run).
	b.tavilyExtractHandler = func(w http.ResponseWriter, r *http.Request, call int) {
		_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{{"url": "https://example.com/other", "raw_content": "recovered body"}}})
	}
	out, err := r.Fetch(context.Background(), FetchRequest{RunID: "run-fetch-404", URL: "https://example.com/other"})
	if err != nil || out.Provider != "tavily" {
		t.Fatalf("expected tavily still enabled after URL-specific 404, out=%+v err=%v", out, err)
	}
}
