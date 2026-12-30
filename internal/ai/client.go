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
	"github.com/great-magician-01/callable"

	"github.com/great-magician-01/foundation/internal/model"
	"github.com/great-magician-01/foundation/internal/provider"
	"github.com/great-magician-01/foundation/internal/textclean"
)

const maxChatResponseBytes = 8 << 20

type Client struct {
	baseURL  string
	model    string
	http     *http.Client
	recorder provider.CallRecorder

	mu     sync.RWMutex
	apiKey string
	llm    *callable.Client
}

func NewClient(baseURL, apiKey, modelName string, timeout time.Duration, recorder provider.CallRecorder) *Client {
	c := &Client{
		baseURL:  strings.TrimRight(baseURL, "/"),
		model:    modelName,
		http:     &http.Client{Timeout: timeout, Transport: captureTransport{base: http.DefaultTransport}},
		recorder: recorder,
	}
	c.apiKey = strings.TrimSpace(apiKey)
	c.llm = c.newLLM(c.apiKey)
	return c
}

// newLLM builds a callable client bound to apiKey. Immutable client settings are
// read without locking, so callers must hold c.mu when publishing the result.
func (c *Client) newLLM(apiKey string) *callable.Client {
	return callable.NewClient(
		callable.NewOpenAIProvider(apiKey, c.baseURL,
			callable.WithHTTPClient(c.http),
			// The chat loop below owns bounded retries, Retry-After and HTTP 408.
			callable.WithRetries(0),
			callable.WithHeader("User-Agent", "foundation-news/1.0"),
		),
		callable.WithModel(c.model),
	)
}

func (c *Client) SetAPIKey(apiKey string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.apiKey = strings.TrimSpace(apiKey)
	c.llm = c.newLLM(c.apiKey)
}

func (c *Client) snapshot() (string, *callable.Client) {
	if c == nil {
		return "", nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.apiKey, c.llm
}

func (c *Client) Enabled() bool {
	key, _ := c.snapshot()
	return key != ""
}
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

// attemptTrace captures one raw HTTP exchange performed inside callable.Create.
// It is created per retry attempt and only accessed by the calling goroutine.
type attemptTrace struct {
	reached      bool
	reqBytes     []byte
	respBody     []byte
	status       int
	retryAfter   string
	latencyMs    int
	readErr      error
	transportErr error
}

type attemptTraceKey struct{}

// captureTransport records raw request/response bodies, status and Retry-After
// around the underlying transport and restores bodies so callable can parse them.
// Authorization headers are intentionally never captured.
type captureTransport struct {
	base http.RoundTripper
}

func (t captureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	trace, _ := req.Context().Value(attemptTraceKey{}).(*attemptTrace)
	var reqBody []byte
	if req.Body != nil {
		b, err := io.ReadAll(req.Body)
		_ = req.Body.Close()
		if err != nil {
			return nil, err
		}
		reqBody = b
		req.Body = io.NopCloser(bytes.NewReader(b))
		req.ContentLength = int64(len(b))
	}
	if trace != nil {
		trace.reached = true
		trace.reqBytes = reqBody
	}

	start := time.Now()
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		if trace != nil {
			trace.transportErr = err
			trace.latencyMs = int(time.Since(start).Milliseconds())
		}
		return nil, err
	}
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxChatResponseBytes))
	_ = resp.Body.Close()
	if trace != nil {
		trace.status = resp.StatusCode
		trace.retryAfter = resp.Header.Get("Retry-After")
		trace.respBody = body
		trace.latencyMs = int(time.Since(start).Milliseconds())
		trace.readErr = readErr
	}
	if readErr != nil {
		return nil, readErr
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	return resp, nil
}

// declaredTool advertises one Foundation tool schema to callable. Execution is
// owned by RunToolLoop, so Execute is never invoked by the library.
type declaredTool struct {
	def callable.ToolDefinition
}

func (t declaredTool) Definition() callable.ToolDefinition { return t.def }

func (t declaredTool) Execute(context.Context, string) callable.ToolResult {
	return callable.ErrorResult(errors.New("foundation executes tool calls itself"))
}

