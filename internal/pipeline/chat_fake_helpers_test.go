package pipeline

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
)

var fakeEventKeyPattern = regexp.MustCompile(`event_key=([^ |\n\r]+)`)

func writeFakeChatText(w http.ResponseWriter, content string) {
	_ = json.NewEncoder(w).Encode(map[string]any{
		"choices": []map[string]any{{"message": map[string]any{"content": content}, "finish_reason": "stop"}},
		"usage":   map[string]any{"total_tokens": 42},
	})
}

func fakeFunctionCall(id, name, argsJSON string) map[string]any {
	return map[string]any{
		"id":   id,
		"type": "function",
		"function": map[string]any{
			"name":      name,
			"arguments": argsJSON,
		},
	}
}

func writeFakeToolCalls(w http.ResponseWriter, calls []map[string]any) {
	_ = json.NewEncoder(w).Encode(map[string]any{
		"choices": []map[string]any{{
			"message":       map[string]any{"role": "assistant", "content": nil, "tool_calls": calls},
			"finish_reason": "tool_calls",
		}},
		"usage": map[string]any{"total_tokens": 30},
	})
}

type fakeChatMsg struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

func hasToolResultMessage(messages []fakeChatMsg) bool {
	for _, m := range messages {
		if m.Role == "tool" {
			return true
		}
	}
	return false
}

func fakeDetailItemsJSON(user, titlePrefix string) string {
	matches := fakeEventKeyPattern.FindAllStringSubmatch(user, -1)
	items := []map[string]any{}
	for _, m := range matches {
		if len(m) < 2 || strings.TrimSpace(m[1]) == "" {
			continue
		}
		items = append(items, map[string]any{
			"title":           titlePrefix,
			"summary":         "测试摘要 [S1]",
			"detail_markdown": "测试详细整理 [S1]",
			"event_key":       m[1],
			"importance":      3,
			"sources":         []string{"S1"},
		})
	}
	if len(items) == 0 {
		items = append(items, map[string]any{
			"title": titlePrefix, "summary": "测试摘要 [S1]", "detail_markdown": "测试详细整理 [S1]",
			"event_key": "fallback-event", "importance": 3, "sources": []string{"S1"},
		})
	}
	b, _ := json.Marshal(map[string]any{"items": items})
	return string(b)
}
