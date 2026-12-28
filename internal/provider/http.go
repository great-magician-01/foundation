package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/great-magician-01/foundation/internal/textclean"
)

const maxResponseBytes = 12 << 20

func newCallID() string { return uuid.NewString() }

type HTTPClient struct {
	BaseURL  string
	APIKey   string
	Client   *http.Client
	Provider string
}

type httpResult struct {
	Status       int
	Body         []byte
	RetryAfter   time.Duration
	Latency      time.Duration
	NetworkError bool
}

func (c HTTPClient) do(ctx context.Context, method, path string, payload any) (httpResult, error) {
	start := time.Now()
	var bodyReader io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return httpResult{}, err
		}
		bodyReader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.BaseURL, "/")+path, bodyReader)
	if err != nil {
		return httpResult{}, err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "foundation-news/1.0")
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	client := c.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return httpResult{Latency: time.Since(start), NetworkError: true}, err
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	res := httpResult{Status: resp.StatusCode, Latency: time.Since(start)}
	if readErr != nil {
		res.NetworkError = true
		return res, readErr
	}
	if len(body) > maxResponseBytes {
		return res, fmt.Errorf("response exceeds %d bytes", maxResponseBytes)
	}
	res.Body = body
	res.RetryAfter = parseRetryAfter(resp.Header.Get("Retry-After"))
	return res, nil
}

func parseRetryAfter(value string) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if secs, err := strconv.Atoi(value); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(value); err == nil {
		d := time.Until(t)
		if d > 0 {
			return d
		}
	}
	return 0
}

func networkAPIError(provider, operation string, res httpResult, err error) *APIError {
	msg := err.Error()
	code := "network_error"
	if errors.Is(err, context.DeadlineExceeded) || strings.Contains(strings.ToLower(msg), "timeout") {
		code = "timeout"
	}
	if errors.Is(err, context.Canceled) {
		code = "canceled"
	}
	return &APIError{Provider: provider, Operation: operation, Code: code, Message: textclean.TruncateBytes(msg, 500), Retryable: code != "canceled"}
}

func parseAPIError(provider, operation string, res httpResult) *APIError {
	apiErr := &APIError{Provider: provider, Operation: operation, HTTPStatus: res.Status, RetryAfter: res.RetryAfter}
	var envelope struct {
		Error   any    `json:"error"`
		Detail  any    `json:"detail"`
		Message string `json:"message"`
		Code    string `json:"code"`
	}
	_ = json.Unmarshal(res.Body, &envelope)
	apiErr.Code = envelope.Code
	apiErr.Message = firstNonEmpty(envelope.Message, stringifyAny(envelope.Error), stringifyAny(envelope.Detail), strings.TrimSpace(string(res.Body)))
	apiErr.Code = textclean.Clean(apiErr.Code)
	apiErr.Message = textclean.TruncateBytes(apiErr.Message, 500)
	switch res.Status {
	case 401, 403:
		apiErr.Code = firstNonEmpty(apiErr.Code, "authentication_error")
	case 402:
		apiErr.Code = firstNonEmpty(apiErr.Code, "quota_exhausted")
		apiErr.Quota = true
	case 408:
		apiErr.Code = firstNonEmpty(apiErr.Code, "request_timeout")
		apiErr.Retryable = true
	case 429:
		apiErr.Code = firstNonEmpty(apiErr.Code, "rate_limited")
		apiErr.Retryable = true
		if looksLikeQuota(apiErr.Message) {
			apiErr.Quota = true
		}
	default:
		if res.Status >= 500 {
			apiErr.Code = firstNonEmpty(apiErr.Code, "provider_unavailable")
			apiErr.Retryable = true
		} else if apiErr.Code == "" {
			apiErr.Code = "invalid_request"
		}
	}
	return apiErr
}

func looksLikeQuota(message string) bool {
	m := strings.ToLower(message)
	if strings.Contains(m, "rate limit") || strings.Contains(m, "too many requests") {
		return false
	}
	return strings.Contains(m, "credit") || strings.Contains(m, "quota") || strings.Contains(m, "usage limit") || strings.Contains(m, "monthly limit") || strings.Contains(m, "plan limit") || strings.Contains(m, "billing")
}

func stringifyAny(v any) string {
	if v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	case map[string]any:
		for _, k := range []string{"message", "error", "detail"} {
			if inner, ok := x[k]; ok {
				if s := stringifyAny(inner); s != "" {
					return s
				}
			}
		}
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
