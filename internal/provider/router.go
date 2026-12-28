package provider

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/great-magician-01/foundation/internal/model"
)

type RetryPolicy struct {
	MaxAttempts int
	BaseDelay   time.Duration
	MaxDelay    time.Duration
}

type UsageSink interface {
	UpsertProviderUsage(ctx context.Context, u model.ProviderUsage) error
}

type Router struct {
	recorder  CallRecorder
	usageSink UsageSink
	logger    *slog.Logger
	retry     RetryPolicy

	tavilyBaseURL   string
	deepseekBaseURL string
	timeout         time.Duration
	loc             *time.Location

	mu             sync.Mutex
	tavily         *TavilyClient
	deepseek       *DeepSeekSearchClient
	tavilyDisabled map[string]string
}

type RouterOptions struct {
	TavilyAPIKey    string
	TavilyBaseURL   string
	DeepSeekAPIKey  string
	DeepSeekBaseURL string
	Timeout         time.Duration
	Recorder        CallRecorder
	UsageSink       UsageSink
	Logger          *slog.Logger
	Location        *time.Location
	Retry           RetryPolicy
}

func NewRouter(opts RouterOptions) *Router {
	if opts.Retry.MaxAttempts <= 0 {
		opts.Retry.MaxAttempts = 3
	}
	if opts.Retry.BaseDelay <= 0 {
		opts.Retry.BaseDelay = 800 * time.Millisecond
	}
	if opts.Retry.MaxDelay <= 0 {
		opts.Retry.MaxDelay = 20 * time.Second
	}
	loc := opts.Location
	if loc == nil {
		loc = time.Local
	}
	r := &Router{
		recorder:        opts.Recorder,
		usageSink:       opts.UsageSink,
		logger:          opts.Logger,
		retry:           opts.Retry,
		tavilyBaseURL:   strings.TrimRight(opts.TavilyBaseURL, "/"),
		deepseekBaseURL: strings.TrimRight(opts.DeepSeekBaseURL, "/"),
		timeout:         opts.Timeout,
		loc:             loc,
		tavilyDisabled:  map[string]string{},
	}
	r.Configure(opts.TavilyAPIKey, opts.DeepSeekAPIKey)
	return r
}

// Configure updates provider credentials at runtime. Empty keys disable the matching provider.
func (r *Router) Configure(tavilyAPIKey, deepSeekAPIKey string) {
	tavilyKey := strings.TrimSpace(tavilyAPIKey)
	deepSeekKey := strings.TrimSpace(deepSeekAPIKey)
	r.mu.Lock()
	defer r.mu.Unlock()
	if tavilyKey == "" {
		r.tavily = nil
	} else if r.tavily == nil || r.tavily.http.APIKey != tavilyKey || r.tavily.http.BaseURL != r.tavilyBaseURL {
		r.tavily = NewTavilyClient(r.tavilyBaseURL, tavilyKey, r.timeout, r.recorder)
	}
	if deepSeekKey == "" {
		r.deepseek = nil
	} else if r.deepseek == nil || r.deepseek.http.APIKey != deepSeekKey || r.deepseek.http.BaseURL != r.deepseekBaseURL {
		r.deepseek = NewDeepSeekSearchClient(r.deepseekBaseURL, deepSeekKey, r.timeout, r.recorder)
	}
	if r.tavily != nil {
		r.tavily.SetLocation(r.loc)
	}
	if r.deepseek != nil {
		r.deepseek.SetLocation(r.loc)
	}
}

func (r *Router) clients() (*TavilyClient, *DeepSeekSearchClient) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.tavily, r.deepseek
}

func (r *Router) ProvidersStatus() []ProviderStatus {
	tavily, deepseek := r.clients()
	return []ProviderStatus{
		{Name: "tavily", Configured: tavily != nil, Role: "primary", BaseURL: func() string {
			if tavily != nil {
				return tavily.http.BaseURL
			}
			return ""
		}()},
		{Name: "deepseek", Configured: deepseek != nil, Role: "fallback", BaseURL: func() string {
			if deepseek != nil {
				return deepseek.http.BaseURL
			}
			return ""
		}()},
	}
}

func (r *Router) PrepareRun(ctx context.Context, runID string) {
	r.mu.Lock()
	delete(r.tavilyDisabled, runID)
	r.mu.Unlock()
	tavily, _ := r.clients()
	if tavily == nil {
		return
	}
	u, err := retryValue(ctx, runID, func() (*model.ProviderUsage, error) {
		return tavily.Usage(ctx, runID)
	})
	if err != nil {
		if r.logger != nil {
			r.logger.Warn("tavily usage check failed; will attempt search", "run_id", runID, "error", err.Error())
		}
		return
	}
	if r.usageSink != nil {
		_ = r.usageSink.UpsertProviderUsage(ctx, *u)
	}
	if u.Limit > 0 && u.Remaining <= 0 {
		r.disableTavily(runID, "monthly quota exhausted")
	}
}

func (r *Router) disableTavily(runID, reason string) {
	r.mu.Lock()
	r.tavilyDisabled[runID] = reason
	r.mu.Unlock()
	if r.logger != nil {
		r.logger.Warn("tavily disabled for remaining run", "run_id", runID, "reason", reason)
	}
}

func (r *Router) tavilyState(runID string) (disabled bool, reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	reason, disabled = r.tavilyDisabled[runID]
	return disabled, reason
}

