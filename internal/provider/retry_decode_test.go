package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/great-magician-01/foundation/internal/model"
)

func TestRetryDoCapsRetryAfterAtMaxDelay(t *testing.T) {
	policy := RetryPolicy{MaxAttempts: 3, BaseDelay: time.Millisecond, MaxDelay: 5 * time.Millisecond}
	attempts := 0
	start := time.Now()
	err := retryDo(context.Background(), policy, func() error {
		attempts++
		if attempts < 3 {
			return &APIError{HTTPStatus: http.StatusTooManyRequests, Code: "rate_limited", Message: "slow down", RetryAfter: 30 * time.Second, Retryable: true}
		}
		return nil
	})
	if err != nil || attempts != 3 {
		t.Fatalf("err=%v attempts=%d, want nil/3", err, attempts)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("retryDo took %v, Retry-After was not clamped to MaxDelay", elapsed)
	}

	attempts = 0
	err = retryDo(context.Background(), policy, func() error {
		attempts++
		return &APIError{HTTPStatus: http.StatusTooManyRequests, Code: "rate_limited", Message: "slow down", RetryAfter: 30 * time.Second, Retryable: true}
	})
	if err == nil || attempts != 3 {
		t.Fatalf("exhaustion: err=%v attempts=%d, want error/3", err, attempts)
	}
}

func TestRouterRetryAfterThirtyStillRetriesToSuccess(t *testing.T) {
	b := newTestBackend(t)
	b.tavilySearchHandler = func(w http.ResponseWriter, r *http.Request, call int) {
		if call <= 2 {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"detail":{"error":"rate limited"}}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{{"title": "recovered", "url": "https://example.com/ok"}}})
	}
	r := NewRouter(RouterOptions{
		TavilyAPIKey: "tavily-key", TavilyBaseURL: b.server.URL,
		DeepSeekAPIKey: "deepseek-key", DeepSeekBaseURL: b.server.URL,
		Timeout: 2 * time.Second,
		Retry:   RetryPolicy{MaxAttempts: 3, BaseDelay: time.Millisecond, MaxDelay: 5 * time.Millisecond},
	})
	resp, err := r.Search(context.Background(), SearchRequest{RunID: "run-ra30", Query: "q", MaxResults: 5})
	if err != nil || resp.Provider != "tavily" || resp.Results[0].Title != "recovered" {
		t.Fatalf("Search: provider=%s resp=%+v err=%v", resp.Provider, resp, err)
	}
	ts, ds, _ := b.counts()
	if ts != 3 || ds != 0 {
		t.Fatalf("counts tavily=%d deepseek=%d, want 3/0", ts, ds)
	}
}

func TestRouterPlain429FallbackDoesNotDisableTavily(t *testing.T) {
	b := newTestBackend(t)
	b.tavilySearchHandler = func(w http.ResponseWriter, r *http.Request, call int) {
		if call <= 2 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"detail":{"error":"rate limited"}}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{{"title": "Tavily recovered", "url": "https://example.com/recovered"}}})
	}
	b.tavilyExtractHandler = func(w http.ResponseWriter, r *http.Request, call int) {
		if call <= 2 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"detail":{"error":"rate limited"}}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{{"url": "https://example.com/a", "raw_content": "tavily full"}}})
	}
	r := b.router(&fakeRecorder{}, &fakeUsageSink{})
	ctx := context.Background()

	// First query exhausts bounded 429 retries and falls back to DeepSeek.
	resp1, err := r.Search(ctx, SearchRequest{RunID: "run-plain-429", Query: "q1", MaxResults: 5})
	if err != nil || resp1.Provider != "deepseek" {
		t.Fatalf("first search: provider=%s err=%v, want deepseek fallback", resp1.Provider, err)
	}
	// Second independent query in the same run must still try Tavily first.
	resp2, err := r.Search(ctx, SearchRequest{RunID: "run-plain-429", Query: "q2", MaxResults: 5})
	if err != nil || resp2.Provider != "tavily" || resp2.Results[0].Title != "Tavily recovered" {
		t.Fatalf("second search: provider=%s resp=%+v err=%v, want tavily", resp2.Provider, resp2, err)
	}
	ts, ds, _ := b.counts()
	if ts != 3 || ds != 1 {
		t.Fatalf("search counts tavily=%d deepseek=%d, want 3/1", ts, ds)
	}
	if disabled, reason := r.tavilyState("run-plain-429"); disabled {
		t.Fatalf("tavily was disabled for run after plain 429: %s", reason)
	}

	f1, err := r.Fetch(ctx, FetchRequest{RunID: "run-plain-429-fetch", URL: "https://example.com/a"})
	if err != nil || f1.Provider != "deepseek" {
		t.Fatalf("first fetch: provider=%s err=%v, want deepseek", f1.Provider, err)
	}
	f2, err := r.Fetch(ctx, FetchRequest{RunID: "run-plain-429-fetch", URL: "https://example.com/a"})
	if err != nil || f2.Provider != "tavily" {
		t.Fatalf("second fetch: provider=%s err=%v, want tavily", f2.Provider, err)
	}
	if disabled, _ := r.tavilyState("run-plain-429-fetch"); disabled {
		t.Fatalf("tavily disabled for run after plain 429 on fetch")
	}
}

