package ai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type capturedChatReq struct {
	Messages []struct {
		Role       string     `json:"role"`
		Content    string     `json:"content"`
		ToolCalls  []ToolCall `json:"tool_calls"`
		ToolCallID string     `json:"tool_call_id"`
	} `json:"messages"`
	Tools          []ToolSpec     `json:"tools"`
	ResponseFormat map[string]any `json:"response_format"`
	MaxTokens      int            `json:"max_tokens"`
}

func writeTestChatJSON(w http.ResponseWriter, msg map[string]any, finish string) {
	_ = json.NewEncoder(w).Encode(map[string]any{
		"choices": []map[string]any{{"message": msg, "finish_reason": finish}},
		"usage":   map[string]any{"total_tokens": 10},
	})
}

func simpleToolSpec(name string) ToolSpec {
	return ToolSpec{Type: "function", Function: ToolFunctionSpec{Name: name, Description: "test", Parameters: map[string]any{"type": "object"}}}
}

func TestRunToolLoopParallelCallsAndPairing(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		var body capturedChatReq
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode req: %v", err)
		}
		if n == 1 {
			if len(body.Tools) == 0 {
				t.Errorf("expected tools in round 1 request")
			}
			if body.ResponseFormat != nil {
				t.Errorf("response_format must be omitted when tools are declared, got %v", body.ResponseFormat)
			}
			writeTestChatJSON(w, map[string]any{
				"role": "assistant", "content": nil,
				"tool_calls": []map[string]any{
					{"id": "dup", "type": "function", "function": map[string]any{"name": "search_web", "arguments": `{"query":"openai"}`}},
					{"id": "", "type": "function", "function": map[string]any{"name": "search_web", "arguments": `{"query":"アニメ"}`}},
					{"id": "dup", "type": "function", "function": map[string]any{"name": "search_web", "arguments": `{"query":"third"}`}},
				},
			}, "tool_calls")
			return
		}
		if n == 2 {
			// Find assistant tool_calls message followed immediately by matching tool messages.
			asstIdx := -1
			for i, m := range body.Messages {
				if m.Role == "assistant" && len(m.ToolCalls) == 3 {
					asstIdx = i
				}
			}
			if asstIdx < 0 || asstIdx+3 >= len(body.Messages) {
				t.Errorf("missing assistant tool_calls message with 3 calls: %+v", body.Messages)
			} else {
				ids := map[string]bool{}
				for j, tc := range body.Messages[asstIdx].ToolCalls {
					if ids[tc.ID] {
						t.Errorf("duplicate tool_call ID in assistant message: %s", tc.ID)
					}
					ids[tc.ID] = true
					tm := body.Messages[asstIdx+1+j]
					if tm.Role != "tool" || tm.ToolCallID != tc.ID {
						t.Errorf("tool message %d mismatch: got role=%s id=%s, want id=%s", j, tm.Role, tm.ToolCallID, tc.ID)
					}
				}
				if !strings.Contains(body.Messages[asstIdx+1].Content, "openai") || !strings.Contains(body.Messages[asstIdx+2].Content, "アニメ") {
					t.Errorf("tool results not matched in order: %+v", body.Messages[asstIdx+1:asstIdx+4])
				}
			}
			writeTestChatJSON(w, map[string]any{"content": "覆盖总结"}, "stop")
			return
		}
		writeTestChatJSON(w, map[string]any{"content": "unexpected extra"}, "stop")
	}))
	defer server.Close()

	c := NewClient(server.URL, "k", "deepseek-chat", 5*time.Second, nil)
	gotQueries := []string{}
	res, err := c.RunToolLoop(context.Background(), ToolLoopInput{
		RunID: "r1", System: "sys", User: "user", Tools: []ToolSpec{simpleToolSpec("search_web")}, MaxRounds: 5,
	}, func(ctx context.Context, call ToolCall) (string, error) {
		var a struct {
			Query string `json:"query"`
		}
		_ = json.Unmarshal([]byte(call.Function.Arguments), &a)
		gotQueries = append(gotQueries, a.Query)
		return "RESULT:" + a.Query, nil
	})
	if err != nil {
		t.Fatalf("RunToolLoop: %v", err)
	}
	if res.ExecutedCalls != 3 || res.Rounds != 2 || res.FinalContent != "覆盖总结" || res.TurnLimitReached {
		t.Fatalf("unexpected loop result: %+v", res)
	}
	if strings.Join(gotQueries, ",") != "openai,アニメ,third" {
		t.Fatalf("unexpected handler order: %v", gotQueries)
	}
	if atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("expected 2 chat HTTP calls, got %d", calls)
	}
}

