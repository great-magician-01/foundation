package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/great-magician-01/foundation/internal/provider"
	"github.com/great-magician-01/foundation/internal/textclean"
)

type ToolCallFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type ToolCall struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"`
	Function ToolCallFunction `json:"function"`
}

type ToolFunctionSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

type ToolSpec struct {
	Type     string           `json:"type"`
	Function ToolFunctionSpec `json:"function"`
}

// ToolHandler executes one model-requested tool call and returns content for the role="tool" message.
// Returning a non-nil error (other than context cancellation) is fed back to the model as an error result
// so the model can self-correct arguments or try another query on the next round.
// FatalToolError aborts the whole tool loop immediately instead of being fed back to the model.
type FatalToolError struct{ Err error }

func (e *FatalToolError) Error() string { return e.Err.Error() }
func (e *FatalToolError) Unwrap() error { return e.Err }

// ToolHandler executes one model-requested tool call and returns content for the role="tool" message.
// Non-fatal errors (other than context cancellation or FatalToolError) are returned to the model as tool results.
type ToolHandler func(ctx context.Context, call ToolCall) (string, error) // ToolHandler executes one model-requested tool call and returns content for the role="tool" message.

type ToolLoopInput struct {
	RunID        string
	Operation    string
	System       string
	User         string
	Tools        []ToolSpec
	Temperature  float64
	MaxTokens    int
	MaxRounds    int
	MaxToolCalls int
}

type ToolLoopResult struct {
	Rounds           int    `json:"rounds"`
	ExecutedCalls    int    `json:"executed_calls"`
	RejectedCalls    int    `json:"rejected_calls"`
	ToolErrors       int    `json:"tool_errors"`
	FinalContent     string `json:"final_content"`
	TurnLimitReached bool   `json:"turn_limit_reached"`
}

func IsOutputTruncated(err error) bool {
	if err == nil {
		return false
	}
	if apiErr, ok := provider.AsAPIError(err); ok {
		return apiErr.Code == "output_truncated"
	}
	return false
}

func (c *Client) RunToolLoop(ctx context.Context, in ToolLoopInput, handler ToolHandler) (ToolLoopResult, error) {
	var out ToolLoopResult
	if handler == nil {
		return out, errors.New("tool handler is nil")
	}
	if len(in.Tools) == 0 {
		return out, errors.New("no tools declared for tool loop")
	}
	maxRounds := in.MaxRounds
	if maxRounds <= 0 {
		maxRounds = 8
	}
	maxToolCalls := in.MaxToolCalls
	if maxToolCalls <= 0 {
		maxToolCalls = 40
	}
	maxTokens := in.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 2400
	}
	temp := in.Temperature
	if temp <= 0 {
		temp = 0.2
	}
	op := in.Operation
	if op == "" {
		op = "agent_search_tool"
	}
	messages := []chatMessage{
		{Role: "system", Content: in.System},
		{Role: "user", Content: in.User},
	}

	for round := 1; round <= maxRounds; round++ {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		res, err := c.doChat(ctx, chatRequest{RunID: in.RunID, Operation: op, Messages: messages, Temperature: temp, MaxTokens: maxTokens, Tools: in.Tools, JSON: false})
		if err != nil && IsOutputTruncated(err) {
			bumped := maxTokens * 2
			if bumped > 8000 {
				bumped = 8000
			}
			if bumped > maxTokens {
				maxTokens = bumped
			}
			res, err = c.doChat(ctx, chatRequest{RunID: in.RunID, Operation: op, Messages: messages, Temperature: temp, MaxTokens: maxTokens, Tools: in.Tools, JSON: false})
		}
		if err != nil {
			if ctx.Err() != nil {
				return out, ctx.Err()
			}
			return out, err
		}
		out.Rounds = round

		calls := normalizeToolCallIDs(res.ToolCalls, round)
		assistantMsg := chatMessage{Role: "assistant", Content: res.Content, ToolCalls: calls, ReasoningContent: res.ReasoningContent}
		messages = append(messages, assistantMsg)

		if len(calls) == 0 {
			out.FinalContent = strings.TrimSpace(res.Content)
			return out, nil
		}

		for _, call := range calls {
			if err := ctx.Err(); err != nil {
				return out, err
			}
			var toolContent string
			if out.ExecutedCalls >= maxToolCalls {
				out.RejectedCalls++
				out.ToolErrors++
				toolContent = `{"error":"tool_call_budget_exhausted","message":"工具调用总预算已用完，请立即停止调用工具并用简短中文总结已覆盖的方向。"}`
			} else {
				out.ExecutedCalls++
				content, execErr := handler(ctx, call)
				if execErr != nil {
					var fatalErr *FatalToolError
					if errors.As(execErr, &fatalErr) {
						return out, fatalErr.Err
					}
					if ctx.Err() != nil {
						return out, ctx.Err()
					}
					out.ToolErrors++
					errJSON, _ := json.Marshal(map[string]string{"error": textclean.TruncateRunes(execErr.Error(), 600)})
					toolContent = string(errJSON)
				} else {
					if strings.TrimSpace(content) == "" {
						content = "{}"
					}
					toolContent = textclean.TruncateRunes(content, 18000)
				}
			}
			messages = append(messages, chatMessage{Role: "tool", ToolCallID: call.ID, Content: toolContent})
		}
	}

	out.TurnLimitReached = true
	out.FinalContent = "工具检索轮次达到上限，已保留全部已执行检索结果。"
	return out, nil
}

func normalizeToolCallIDs(calls []ToolCall, round int) []ToolCall {
	if len(calls) == 0 {
		return nil
	}
	out := make([]ToolCall, len(calls))
	seen := map[string]bool{}
	for i, tc := range calls {
		id := strings.TrimSpace(tc.ID)
		if id == "" || seen[id] {
			id = fmt.Sprintf("call_r%d_%d", round, i+1)
			for seen[id] {
				id = id + "_x"
			}
		}
		seen[id] = true
		typ := tc.Type
		if typ == "" {
			typ = "function"
		}
		out[i] = ToolCall{ID: id, Type: typ, Function: tc.Function}
	}
	return out
}