func TestRouterQuota429StillDisablesTavily(t *testing.T) {
	b := newTestBackend(t)
	b.tavilySearchHandler = func(w http.ResponseWriter, r *http.Request, call int) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"monthly quota exhausted"}`))
	}
	r := b.router(&fakeRecorder{}, &fakeUsageSink{})
	for i := 0; i < 2; i++ {
		resp, err := r.Search(context.Background(), SearchRequest{RunID: "run-quota-429", Query: "q", MaxResults: 5})
		if err != nil || resp.Provider != "deepseek" {
			t.Fatalf("search #%d: provider=%s err=%v", i, resp.Provider, err)
		}
	}
	ts, ds, _ := b.counts()
	if ts != 2 || ds != 2 {
		t.Fatalf("counts tavily=%d deepseek=%d, want 2/2 (quota 429 must disable Tavily)", ts, ds)
	}
}

func TestShouldDisableTavily(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"plain 429", &APIError{HTTPStatus: 429, Code: "rate_limited", Retryable: true}, false},
		{"quota 429", &APIError{HTTPStatus: 429, Code: "rate_limited", Quota: true, Retryable: true}, true},
		{"http 200 decode_error", &APIError{HTTPStatus: 200, Code: "decode_error", Retryable: true}, false},
		{"502 unavailable", &APIError{HTTPStatus: 502, Code: "provider_unavailable", Retryable: true}, true},
		{"url specific 404", &APIError{HTTPStatus: 404, Code: "content_unavailable"}, false},
		{"401 auth", &APIError{HTTPStatus: 401, Code: "authentication_error"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldDisableTavily(tc.err); got != tc.want {
				t.Fatalf("shouldDisableTavily(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestTavilyDecodeErrorRetriesFallsBackAndRecordsAudit(t *testing.T) {
	b := newTestBackend(t)
	badBody := `{"results":[{"title":"truncated"`
	b.tavilySearchHandler = func(w http.ResponseWriter, r *http.Request, call int) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(badBody))
	}
	rec := &fakeRecorder{}
	r := b.router(rec, &fakeUsageSink{})

	resp, err := r.Search(context.Background(), SearchRequest{RunID: "run-decode-fallback", Query: "q", MaxResults: 5})
	if err != nil || resp.Provider != "deepseek" {
		t.Fatalf("Search: provider=%s err=%v, want deepseek fallback", resp.Provider, err)
	}
	ts, ds, _ := b.counts()
	if ts != 2 || ds != 1 {
		t.Fatalf("counts tavily=%d deepseek=%d, want 2/1 (tavily retried then fallback)", ts, ds)
	}
	if disabled, _ := r.tavilyState("run-decode-fallback"); disabled {
		t.Fatalf("tavily disabled for run after HTTP 200 decode_error")
	}

	rec.mu.Lock()
	calls := append([]model.ProviderCall(nil), rec.calls...)
	rec.mu.Unlock()
	var tavilyFails, dsOK int
	for _, c := range calls {
		if c.Provider == "tavily" {
			tavilyFails++
			if c.Success || c.HTTPStatus != http.StatusOK || c.ErrorCode != "decode_error" || c.ErrorMessage == "" || string(c.ResponsePayload) != badBody {
				t.Fatalf("unexpected tavily failure audit: %+v", c)
			}
		}
		if c.Provider == "deepseek" && c.Success {
			dsOK++
		}
	}
	if tavilyFails != 2 || dsOK != 1 {
		t.Fatalf("audit records tavilyFails=%d dsOK=%d, want 2/1", tavilyFails, dsOK)
	}

	// Extract path: also retries, falls back, records each failure, and does not disable the run.
	b.tavilyExtractHandler = func(w http.ResponseWriter, r *http.Request, call int) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<html>not json</html>"))
	}
	rec2 := &fakeRecorder{}
	r2 := b.router(rec2, &fakeUsageSink{})
	f, err := r2.Fetch(context.Background(), FetchRequest{RunID: "run-extract-decode", URL: "https://example.com/a"})
	if err != nil || f.Provider != "deepseek" {
		t.Fatalf("Fetch: provider=%s err=%v, want deepseek fallback", f.Provider, err)
	}
	b.mu.Lock()
	te, df := b.tavilyExtract, b.deepseekFetch
	b.mu.Unlock()
	if te != 2 || df != 1 {
		t.Fatalf("extract counts tavily=%d deepseekFetch=%d, want 2/1", te, df)
	}
	if disabled, _ := r2.tavilyState("run-extract-decode"); disabled {
		t.Fatalf("tavily disabled for run after extract decode_error")
	}
	rec2.mu.Lock()
	defer rec2.mu.Unlock()
	tavilyExtractFails := 0
	for _, c := range rec2.calls {
		if c.Provider == "tavily" && c.Operation == "extract" {
			tavilyExtractFails++
			if c.Success || c.HTTPStatus != 200 || c.ErrorCode != "decode_error" || string(c.ResponsePayload) != "<html>not json</html>" {
				t.Fatalf("unexpected extract failure audit: %+v", c)
			}
		}
	}
	if tavilyExtractFails != 2 {
		t.Fatalf("tavily extract failure records = %d, want 2", tavilyExtractFails)
	}
}

func TestClientsRecordEveryFailureAndSuccessBranchOnce(t *testing.T) {
	longMultiByte := strings.Repeat("a", 499) + "中文"
	non2xxBody, _ := json.Marshal(map[string]any{"message": longMultiByte})

	cases := []struct {
		name   string
		okBody string
		invoke func(ctx context.Context, baseURL string, rec *fakeRecorder) error
	}{
		{
			name:   "tavily search",
			okBody: `{"results":[{"title":"t","url":"https://example.com","content":"c"}]}`,
			invoke: func(ctx context.Context, baseURL string, rec *fakeRecorder) error {
				_, err := NewTavilyClient(baseURL, "k", 2*time.Second, rec).Search(ctx, SearchRequest{RunID: "r", Query: "q", MaxResults: 3})
				return err
			},
		},
		{
			name:   "tavily usage",
			okBody: `{"key":{"usage":1,"limit":10}}`,
			invoke: func(ctx context.Context, baseURL string, rec *fakeRecorder) error {
				_, err := NewTavilyClient(baseURL, "k", 2*time.Second, rec).Usage(ctx, "r")
				return err
			},
		},
		{
			name:   "tavily extract",
			okBody: `{"results":[{"url":"https://example.com","raw_content":"full"}]}`,
			invoke: func(ctx context.Context, baseURL string, rec *fakeRecorder) error {
				_, err := NewTavilyClient(baseURL, "k", 2*time.Second, rec).Extract(ctx, FetchRequest{RunID: "r", URL: "https://example.com"})
				return err
			},
		},
		{
			name:   "deepseek search",
			okBody: `{"type":"text","results":[{"title":"t","url":"https://example.com","snippet":"s"}]}`,
			invoke: func(ctx context.Context, baseURL string, rec *fakeRecorder) error {
				_, err := NewDeepSeekSearchClient(baseURL, "k", 2*time.Second, rec).Search(ctx, SearchRequest{RunID: "r", Query: "q", MaxResults: 3})
				return err
			},
		},
		{
			name:   "deepseek fetch",
			okBody: `{"title":"t","content":"body"}`,
			invoke: func(ctx context.Context, baseURL string, rec *fakeRecorder) error {
				_, err := NewDeepSeekSearchClient(baseURL, "k", 2*time.Second, rec).Fetch(ctx, FetchRequest{RunID: "r", URL: "https://example.com"})
				return err
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// 1) HTTP 200 malformed JSON -> decode_error, Retryable, 1 failed record with body.
			badBody := `{"broken": `
			srvBad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(badBody))
			}))
			defer srvBad.Close()
			rec := &fakeRecorder{}
			err := tc.invoke(context.Background(), srvBad.URL, rec)
			apiErr, ok := AsAPIError(err)
			if !ok || apiErr.Code != "decode_error" || !apiErr.Retryable || apiErr.HTTPStatus != 200 || !FallbackEligible(err) || !utf8.ValidString(apiErr.Error()) {
				t.Fatalf("decode_error apiErr=%+v ok=%v fallback=%v", apiErr, ok, FallbackEligible(err))
			}
			if rec.count() != 1 {
				t.Fatalf("decode_error recorded %d calls, want 1", rec.count())
			}
			c := rec.calls[0]
			if c.Success || c.HTTPStatus != 200 || c.ErrorCode != "decode_error" || string(c.ResponsePayload) != badBody || !utf8.ValidString(c.ErrorMessage) {
				t.Fatalf("bad decode_error record: %+v", c)
			}

			// 2) Non-2xx with multi-byte boundary message -> 1 failed record, valid UTF-8.
			srv500 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write(non2xxBody)
			}))
			defer srv500.Close()
			rec = &fakeRecorder{}
			err = tc.invoke(context.Background(), srv500.URL, rec)
			if err == nil || !utf8.ValidString(err.Error()) {
				t.Fatalf("non-2xx err must be valid UTF-8: %v", err)
			}
			if rec.count() != 1 || rec.calls[0].Success || rec.calls[0].HTTPStatus != 400 || !utf8.ValidString(rec.calls[0].ErrorMessage) {
				t.Fatalf("non-2xx record mismatch: count=%d calls=%+v", rec.count(), rec.calls)
			}

			// 3) Network error (connection refused) -> 1 failed record with HTTPStatus 0.
			rec = &fakeRecorder{}
			err = tc.invoke(context.Background(), "http://127.0.0.1:1", rec)
			if err == nil || !utf8.ValidString(err.Error()) {
				t.Fatalf("expected network error, got %v", err)
			}
			if rec.count() != 1 || rec.calls[0].Success || rec.calls[0].HTTPStatus != 0 || rec.calls[0].ErrorCode == "" {
				t.Fatalf("network record mismatch: count=%d calls=%+v", rec.count(), rec.calls)
			}

			// 4) Success -> exactly 1 successful record.
			srvOK := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(tc.okBody))
			}))
			defer srvOK.Close()
			rec = &fakeRecorder{}
			if err := tc.invoke(context.Background(), srvOK.URL, rec); err != nil {
				t.Fatalf("success branch err: %v", err)
			}
			if rec.count() != 1 || !rec.calls[0].Success {
				t.Fatalf("success record mismatch: count=%d calls=%+v", rec.count(), rec.calls)
			}
		})
	}
}

func TestErrorMessagesValidUTF8AtByteBoundary(t *testing.T) {
	msg := strings.Repeat("a", 499) + "中文"
	body, _ := json.Marshal(map[string]any{"message": msg})
	apiErr := parseAPIError("tavily", "search", httpResult{Status: 400, Body: body})
	if !utf8.ValidString(apiErr.Message) || !utf8.ValidString(apiErr.Error()) || len(apiErr.Message) > 500 {
		t.Fatalf("parseAPIError produced invalid UTF-8 or oversized message: %q", apiErr.Message)
	}

	nulMsg := strings.Repeat("中", 180) + "\x00" + strings.Repeat("b", 60)
	body2, _ := json.Marshal(map[string]any{"message": nulMsg})
	apiErr2 := parseAPIError("deepseek", "fetch", httpResult{Status: 500, Body: body2})
	if !utf8.ValidString(apiErr2.Error()) || strings.ContainsRune(apiErr2.Message, '\x00') {
		t.Fatalf("parseAPIError NUL cleaning failed: %q", apiErr2.Message)
	}

	netErr := networkAPIError("tavily", "search", httpResult{}, errors.New("dial failed \x00 \xff\xfe中文"))
	if !utf8.ValidString(netErr.Message) || !utf8.ValidString(netErr.Error()) || strings.ContainsRune(netErr.Message, '\x00') {
		t.Fatalf("networkAPIError produced invalid message: %q", netErr.Message)
	}
}