func callableTools(specs []ToolSpec) []callable.Tool {
	out := make([]callable.Tool, 0, len(specs))
	for _, spec := range specs {
		out = append(out, declaredTool{def: callable.ToolDefinition{
			Name:        spec.Function.Name,
			Description: spec.Function.Description,
			Parameters:  spec.Function.Parameters,
		}})
	}
	return out
}

func (c *Client) doChat(ctx context.Context, req chatRequest) (chatResponse, error) {
	apiKey, llm := c.snapshot()
	if apiKey == "" || llm == nil {
		return chatResponse{}, errors.New("DEEPSEEK_API_KEY is not configured")
	}

	callReq := callable.NewRequest(callableMessages(req.Messages)...).
		WithTemperature(req.Temperature).
		WithMaxTokens(req.MaxTokens)
	if len(req.Tools) > 0 {
		callReq.WithTools(callableTools(req.Tools)...)
		if req.ToolChoice != "" {
			callReq.WithExtra("tool_choice", req.ToolChoice)
		}
	}
	if req.JSON && len(req.Tools) == 0 {
		// Free-form JSON mode maps to response_format json_object on DeepSeek.
		callReq.WithResponseFormat(callable.JSONMode())
	}

	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		if err := ctx.Err(); err != nil {
			return chatResponse{}, err
		}
		trace := &attemptTrace{}
		attemptCtx := context.WithValue(ctx, attemptTraceKey{}, trace)
		resp, err := llm.Create(attemptCtx, callReq)
		if !trace.reached {
			if err != nil {
				return chatResponse{}, fmt.Errorf("chat completion request: %w", err)
			}
			return chatResponse{}, errors.New("chat completion request was not sent")
		}
		if trace.readErr != nil || trace.transportErr != nil {
			msg := "network error"
			if trace.readErr != nil {
				msg = trace.readErr.Error()
			} else {
				msg = trace.transportErr.Error()
			}
			apiErr := &provider.APIError{Provider: "deepseek", Operation: req.Operation, HTTPStatus: trace.status, Code: "network_error", Message: textclean.TruncateBytes(msg, 500), Retryable: trace.readErr != nil || (!errors.Is(trace.transportErr, context.Canceled) && ctx.Err() == nil)}
			lastErr = apiErr
			c.record(ctx, req, trace.reqBytes, trace.respBody, trace.status, trace.latencyMs, false, 0, apiErr.Code, apiErr.Message)
			if ctx.Err() != nil {
				return chatResponse{}, ctx.Err()
			}
			if !apiErr.Retryable || attempt == 3 {
				break
			}
			if !sleepBackoff(ctx, attempt) {
				return chatResponse{}, ctx.Err()
			}
			continue
		}
		if trace.status < 200 || trace.status >= 300 {
			apiErr := parseChatError(trace.status, trace.retryAfter, trace.respBody, req.Operation)
			c.record(ctx, req, trace.reqBytes, trace.respBody, trace.status, trace.latencyMs, false, 0, apiErr.Code, apiErr.Message)
			lastErr = apiErr
			if !apiErr.Retryable || attempt == 3 {
				break
			}
			if !sleepMaybeRetryAfter(ctx, apiErr.RetryAfter, attempt) {
				return chatResponse{}, ctx.Err()
			}
			continue
		}
		if err != nil || resp == nil {
			// callable rejected the 2xx envelope; classify it with the domain codes.
			apiErr, units, retryable := classifyEnvelopeError(trace.respBody, trace.status, req.Operation)
			c.record(ctx, req, trace.reqBytes, trace.respBody, trace.status, trace.latencyMs, false, units, apiErr.Code, apiErr.Message)
			lastErr = apiErr
			if !retryable || attempt == 3 {
				break
			}
			if !sleepBackoff(ctx, attempt) {
				return chatResponse{}, ctx.Err()
			}
			continue
		}
		units := totalTokens(resp.Usage)
		if resp.StopReason == callable.StopReasonMaxTokens {
			apiErr := &provider.APIError{Provider: "deepseek", Operation: req.Operation, HTTPStatus: trace.status, Code: "output_truncated", Message: "model output reached the token limit"}
			c.record(ctx, req, trace.reqBytes, trace.respBody, trace.status, trace.latencyMs, false, units, apiErr.Code, apiErr.Message)
			return chatResponse{}, apiErr
		}
		content := strings.TrimSpace(resp.Text)
		toolCalls := toolCallsFromCallable(resp.ToolCalls)
		if content == "" && len(toolCalls) == 0 {
			apiErr := &provider.APIError{Provider: "deepseek", Operation: req.Operation, HTTPStatus: trace.status, Code: "empty_content", Message: "model returned empty content"}
			c.record(ctx, req, trace.reqBytes, trace.respBody, trace.status, trace.latencyMs, false, units, apiErr.Code, apiErr.Message)
			return chatResponse{}, apiErr
		}
		c.record(ctx, req, trace.reqBytes, trace.respBody, trace.status, trace.latencyMs, true, units, "", "")
		return chatResponse{
			Content:          content,
			ReasoningContent: resp.Message.Thinking(),
			ToolCalls:        toolCalls,
			FinishReason:     finishReason(resp.StopReason),
		}, nil
	}
	if lastErr == nil {
		lastErr = errors.New("model call failed")
	}
	return chatResponse{}, lastErr
}