func (r *Router) Search(ctx context.Context, req SearchRequest) (SearchResponse, error) {
	tavily, deepseek := r.clients()
	if tavily == nil && deepseek == nil {
		return SearchResponse{}, ErrNoSearchProvider
	}
	var primaryErr error
	if tavily != nil {
		if disabled, _ := r.tavilyState(req.RunID); !disabled {
			var out SearchResponse
			err := retryDo(ctx, r.retry, func() error {
				var callErr error
				out, callErr = tavily.Search(ctx, req)
				return callErr
			})
			if err == nil {
				return out, nil
			}
			primaryErr = err
			if !FallbackEligible(err) || deepseek == nil {
				return SearchResponse{}, err
			}
			if shouldDisableTavily(err) {
				r.disableTavily(req.RunID, err.Error())
			}
			if r.logger != nil {
				r.logger.Warn("tavily search unavailable; falling back to deepseek", "run_id", req.RunID, "error", err.Error())
			}
		}
	}
	if deepseek == nil {
		if primaryErr != nil {
			return SearchResponse{}, primaryErr
		}
		return SearchResponse{}, ErrNoSearchProvider
	}
	var out SearchResponse
	err := retryDo(ctx, r.retry, func() error {
		var callErr error
		out, callErr = deepseek.Search(ctx, req)
		return callErr
	})
	if err != nil {
		if primaryErr != nil {
			return SearchResponse{}, fmt.Errorf("tavily fallback failed: %w; deepseek fallback failed: %v", primaryErr, err)
		}
		return SearchResponse{}, err
	}
	return out, nil
}

func (r *Router) Fetch(ctx context.Context, req FetchRequest) (FetchResponse, error) {
	tavily, deepseek := r.clients()
	if tavily == nil && deepseek == nil {
		return FetchResponse{}, ErrNoSearchProvider
	}
	var primaryErr error
	if tavily != nil {
		if disabled, _ := r.tavilyState(req.RunID); !disabled {
			var out FetchResponse
			err := retryDo(ctx, r.retry, func() error {
				var callErr error
				out, callErr = tavily.Extract(ctx, req)
				return callErr
			})
			if err == nil {
				return out, nil
			}
			primaryErr = err
			if (!FallbackEligible(err) && !isURLSpecificUnavailable(err)) || deepseek == nil {
				return FetchResponse{}, err
			}
			if shouldDisableTavily(err) {
				r.disableTavily(req.RunID, err.Error())
			}
			if r.logger != nil {
				r.logger.Warn("tavily extract unavailable; falling back to deepseek fetch", "run_id", req.RunID, "error", err.Error())
			}
		}
	}
	if deepseek == nil {
		if primaryErr != nil {
			return FetchResponse{}, primaryErr
		}
		return FetchResponse{}, ErrNoSearchProvider
	}
	var out FetchResponse
	err := retryDo(ctx, r.retry, func() error {
		var callErr error
		out, callErr = deepseek.Fetch(ctx, req)
		return callErr
	})
	if err != nil {
		if primaryErr != nil {
			return FetchResponse{}, fmt.Errorf("tavily extract failed: %w; deepseek fetch failed: %v", primaryErr, err)
		}
		return FetchResponse{}, err
	}
	return out, nil
}

func retryDo(ctx context.Context, policy RetryPolicy, fn func() error) error {
	var lastErr error
	for attempt := 1; attempt <= policy.MaxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		lastErr = fn()
		if lastErr == nil {
			return nil
		}
		apiErr, ok := AsAPIError(lastErr)
		if !ok || !apiErr.Retryable || apiErr.HTTPStatus == 400 || apiErr.HTTPStatus == 401 || apiErr.HTTPStatus == 402 || apiErr.HTTPStatus == 403 || apiErr.HTTPStatus == 404 || apiErr.HTTPStatus == 422 {
			return lastErr
		}
		if !apiErr.Retryable {
			return lastErr
		}
		if attempt == policy.MaxAttempts {
			break
		}
		delay := apiErr.RetryAfter
		if delay <= 0 {
			delay = policy.BaseDelay * time.Duration(1<<(attempt-1))
		}
		if delay > policy.MaxDelay {
			delay = policy.MaxDelay
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return lastErr
}

func retryValue[T any](ctx context.Context, runID string, fn func() (T, error)) (T, error) {
	var zero T
	var value T
	err := retryDo(ctx, RetryPolicy{MaxAttempts: 2, BaseDelay: 300 * time.Millisecond, MaxDelay: 2 * time.Second}, func() error {
		var callErr error
		value, callErr = fn()
		return callErr
	})
	if err != nil {
		return zero, err
	}
	return value, nil
}

func shouldDisableTavily(err error) bool {
	if err == nil || isURLSpecificUnavailable(err) {
		return false
	}
	if apiErr, ok := AsAPIError(err); ok {
		// Per-request throttling (non-quota 429) and isolated malformed 200
		// responses only affect the current query; keep Tavily for later queries.
		if apiErr.HTTPStatus == http.StatusTooManyRequests && !apiErr.Quota {
			return false
		}
		if apiErr.HTTPStatus == http.StatusOK && apiErr.Code == "decode_error" {
			return false
		}
	}
	return true
}

func isURLSpecificUnavailable(err error) bool {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.HTTPStatus == 404
	}
	return false
}

func newHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout}
}
