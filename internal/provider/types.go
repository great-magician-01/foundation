package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/great-magician-01/foundation/internal/model"
	"github.com/great-magician-01/foundation/internal/textclean"
)

var (
	ErrNoSearchProvider = errors.New("no search provider configured (set DEEPSEEK_API_KEY and optionally TAVILY_API_KEY)")
	ErrQuotaExhausted   = errors.New("provider quota exhausted")
)

type CallRecorder interface {
	InsertProviderCall(ctx context.Context, call model.ProviderCall) error
}

type APIError struct {
	Provider   string
	Operation  string
	HTTPStatus int
	Code       string
	Message    string
	RetryAfter time.Duration
	Retryable  bool
	Quota      bool
}

func (e *APIError) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.HTTPStatus > 0 {
		return fmt.Sprintf("%s %s failed (HTTP %d, %s): %s", e.Provider, e.Operation, e.HTTPStatus, e.Code, e.Message)
	}
	return fmt.Sprintf("%s %s failed (%s): %s", e.Provider, e.Operation, e.Code, e.Message)
}

func AsAPIError(err error) (*APIError, bool) {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr, true
	}
	return nil, false
}

func FallbackEligible(err error) bool {
	apiErr, ok := AsAPIError(err)
	if !ok {
		return false
	}
	if apiErr.Quota {
		return true
	}
	if apiErr.HTTPStatus == 0 {
		return apiErr.Retryable
	}
	if apiErr.HTTPStatus == 401 || apiErr.HTTPStatus == 403 || apiErr.HTTPStatus == 402 {
		return true
	}
	return apiErr.Retryable || apiErr.HTTPStatus == 408 || apiErr.HTTPStatus == 429 || apiErr.HTTPStatus >= 500
}

type SearchRequest struct {
	RunID          string
	Query          string
	MaxResults     int
	Topic          string   // Tavily: "general" or "news"; empty uses general
	StartDate      string   // YYYY-MM-DD provider-side pre-filter (caller passes a widened date)
	EndDate        string   // YYYY-MM-DD provider-side pre-filter (caller passes a widened date)
	Language       string   // Language hint/boost (e.g. zh, en, ja)
	IncludeDomains []string // Domains to prefer or restrict to
	DomainMode     string   // "prefer" (default) or "restrict"
	ExcludeDomains []string
	Goal           string // DeepSeek ori_question intent hint
}

type SearchResult struct {
	Title       string          `json:"title"`
	URL         string          `json:"url"`
	Snippet     string          `json:"snippet"`
	Summary     string          `json:"summary"`
	Content     string          `json:"content,omitempty"`
	SiteName    string          `json:"site_name"`
	PublishedAt *time.Time      `json:"published_at,omitempty"`
	Score       *float64        `json:"score,omitempty"`
	Authority   *int            `json:"authority,omitempty"`
	Raw         json.RawMessage `json:"-"`
}

type SearchResponse struct {
	Provider string
	Results  []SearchResult
	Raw      json.RawMessage
}

type FetchRequest struct {
	RunID string
	URL   string
	Title string
	Site  string
}

type FetchResponse struct {
	Provider        string
	Title           string
	ContentMarkdown string
	SiteName        string
	PublishedAt     *time.Time
	ContentHash     string
	Raw             json.RawMessage
}

type ProviderStatus struct {
	Name        string `json:"name"`
	Configured  bool   `json:"configured"`
	Role        string `json:"role"`
	BaseURL     string `json:"base_url,omitempty"`
	Model       string `json:"model,omitempty"`
	SummaryOnly bool   `json:"summary_only,omitempty"`
}

func recordCall(ctx context.Context, recorder CallRecorder, call model.ProviderCall) {
	if recorder == nil {
		return
	}
	if call.ID == "" {
		call.ID = newCallID()
	}
	if call.CreatedAt.IsZero() {
		call.CreatedAt = time.Now()
	}
	call.ErrorCode = textclean.Clean(call.ErrorCode)
	call.ErrorMessage = textclean.Clean(call.ErrorMessage)
	_ = recorder.InsertProviderCall(ctx, call)
}