func callableMessages(in []chatMessage) []callable.Message {
	out := make([]callable.Message, 0, len(in))
	for _, m := range in {
		switch m.Role {
		case "system":
			out = append(out, callable.System(m.Content))
		case "assistant":
			parts := make([]callable.Part, 0, 2+len(m.ToolCalls))
			if m.Content != "" {
				parts = append(parts, callable.Text(m.Content))
			}
			if m.ReasoningContent != "" {
				parts = append(parts, callable.ThinkingPart{Text: m.ReasoningContent})
			}
			for _, tc := range m.ToolCalls {
				parts = append(parts, callable.ToolCallPart{ID: tc.ID, Name: tc.Function.Name, Arguments: tc.Function.Arguments})
			}
			out = append(out, callable.Assistant(parts))
		case "tool":
			out = append(out, callable.ToolResults(callable.ToolResultPart{ToolCallID: m.ToolCallID, Content: m.Content}))
		default:
			out = append(out, callable.User(m.Content))
		}
	}
	return out
}

func toolCallsFromCallable(in []callable.ToolCall) []ToolCall {
	if len(in) == 0 {
		return nil
	}
	out := make([]ToolCall, 0, len(in))
	for _, tc := range in {
		out = append(out, ToolCall{
			ID:       tc.ID,
			Type:     "function",
			Function: ToolCallFunction{Name: tc.Name, Arguments: tc.Arguments},
		})
	}
	return out
}

func finishReason(reason callable.StopReason) string {
	switch reason {
	case callable.StopReasonEndTurn:
		return "stop"
	case callable.StopReasonToolCalls:
		return "tool_calls"
	case callable.StopReasonMaxTokens:
		return "length"
	default:
		return string(reason)
	}
}

// classifyEnvelopeError maps a 2xx body rejected by callable onto the legacy
// domain codes and retry policy.
func classifyEnvelopeError(body []byte, status int, operation string) (*provider.APIError, int64, bool) {
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			TotalTokens int64 `json:"total_tokens"`
		} `json:"usage"`
		Error *struct {
			Message string `json:"message"`
			Code    string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &parsed); err == nil {
		if parsed.Error != nil {
			code := textclean.Clean(firstNonEmpty(parsed.Error.Code, "model_error"))
			return &provider.APIError{Provider: "deepseek", Operation: operation, HTTPStatus: status, Code: code, Message: textclean.TruncateBytes(parsed.Error.Message, 500)}, parsed.Usage.TotalTokens, false
		}
		if len(parsed.Choices) == 0 {
			return &provider.APIError{Provider: "deepseek", Operation: operation, HTTPStatus: status, Code: "empty_response", Message: "model returned no choices"}, parsed.Usage.TotalTokens, false
		}
	}
	return &provider.APIError{Provider: "deepseek", Operation: operation, HTTPStatus: status, Code: "decode_error", Message: "invalid chat response"}, 0, true
}

func totalTokens(u callable.Usage) int64 {
	if raw, ok := u.Extra["total_tokens"]; ok {
		var total int64
		if err := json.Unmarshal(raw, &total); err == nil {
			return total
		}
	}
	return int64(u.InputTokens + u.OutputTokens)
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
