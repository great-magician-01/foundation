package cloud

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
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/great-magician-01/foundation/internal/model"
	"github.com/great-magician-01/foundation/internal/textclean"
)

type Client struct {
	mu      sync.RWMutex
	baseURL string
	token   string
	http    *http.Client
}

type Error struct {
	StatusCode int
	Code       string
	Message    string
	RetryAfter time.Duration
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	return fmt.Sprintf("front-line api error (HTTP %d, %s): %s", e.StatusCode, e.Code, e.Message)
}

func (e *Error) Permanent() bool {
	if e == nil {
		return false
	}
	return e.StatusCode >= 400 && e.StatusCode < 500 && e.StatusCode != http.StatusRequestTimeout && e.StatusCode != http.StatusTooManyRequests
}

func NewClient(baseURL, token string, timeout time.Duration) *Client {
	c := &Client{http: &http.Client{Timeout: timeout}}
	c.Configure(baseURL, token)
	return c
}

// Configure updates the Front-line base URL and internal token at runtime.
func (c *Client) Configure(baseURL, token string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	c.token = strings.TrimSpace(token)
	c.mu.Unlock()
}

func (c *Client) snapshot() (baseURL, token string) {
	if c == nil {
		return "", ""
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.baseURL, c.token
}

func (c *Client) Enabled() bool {
	baseURL, token := c.snapshot()
	return baseURL != "" && token != ""
}

func (c *Client) post(ctx context.Context, path string, payload any, out any) error {
	baseURL, token := c.snapshot()
	if baseURL == "" || token == "" {
		return errors.New("front-line cloud client is not configured")
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Request-Id", uuid.NewString())
	req.Header.Set("User-Agent", "foundation-news/1.0")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("cloud request %s: %w", path, err)
	}
	defer resp.Body.Close()
	respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if readErr != nil {
		return fmt.Errorf("read cloud response: %w", readErr)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		apiErr := &Error{StatusCode: resp.StatusCode, Code: "cloud_error", Message: strings.TrimSpace(string(respBody))}
		var envelope struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(respBody, &envelope) == nil {
			if envelope.Error.Code != "" {
				apiErr.Code = envelope.Error.Code
			}
			if envelope.Error.Message != "" {
				apiErr.Message = envelope.Error.Message
			}
		}
		apiErr.Message = textclean.TruncateBytes(apiErr.Message, 600)
		apiErr.RetryAfter = parseRetryAfter(resp.Header.Get("Retry-After"))
		return apiErr
	}
	if out != nil && len(bytes.TrimSpace(respBody)) > 0 {
		if err := json.Unmarshal(respBody, out); err != nil {
			return fmt.Errorf("decode cloud response: %w", err)
		}
	}
	return nil
}

func (c *Client) PullFollowRuns(ctx context.Context, editionDate string, limit int) ([]model.FollowTask, error) {
	var parsed struct {
		Runs  []model.FollowTask `json:"runs"`
		Items []model.FollowTask `json:"items"`
	}
	payload := map[string]any{"edition_date": editionDate, "limit": limit}
	if err := c.post(ctx, "/api/internal/v1/follow-runs/pull", payload, &parsed); err != nil {
		return nil, err
	}
	if len(parsed.Runs) > 0 {
		return parsed.Runs, nil
	}
	return parsed.Items, nil
}

func (c *Client) UploadEdition(ctx context.Context, payload model.EditionPayload) error {
	return c.post(ctx, "/api/internal/v1/editions/upload", payload, nil)
}

func (c *Client) PublishEdition(ctx context.Context, payload model.EditionPublishPayload) error {
	body := struct {
		EditionDate  string `json:"edition_date"`
		GenerationID string `json:"generation_id"`
	}{EditionDate: payload.EditionDate, GenerationID: payload.GenerationID}
	return c.post(ctx, "/api/internal/v1/editions/publish", body, nil)
}

func (c *Client) AckFollowResult(ctx context.Context, result model.FollowResult) error {
	return c.post(ctx, "/api/internal/v1/follow-runs/ack", result, nil)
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
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}

func IsPermanent(err error) bool {
	var apiErr *Error
	if errors.As(err, &apiErr) {
		return apiErr.Permanent()
	}
	return false
}