func TestRunToolLoopBudgetCapAndFatalError(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		if n == 1 {
			writeTestChatJSON(w, map[string]any{
				"tool_calls": []map[string]any{
					{"id": "a", "type": "function", "function": map[string]any{"name": "search_web", "arguments": `{}`}},
					{"id": "b", "type": "function", "function": map[string]any{"name": "search_web", "arguments": `{}`}},
				},
			}, "tool_calls")
			return
		}
		var body capturedChatReq
		_ = json.NewDecoder(r.Body).Decode(&body)
		toolCount := 0
		budgetMsgFound := false
		for _, m := range body.Messages {
			if m.Role == "tool" {
				toolCount++
				if strings.Contains(m.Content, "tool_call_budget_exhausted") {
					budgetMsgFound = true
				}
			}
		}
		if toolCount != 2 || !budgetMsgFound {
			t.Errorf("expected 2 tool messages including budget rejection, count=%d budget=%v", toolCount, budgetMsgFound)
		}
		writeTestChatJSON(w, map[string]any{"content": "done"}, "stop")
	}))
	defer server.Close()
	c := NewClient(server.URL, "k", "deepseek-chat", 5*time.Second, nil)
	executed := 0
	res, err := c.RunToolLoop(context.Background(), ToolLoopInput{
		System: "s", User: "u", Tools: []ToolSpec{simpleToolSpec("search_web")}, MaxToolCalls: 1,
	}, func(ctx context.Context, call ToolCall) (string, error) {
		executed++
		return "ok", nil
	})
	if err != nil || executed != 1 || res.ExecutedCalls != 1 || res.RejectedCalls != 1 {
		t.Fatalf("budget cap result: res=%+v executed=%d err=%v", res, executed, err)
	}

	// FatalToolError aborts immediately without another LLM round.
	var fatalCalls int32
	fatalServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&fatalCalls, 1)
		writeTestChatJSON(w, map[string]any{"tool_calls": []map[string]any{{"id": "f1", "type": "function", "function": map[string]any{"name": "search_web", "arguments": `{}`}}}}, "tool_calls")
	}))
	defer fatalServer.Close()
	fc := NewClient(fatalServer.URL, "k", "deepseek-chat", 5*time.Second, nil)
	_, ferr := fc.RunToolLoop(context.Background(), ToolLoopInput{System: "s", User: "u", Tools: []ToolSpec{simpleToolSpec("search_web")}}, func(ctx context.Context, call ToolCall) (string, error) {
		return "", &FatalToolError{Err: errors.New("db write failed")}
	})
	if ferr == nil || !strings.Contains(ferr.Error(), "db write failed") || atomic.LoadInt32(&fatalCalls) != 1 {
		t.Fatalf("expected immediate fatal abort, err=%v httpCalls=%d", ferr, fatalCalls)
	}
}

func TestRunToolLoopRetriesTruncatedOutput(t *testing.T) {
	var calls int32
	maxTokensSeen := []int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		var body capturedChatReq
		_ = json.NewDecoder(r.Body).Decode(&body)
		maxTokensSeen = append(maxTokensSeen, body.MaxTokens)
		if n == 1 {
			writeTestChatJSON(w, map[string]any{"content": "partial"}, "length")
			return
		}
		writeTestChatJSON(w, map[string]any{"content": "final summary"}, "stop")
	}))
	defer server.Close()
	c := NewClient(server.URL, "k", "deepseek-chat", 5*time.Second, nil)
	res, err := c.RunToolLoop(context.Background(), ToolLoopInput{System: "s", User: "u", MaxTokens: 1000, Tools: []ToolSpec{simpleToolSpec("search_web")}}, func(ctx context.Context, call ToolCall) (string, error) {
		return "{}", nil
	})
	if err != nil || res.FinalContent != "final summary" {
		t.Fatalf("expected retry to succeed, res=%+v err=%v", res, err)
	}
	if len(maxTokensSeen) != 2 || maxTokensSeen[1] <= maxTokensSeen[0] {
		t.Fatalf("expected second attempt with larger max_tokens, got %v", maxTokensSeen)
	}
}

