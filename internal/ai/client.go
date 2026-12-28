package ai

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
	"github.com/great-magician-01/foundation/internal/provider"
	"github.com/great-magician-01/foundation/internal/textclean"
)

type Client struct {
	baseURL  string
	model    string
	http     *http.Client
	recorder provider.CallRecorder

	mu     sync.RWMutex
	apiKey string
}

func NewClient(baseURL, apiKey, modelName string, timeout time.Duration, recorder provider.CallRecorder) *Client {
	return &Client{
		baseURL:  strings.TrimRight(baseURL, "/"),
		apiKey:   strings.TrimSpace(apiKey),
		model:    modelName,
		http:     &http.Client{Timeout: timeout},
		recorder: recorder,
	}
}

func (c *Client) SetAPIKey(apiKey string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.apiKey = strings.TrimSpace(apiKey)
	c.mu.Unlock()
}

func (c *Client) currentAPIKey() string {
	if c == nil {
		return ""
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.apiKey
}

func (c *Client) Enabled() bool { return c.currentAPIKey() != "" }
func (c *Client) Model() string {
	if c == nil {
		return ""
	}
	return c.model
}

type chatMessage struct {
	Role             string     `json:"role"`
	Content          string     `json:"content,omitempty"`
	ToolCalls        []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string     `json:"tool_call_id,omitempty"`
	ReasoningContent string     `json:"reasoning_content,omitempty"`
}

type chatRequest struct {
	RunID       string
	Operation   string
	Messages    []chatMessage
	Temperature float64
	MaxTokens   int
	JSON        bool
	Tools       []ToolSpec
	ToolChoice  string
}

func (c *Client) chat(ctx context.Context, req chatRequest) (string, error) {
	res, err := c.doChat(ctx, req)
	if err != nil {
		return "", err
	}
	return res.Content, nil
}

type chatResponse struct {
	Content          string
	ReasoningContent string
	ToolCalls        []ToolCall
	FinishReason     string
}

func (c *Client) doChat(ctx context.Context, req chatRequest) (chatResponse, error) {
	apiKey := c.currentAPIKey()
	if apiKey == "" {
		return chatResponse{}, errors.New("DEEPSEEK_API_KEY is not configured")
	}
	body := map[string]any{
		"model":       c.model,
		"messages":    req.Messages,
		"temperature": req.Temperature,
		"stream":      false,
	}
	if req.MaxTokens > 0 {
		body["max_tokens"] = req.MaxTokens
	}
	if len(req.Tools) > 0 {
		body["tools"] = req.Tools
		if req.ToolChoice != "" {
			body["tool_choice"] = req.ToolChoice
		}
	}
	if req.JSON && len(req.Tools) == 0 {
		body["response_format"] = map[string]string{"type": "json_object"}
	}
	reqBytes, _ := json.Marshal(body)
	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		if err := ctx.Err(); err != nil {
			return chatResponse{}, err
		}
		start := time.Now()
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/chat/completions", bytes.NewReader(reqBytes))
		if err != nil {
			return chatResponse{}, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Accept", "application/json")
		httpReq.Header.Set("Authorization", "Bearer "+apiKey)
		httpReq.Header.Set("User-Agent", "foundation-news/1.0")
		resp, err := c.http.Do(httpReq)
		if err != nil {
			apiErr := &provider.APIError{Provider: "deepseek", Operation: req.Operation, Code: "network_error", Message: textclean.TruncateBytes(err.Error(), 500), Retryable: !errors.Is(err, context.Canceled)}
			lastErr = apiErr
			c.record(ctx, req, reqBytes, nil, 0, int(time.Since(start).Milliseconds()), false, 0, apiErr.Code, apiErr.Message)
			if !apiErr.Retryable || attempt == 3 {
				break
			}
			if !sleepBackoff(ctx, attempt) {
				return chatResponse{}, ctx.Err()
			}
			continue
		}
		responseBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		_ = resp.Body.Close()
		latency := int(time.Since(start).Milliseconds())
		if readErr != nil {
			apiErr := &provider.APIError{Provider: "deepseek", Operation: req.Operation, HTTPStatus: resp.StatusCode, Code: "network_error", Message: textclean.TruncateBytes(readErr.Error(), 500), Retryable: true}
			lastErr = apiErr
			c.record(ctx, req, reqBytes, responseBody, resp.StatusCode, latency, false, 0, apiErr.Code, apiErr.Message)
			if attempt == 3 || !sleepBackoff(ctx, attempt) {
				break
			}
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			apiErr := parseChatError(resp.StatusCode, resp.Header.Get("Retry-After"), responseBody, req.Operation)
			c.record(ctx, req, reqBytes, responseBody, resp.StatusCode, latency, false, 0, apiErr.Code, apiErr.Message)
			lastErr = apiErr
			if !apiErr.Retryable || attempt == 3 {
				break
			}
			if !sleepMaybeRetryAfter(ctx, apiErr.RetryAfter, attempt) {
				return chatResponse{}, ctx.Err()
			}
			continue
		}
		var parsed struct {
			Choices []struct {
				Message struct {
					Content          string     `json:"content"`
					ReasoningContent string     `json:"reasoning_content"`
					ToolCalls        []ToolCall `json:"tool_calls"`
				} `json:"message"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
			Usage struct {
				TotalTokens int64 `json:"total_tokens"`
			} `json:"usage"`
			Error *struct {
				Message string `json:"message"`
				Code    string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal(responseBody, &parsed); err != nil {
			apiErr := &provider.APIError{Provider: "deepseek", Operation: req.Operation, HTTPStatus: resp.StatusCode, Code: "decode_error", Message: textclean.TruncateBytes("invalid chat response", 500), Retryable: true}
			c.record(ctx, req, reqBytes, responseBody, resp.StatusCode, latency, false, 0, apiErr.Code, apiErr.Message)
			lastErr = apiErr
			if attempt == 3 || !sleepBackoff(ctx, attempt) {
				break
			}
			continue
		}
		if parsed.Error != nil {
			apiErr := &provider.APIError{Provider: "deepseek", Operation: req.Operation, HTTPStatus: resp.StatusCode, Code: textclean.Clean(firstNonEmpty(parsed.Error.Code, "model_error")), Message: textclean.TruncateBytes(parsed.Error.Message, 500)}
			c.record(ctx, req, reqBytes, responseBody, resp.StatusCode, latency, false, parsed.Usage.TotalTokens, apiErr.Code, apiErr.Message)
			lastErr = apiErr
			break
		}
		if len(parsed.Choices) == 0 {
			apiErr := &provider.APIError{Provider: "deepseek", Operation: req.Operation, HTTPStatus: resp.StatusCode, Code: "empty_response", Message: textclean.TruncateBytes("model returned no choices", 500)}
			c.record(ctx, req, reqBytes, responseBody, resp.StatusCode, latency, false, parsed.Usage.TotalTokens, apiErr.Code, apiErr.Message)
			lastErr = apiErr
			break
		}
		choice := parsed.Choices[0]
		content := strings.TrimSpace(choice.Message.Content)
		if choice.FinishReason == "length" {
			apiErr := &provider.APIError{Provider: "deepseek", Operation: req.Operation, HTTPStatus: resp.StatusCode, Code: "output_truncated", Message: "model output reached the token limit"}
			c.record(ctx, req, reqBytes, responseBody, resp.StatusCode, latency, false, parsed.Usage.TotalTokens, apiErr.Code, apiErr.Message)
			return chatResponse{}, apiErr
		}
		if content == "" && len(choice.Message.ToolCalls) == 0 {
			apiErr := &provider.APIError{Provider: "deepseek", Operation: req.Operation, HTTPStatus: resp.StatusCode, Code: "empty_content", Message: "model returned empty content"}
			c.record(ctx, req, reqBytes, responseBody, resp.StatusCode, latency, false, parsed.Usage.TotalTokens, apiErr.Code, apiErr.Message)
			return chatResponse{}, apiErr
		}
		c.record(ctx, req, reqBytes, responseBody, resp.StatusCode, latency, true, parsed.Usage.TotalTokens, "", "")
		return chatResponse{Content: content, ReasoningContent: choice.Message.ReasoningContent, ToolCalls: choice.Message.ToolCalls, FinishReason: choice.FinishReason}, nil
	}
	if lastErr == nil {
		lastErr = errors.New("model call failed")
	}
	return chatResponse{}, lastErr
}

func (c *Client) record(ctx context.Context, req chatRequest, reqBytes, responseBody []byte, status, latency int, success bool, units int64, code, message string) {
	if c.recorder == nil {
		return
	}
	_ = c.recorder.InsertProviderCall(ctx, model.ProviderCall{
		ID: uuid.NewString(), RunID: req.RunID, Provider: "deepseek", Operation: req.Operation, Model: c.model,
		RequestPayload: reqBytes, ResponsePayload: responseBody, HTTPStatus: status, Success: success, Units: units,
		ErrorCode: textclean.Clean(code), ErrorMessage: textclean.TruncateBytes(message, 1000), LatencyMs: latency, CreatedAt: time.Now(),
	})
}

func parseChatError(status int, retryAfterHeader string, body []byte, operation string) *provider.APIError {
	apiErr := &provider.APIError{Provider: "deepseek", Operation: operation, HTTPStatus: status, Code: "model_error"}
	var parsed struct {
		Error struct {
			Message string `json:"message"`
			Code    any    `json:"code"`
			Type    string `json:"type"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &parsed) == nil {
		apiErr.Message = firstNonEmpty(parsed.Error.Message, parsed.Error.Type, strings.TrimSpace(string(body)))
		if parsed.Error.Code != nil {
			apiErr.Code = textclean.Clean(fmt.Sprint(parsed.Error.Code))
		}
	} else {
		apiErr.Message = strings.TrimSpace(string(body))
	}
	if apiErr.Code == "" {
		apiErr.Code = "model_error"
	}
	apiErr.Message = textclean.TruncateBytes(apiErr.Message, 500)
	if status == 402 {
		apiErr.Quota = true
	}
	if status == 408 || status == 429 || status >= 500 {
		apiErr.Retryable = true
	}
	if seconds, err := strconv.Atoi(strings.TrimSpace(retryAfterHeader)); err == nil && seconds > 0 {
		apiErr.RetryAfter = time.Duration(seconds) * time.Second
	}
	return apiErr
}

func sleepMaybeRetryAfter(ctx context.Context, retryAfter time.Duration, attempt int) bool {
	delay := retryAfter
	if delay <= 0 {
		delay = 600 * time.Millisecond * time.Duration(1<<(attempt-1))
	}
	if delay > 10*time.Second {
		delay = 10 * time.Second
	}
	return sleepCtx(ctx, delay)
}

func sleepBackoff(ctx context.Context, attempt int) bool {
	return sleepCtx(ctx, 600*time.Millisecond*time.Duration(1<<(attempt-1)))
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