func TestGenerateSectionFormatsMaxItemsAndIncludesScope(t *testing.T) {
	var sys, user string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body capturedChatReq
		_ = json.NewDecoder(r.Body).Decode(&body)
		sys, user = body.Messages[0].Content, body.Messages[1].Content
		writeTestChatJSON(w, map[string]any{"content": `{"brief_markdown":"简报","items":[]}`}, "stop")
	}))
	defer server.Close()
	c := NewClient(server.URL, "k", "deepseek-chat", 5*time.Second, nil)
	_, err := c.GenerateSection(context.Background(), SectionPromptInput{
		RunID: "r", Kind: "ai", Label: "人工智能", Description: "覆盖多模态", FocusAreas: []string{"大模型"},
		Date: "2026-12-28", WindowStart: "2026-12-28T00:00:00+08:00", WindowEnd: "2026-12-28T07:00:00+08:00", LookbackHours: 7, MaxItems: 5,
		Evidence: []Evidence{{Ref: "S1", Title: "t", Summary: "s", ContentExcerpt: "s", HasFullContent: false}},
	})
	if err != nil {
		t.Fatalf("GenerateSection: %v", err)
	}
	if strings.Contains(sys, "%d") || !strings.Contains(sys, "最多生成 5 条") {
		t.Fatalf("system prompt %d not formatted: %s", 0, sys)
	}
	for _, want := range []string{"分类说明：覆盖多模态", "关注方向：大模型", "7 小时", "2026-12-28T00:00:00+08:00"} {
		if !strings.Contains(user, want) {
			t.Fatalf("user prompt missing %q:\n%s", want, user)
		}
	}
}

func TestSelectEventsAndGenerateEventDetails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body capturedChatReq
		_ = json.NewDecoder(r.Body).Decode(&body)
		user := body.Messages[1].Content
		if body.ResponseFormat == nil || len(body.Tools) > 0 {
			t.Errorf("expected json_object without tools for structured stage")
		}
		if strings.Contains(user, "【候选卡片】") {
			if !strings.Contains(user, "分类说明：AI 范围") || !strings.Contains(user, "近期已报道事件") {
				t.Errorf("SelectEvents prompt missing scope/recent: %s", user)
			}
			writeTestChatJSON(w, map[string]any{"content": `{"brief_markdown":"概述 [S1]","events":[{"title":"事件一","summary":"短摘要","event_key":"evt-1","importance":4,"sources":["S1"]}]}`}, "stop")
			return
		}
		if strings.Contains(user, "【本次需要整理的事件】") {
			writeTestChatJSON(w, map[string]any{"content": `{"items":[{"title":"事件一","summary":"短摘要","detail_markdown":"详细 [S1]","event_key":"evt-1","importance":4,"sources":["S1"]}]}`}, "stop")
			return
		}
		http.Error(w, "unexpected prompt", http.StatusBadRequest)
	}))
	defer server.Close()
	c := NewClient(server.URL, "k", "deepseek-chat", 5*time.Second, nil)
	ctx := context.Background()
	sel, err := c.SelectEvents(ctx, EventSelectionInput{
		RunID: "r", Kind: "ai", Label: "人工智能", Description: "AI 范围", MaxItems: 12,
		Cards: []EventCandidateCard{{Ref: "S1", Title: "t", Summary: "s"}}, RecentEvents: []RecentEventRef{{Title: "旧事件", EventKey: "old"}},
	})
	if err != nil || len(sel.Events) != 1 || sel.Events[0].EventKey != "evt-1" {
		t.Fatalf("SelectEvents: %+v err=%v", sel, err)
	}
	items, err := c.GenerateEventDetails(ctx, DetailBatchInput{
		RunID: "r", Kind: "ai", Label: "人工智能", Description: "AI 范围",
		Events:   []DetailEventSpec{{EventKey: "evt-1", Title: "事件一", Importance: 4, Sources: []string{"S1"}}},
		Evidence: []Evidence{{Ref: "S1", Title: "事件一", Summary: "摘要", ContentExcerpt: "正文全文", HasFullContent: true}},
	})
	if err != nil || len(items) != 1 || items[0].DetailMarkdown != "详细 [S1]" {
		t.Fatalf("GenerateEventDetails: %+v err=%v", items, err)
	}
}
