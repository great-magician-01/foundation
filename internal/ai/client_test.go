package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/great-magician-01/foundation/internal/model"
	"github.com/great-magician-01/foundation/internal/provider"
)

type aiRecorder struct {
	mu    sync.Mutex
	calls []model.ProviderCall
}

func (r *aiRecorder) InsertProviderCall(_ context.Context, call model.ProviderCall) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, call)
	return nil
}

func TestClientAPIKeyCanBeUpdatedAtRuntime(t *testing.T) {
	c := NewClient("http://127.0.0.1:1", "", "deepseek-chat", 100*time.Millisecond, nil)
	if c.Enabled() {
		t.Fatalf("client without key should be disabled")
	}
	c.SetAPIKey(" runtime-key ")
	if !c.Enabled() {
		t.Fatalf("client should be enabled after SetAPIKey")
	}
	c.SetAPIKey("")
	if c.Enabled() {
		t.Fatalf("client should be disabled after clearing key")
	}
}

func TestDecodeJSONObject(t *testing.T) {
	var v struct {
		Queries []string `json:"queries"`
	}
	if err := decodeJSONObject("```json\n{\"queries\":[\"a\",\"b\"]}\n```", &v); err != nil {
		t.Fatalf("decode fenced json: %v", err)
	}
	if len(v.Queries) != 2 || v.Queries[1] != "b" {
		t.Fatalf("unexpected queries: %+v", v.Queries)
	}
	if err := decodeJSONObject("not json", &v); err == nil {
		t.Fatalf("expected error for non-json response")
	}
}

func TestPlanQueriesParsesDedupesAndCaps(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/chat/completions" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("missing auth")
		}
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if req["model"] != "deepseek-chat" {
			t.Errorf("model = %v", req["model"])
		}
		content := "```json\n{\"queries\":[\" AI 新闻 2026-12-26 \",\"ai 新闻 2026-12-26\",\"大模型 发布 2026-12-26\",\"第三条\",\"超出上限\"]}\n```"
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": content}, "finish_reason": "stop"}},
			"usage":   map[string]any{"total_tokens": 123},
		})
	}))
	defer server.Close()
	rec := &aiRecorder{}
	client := NewClient(server.URL, "test-key", "deepseek-chat", 5*time.Second, rec)
	queries, err := client.PlanQueries(context.Background(), QueryPlanInput{RunID: "run-ai", CategoryName: "人工智能", Date: "2026-12-26", MaxQueries: 3, FocusAreas: []string{"大模型"}})
	if err != nil {
		t.Fatalf("PlanQueries: %v", err)
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
	if len(queries) != 3 || queries[0] != "AI 新闻 2026-12-26" || queries[1] != "大模型 发布 2026-12-26" || queries[2] != "第三条" {
		t.Fatalf("unexpected queries: %#v", queries)
	}
	if len(rec.calls) != 1 || !rec.calls[0].Success || rec.calls[0].Units != 123 || rec.calls[0].Provider != "deepseek" {
		t.Fatalf("unexpected recorded call: %+v", rec.calls)
	}
	if strings.Contains(string(rec.calls[0].RequestPayload), "test-key") {
		t.Fatalf("api key leaked into recorded request payload")
	}
}

func TestChat401IsNotRetried(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid key","type":"authentication_error"}}`))
	}))
	defer server.Close()
	client := NewClient(server.URL, "bad-key", "deepseek-chat", 5*time.Second, nil)
	_, err := client.PlanQueries(context.Background(), QueryPlanInput{RunID: "run-401", MaxQueries: 2})
	if err == nil {
		t.Fatalf("expected error")
	}
	apiErr, ok := provider.AsAPIError(err)
	if !ok || apiErr.HTTPStatus != 401 || apiErr.Retryable {
		t.Fatalf("unexpected error: %#v", err)
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
}

func TestGenerateSectionWithFollowPrompt(t *testing.T) {
	var userPrompt string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct{ Role, Content string } `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		for _, m := range req.Messages {
			if m.Role == "user" {
				userPrompt = m.Content
			}
		}
		content := `{"brief_markdown":"发现新进展 [S1]","items":[{"title":"新结果","summary":"摘要","detail_markdown":"详细内容 [S1]","event_key":"new-result","importance":4,"sources":["S1"]}]}`
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{"message": map[string]any{"content": content}, "finish_reason": "stop"}}})
	}))
	defer server.Close()
	client := NewClient(server.URL, "test-key", "deepseek-chat", 5*time.Second, nil)
	out, err := client.GenerateSection(context.Background(), SectionPromptInput{
		RunID: "run-follow", Kind: "follow_up", Label: "关注追踪", Date: "2026-12-26", MaxItems: 2,
		Evidence: []Evidence{{Ref: "S1", Title: "证据标题", URL: "https://example.com/1", Provider: "tavily", Summary: "证据摘要", ContentExcerpt: "证据正文"}},
		Follow:   &FollowPromptInput{SelectedText: "划词原文", Note: "关注实验数据"},
	})
	if err != nil {
		t.Fatalf("GenerateSection: %v", err)
	}
	if len(out.Items) != 1 || out.Items[0].Title != "新结果" || out.Items[0].Sources[0] != "S1" {
		t.Fatalf("unexpected output: %+v", out)
	}
	if !strings.Contains(userPrompt, "划词原文") || !strings.Contains(userPrompt, "证据正文") || !strings.Contains(userPrompt, "[S1]") {
		t.Fatalf("prompt missing evidence or follow text: %s", userPrompt)
	}
}

func chatCompletionBody(content, finishReason string, tokens int) map[string]any {
	return map[string]any{
		"choices": []map[string]any{{"message": map[string]any{"content": content}, "finish_reason": finishReason}},
		"usage":   map[string]any{"total_tokens": tokens},
	}
}

func TestChatFinishReasonLengthRecordsFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(chatCompletionBody("{\"queries\":[\"a\"]", "length", 321))
	}))
	defer server.Close()
	rec := &aiRecorder{}
	client := NewClient(server.URL, "test-key", "deepseek-chat", 5*time.Second, rec)
	_, err := client.PlanQueries(context.Background(), QueryPlanInput{RunID: "run-len", MaxQueries: 2})
	apiErr, ok := provider.AsAPIError(err)
	if !ok || apiErr.Code != "output_truncated" {
		t.Fatalf("expected output_truncated error, got %v", err)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.calls) != 1 {
		t.Fatalf("recorded %d calls, want 1", len(rec.calls))
	}
	c := rec.calls[0]
	if c.Success || c.ErrorCode != "output_truncated" || c.Units != 321 || c.HTTPStatus != 200 || c.ErrorMessage == "" {
		t.Fatalf("unexpected failure record: %+v", c)
	}
}

func TestChatHTTP200FailureBranchesRecordFailure(t *testing.T) {
	cases := []struct {
		name      string
		body      string
		wantCode  string
		wantUnits int64
	}{
		{"embedded error", `{"error":{"message":"upstream busy","code":"server_busy"},"usage":{"total_tokens":12}}`, "server_busy", 12},
		{"no choices", `{"choices":[],"usage":{"total_tokens":5}}`, "empty_response", 5},
		{"empty content", `{"choices":[{"message":{"content":"  "},"finish_reason":"stop"}],"usage":{"total_tokens":7}}`, "empty_content", 7},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			httpCalls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				httpCalls++
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			rec := &aiRecorder{}
			client := NewClient(server.URL, "test-key", "deepseek-chat", 5*time.Second, rec)
			_, err := client.PlanQueries(context.Background(), QueryPlanInput{RunID: "run-200-fail", MaxQueries: 2})
			if err == nil {
				t.Fatalf("expected error")
			}
			rec.mu.Lock()
			defer rec.mu.Unlock()
			if httpCalls != 1 || len(rec.calls) != 1 {
				t.Fatalf("httpCalls=%d recorded=%d, want 1/1", httpCalls, len(rec.calls))
			}
			c := rec.calls[0]
			if c.Success || c.ErrorCode != tc.wantCode || c.Units != tc.wantUnits || c.HTTPStatus != 200 {
				t.Fatalf("unexpected record: %+v", c)
			}
		})
	}
}

func TestChatDecodeErrorRetriesAndRecords(t *testing.T) {
	httpCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpCalls++
		if httpCalls == 1 {
			_, _ = w.Write([]byte("this is not json"))
			return
		}
		_ = json.NewEncoder(w).Encode(chatCompletionBody(`{"queries":["q1"]}`, "stop", 42))
	}))
	defer server.Close()
	rec := &aiRecorder{}
	client := NewClient(server.URL, "test-key", "deepseek-chat", 5*time.Second, rec)
	queries, err := client.PlanQueries(context.Background(), QueryPlanInput{RunID: "run-chat-decode", MaxQueries: 2})
	if err != nil || len(queries) != 1 || queries[0] != "q1" {
		t.Fatalf("queries=%v err=%v", queries, err)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if httpCalls != 2 || len(rec.calls) != 2 {
		t.Fatalf("httpCalls=%d recorded=%d, want 2/2", httpCalls, len(rec.calls))
	}
	if rec.calls[0].Success || rec.calls[0].ErrorCode != "decode_error" || rec.calls[0].HTTPStatus != 200 {
		t.Fatalf("first record should be decode_error failure: %+v", rec.calls[0])
	}
	if !rec.calls[1].Success {
		t.Fatalf("second record should be success: %+v", rec.calls[1])
	}
}

func TestChatConnectionRefusedRecordsFailure(t *testing.T) {
	rec := &aiRecorder{}
	client := NewClient("http://127.0.0.1:1", "test-key", "deepseek-chat", 300*time.Millisecond, rec)
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	_, err := client.PlanQueries(ctx, QueryPlanInput{RunID: "run-net-fail", MaxQueries: 2})
	if err == nil {
		t.Fatalf("expected connection error")
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.calls) == 0 {
		t.Fatalf("expected failed network calls to be recorded, got 0")
	}
	for _, c := range rec.calls {
		if c.Success || c.HTTPStatus != 0 || c.ErrorCode == "" || !utf8.ValidString(c.ErrorMessage) {
			t.Fatalf("unexpected network failure record: %+v", c)
		}
	}
}

func TestGenerateSectionRetriesInvalidJSONText(t *testing.T) {
	var mu sync.Mutex
	httpCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		httpCalls++
		n := httpCalls
		mu.Unlock()
		content := "抱歉，我暂时不能输出 JSON。"
		if n >= 2 {
			content = `{"brief_markdown":"简报","items":[{"title":"有效条目","summary":"s","sources":["S1"]}]}`
		}
		_ = json.NewEncoder(w).Encode(chatCompletionBody(content, "stop", 50))
	}))
	defer server.Close()
	rec := &aiRecorder{}
	client := NewClient(server.URL, "test-key", "deepseek-chat", 5*time.Second, rec)
	out, err := client.GenerateSection(context.Background(), SectionPromptInput{
		RunID: "run-gen-retry", Kind: "ai", Label: "科技", MaxItems: 3,
		Evidence: []Evidence{{Ref: "S1", Title: "证据", Summary: "摘要", HasFullContent: true, ContentExcerpt: "正文"}},
	})
	if err != nil || len(out.Items) != 1 || out.Items[0].Title != "有效条目" {
		t.Fatalf("GenerateSection: out=%+v err=%v", out, err)
	}
	mu.Lock()
	gotHTTPCalls := httpCalls
	mu.Unlock()
	rec.mu.Lock()
	recorded := len(rec.calls)
	rec.mu.Unlock()
	// chat() records HTTP-level success on each well-formed chat envelope; GenerateSection retries decode once.
	if gotHTTPCalls != 2 || recorded != 2 {
		t.Fatalf("httpCalls=%d recorded=%d, want 2/2", gotHTTPCalls, recorded)
	}

	// Always-invalid model text must stop after 2 outer chat calls.
	mu.Lock()
	httpCalls = 0
	mu.Unlock()
	failServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		httpCalls++
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(chatCompletionBody("still not json", "stop", 10))
	}))
	defer failServer.Close()
	failClient := NewClient(failServer.URL, "test-key", "deepseek-chat", 5*time.Second, nil)
	_, err = failClient.GenerateSection(context.Background(), SectionPromptInput{
		RunID: "run-gen-fail", Kind: "ai", MaxItems: 2,
		Evidence: []Evidence{{Ref: "S1", Title: "证据"}},
	})
	if err == nil || !strings.Contains(err.Error(), "decode generated section") {
		t.Fatalf("expected decode generated section error, got %v", err)
	}
	mu.Lock()
	gotHTTPCalls = httpCalls
	mu.Unlock()
	if gotHTTPCalls != 2 {
		t.Fatalf("httpCalls=%d, want bounded 2 attempts", gotHTTPCalls)
	}
}

func TestGenerateSectionDoesNotPreTruncateItems(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		content := `{"brief_markdown":"简报","items":[{"title":"假引用条目","summary":"s1","sources":["S99"]},{"title":"有效条目","summary":"s2","sources":["S1"]}]}`
		_ = json.NewEncoder(w).Encode(chatCompletionBody(content, "stop", 60))
	}))
	defer server.Close()
	client := NewClient(server.URL, "test-key", "deepseek-chat", 5*time.Second, nil)
	out, err := client.GenerateSection(context.Background(), SectionPromptInput{
		RunID: "run-max1", Kind: "ai", Label: "科技", MaxItems: 1,
		Evidence: []Evidence{{Ref: "S1", Title: "证据1", Summary: "摘要1"}},
	})
	if err != nil {
		t.Fatalf("GenerateSection: %v", err)
	}
	if len(out.Items) != 2 || out.Items[1].Title != "有效条目" || len(out.Items[1].Sources) != 1 || out.Items[1].Sources[0] != "S1" {
		t.Fatalf("expected second item to be preserved for downstream validation, got %+v", out.Items)
	}
}

func TestPlanQueriesUsesLookbackHoursInPrompt(t *testing.T) {
	var mu sync.Mutex
	var systems, users []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		for _, m := range req.Messages {
			if m.Role == "system" {
				systems = append(systems, m.Content)
			} else if m.Role == "user" {
				users = append(users, m.Content)
			}
		}
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(chatCompletionBody(`{"queries":["AI 新闻"]}`, "stop", 30))
	}))
	defer server.Close()
	client := NewClient(server.URL, "test-key", "deepseek-chat", 5*time.Second, nil)
	ctx := context.Background()

	if _, err := client.PlanQueries(ctx, QueryPlanInput{RunID: "r48", CategoryName: "科技", LookbackHours: 48, MaxQueries: 2}); err != nil {
		t.Fatalf("PlanQueries 48: %v", err)
	}
	if _, err := client.PlanQueries(ctx, QueryPlanInput{RunID: "r0", CategoryName: "科技", LookbackHours: 0, MaxQueries: 2}); err != nil {
		t.Fatalf("PlanQueries 0: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(systems) != 2 || len(users) != 2 {
		t.Fatalf("systems=%d users=%d, want 2/2", len(systems), len(users))
	}
	if !strings.Contains(systems[0], "目标日期前最多回看 48 小时") || strings.Contains(systems[0], "24 小时") {
		t.Fatalf("system prompt missing lookback 48: %s", systems[0])
	}
	if !strings.Contains(users[0], "48 小时") {
		t.Fatalf("user prompt missing lookback 48: %s", users[0])
	}
	if !strings.Contains(systems[1], "目标日期前最多回看 72 小时") {
		t.Fatalf("default lookback should be 72: %s", systems[1])
	}
}

func TestGenerateSectionSummaryOnlyEvidenceAndNulCleaning(t *testing.T) {
	var mu sync.Mutex
	var rawBodies, systems, users []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		rawBodies = append(rawBodies, strings.Join([]string{req.Messages[0].Content, req.Messages[1].Content}, "\n"))
		systems = append(systems, req.Messages[0].Content)
		users = append(users, req.Messages[1].Content)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(chatCompletionBody(`{"brief_markdown":"简报","items":[]}`, "stop", 20))
	}))
	defer server.Close()
	client := NewClient(server.URL, "test-key", "deepseek-chat", 5*time.Second, nil)

	_, err := client.GenerateSection(context.Background(), SectionPromptInput{
		RunID: "run-summary-only", Kind: "ai", Label: "科技", MaxItems: 2,
		Evidence: []Evidence{
			{Ref: "S1", Title: "标题\x00一", Summary: "同一段摘要", ContentExcerpt: "同一段摘要", HasFullContent: false},
			{Ref: "S2", Title: "标题二", Summary: "另一段摘要", ContentExcerpt: "完整正文内容", HasFullContent: true},
		},
	})
	if err != nil {
		t.Fatalf("GenerateSection: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Contains(rawBodies[0], string(rune(0))) || strings.Contains(users[0], string(rune(0))) {
		t.Fatalf("NUL leaked into prompt/request: %s", users[0])
	}
	if !strings.Contains(users[0], "仅搜索摘要（正文抓取失败，证据不足，不能当作完整正文）") {
		t.Fatalf("missing summary-only warning: %s", users[0])
	}
	if got := strings.Count(users[0], "同一段摘要"); got != 1 {
		t.Fatalf("summary should appear only once, got %d occurrences:\n%s", got, users[0])
	}
	if strings.Contains(users[0], "正文节选（已截断）：\n同一段摘要") {
		t.Fatalf("summary repeated as excerpt: %s", users[0])
	}
	if !strings.Contains(users[0], "正文节选（已截断）：\n完整正文内容") {
		t.Fatalf("full content evidence missing excerpt label: %s", users[0])
	}
	if !strings.Contains(systems[0], "证据有限") {
		t.Fatalf("system prompt missing limited-evidence instruction: %s", systems[0])
	}
}

func TestParseChatErrorMessageUTF8Boundary(t *testing.T) {
	msg := strings.Repeat("a", 499) + "中文"
	body, _ := json.Marshal(map[string]any{"error": map[string]any{"message": msg, "code": "invalid_request"}})
	apiErr := parseChatError(400, "", body, "plan_queries")
	if !utf8.ValidString(apiErr.Message) || !utf8.ValidString(apiErr.Error()) || len(apiErr.Message) > 500 {
		t.Fatalf("parseChatError produced invalid UTF-8: %q", apiErr.Message)
	}
}

func TestPlanQueriesRequestContract(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Method != http.MethodPost {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer contract-secret" {
			t.Errorf("Authorization = %q", got)
		}
		if got := r.Header.Get("User-Agent"); got != "foundation-news/1.0" {
			t.Errorf("User-Agent = %q", got)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		if body["model"] != "deepseek-chat" || body["temperature"] != 0.2 || body["max_tokens"] != float64(1200) {
			t.Errorf("unexpected sampling/model fields: %v", body)
		}
		format, _ := body["response_format"].(map[string]any)
		if format == nil || format["type"] != "json_object" {
			t.Errorf("response_format = %v, want json_object", body["response_format"])
		}
		if body["stream"] == true || body["tools"] != nil {
			t.Errorf("unexpected stream or tools fields: %v", body)
		}
		messages, _ := body["messages"].([]any)
		if len(messages) != 2 {
			t.Fatalf("messages length = %d, want 2", len(messages))
		}
		first, _ := messages[0].(map[string]any)
		second, _ := messages[1].(map[string]any)
		if first["role"] != "system" || second["role"] != "user" {
			t.Errorf("unexpected roles: %v %v", first["role"], second["role"])
		}
		if _, ok := first["content"].(string); !ok {
			t.Errorf("system content should be plain string: %T", first["content"])
		}
		_ = json.NewEncoder(w).Encode(chatCompletionBody(`{"queries":["callable"]}`, "stop", 77))
	}))
	defer server.Close()

	rec := &aiRecorder{}
	client := NewClient(server.URL+"/v1/", "contract-secret", "deepseek-chat", 5*time.Second, rec)
	queries, err := client.PlanQueries(context.Background(), QueryPlanInput{RunID: "run-contract", CategoryName: "科技", MaxQueries: 2})
	if err != nil || len(queries) != 1 || queries[0] != "callable" {
		t.Fatalf("PlanQueries: queries=%v err=%v", queries, err)
	}
	if len(rec.calls) != 1 {
		t.Fatalf("recorded %d calls, want 1", len(rec.calls))
	}
	call := rec.calls[0]
	if !call.Success || call.Units != 77 || call.Operation != "plan_queries" || call.HTTPStatus != 200 || call.Model != "deepseek-chat" {
		t.Fatalf("unexpected recorded call: %+v", call)
	}
	if !json.Valid(call.RequestPayload) || !json.Valid(call.ResponsePayload) || strings.Contains(string(call.RequestPayload), "contract-secret") {
		t.Fatalf("invalid or leaked payload: req=%s resp=%s", call.RequestPayload, call.ResponsePayload)
	}
}

func TestSetAPIKeyUpdatesBearerOnSubsequentCalls(t *testing.T) {
	var mu sync.Mutex
	var headers []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		headers = append(headers, r.Header.Get("Authorization"))
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(chatCompletionBody(`{"queries":["ok"]}`, "stop", 10))
	}))
	defer server.Close()

	rec := &aiRecorder{}
	client := NewClient(server.URL, "first-key", "deepseek-chat", 5*time.Second, rec)
	if _, err := client.PlanQueries(context.Background(), QueryPlanInput{MaxQueries: 1}); err != nil {
		t.Fatalf("first call: %v", err)
	}
	client.SetAPIKey(" second-key ")
	if _, err := client.PlanQueries(context.Background(), QueryPlanInput{MaxQueries: 1}); err != nil {
		t.Fatalf("second call: %v", err)
	}
	mu.Lock()
	gotHeaders := append([]string(nil), headers...)
	mu.Unlock()
	if len(gotHeaders) != 2 || gotHeaders[0] != "Bearer first-key" || gotHeaders[1] != "Bearer second-key" {
		t.Fatalf("unexpected Authorization headers: %v", gotHeaders)
	}

	client.SetAPIKey("")
	if client.Enabled() {
		t.Fatalf("client should be disabled after clearing key")
	}
	if _, err := client.PlanQueries(context.Background(), QueryPlanInput{MaxQueries: 1}); err == nil || !strings.Contains(err.Error(), "DEEPSEEK_API_KEY is not configured") {
		t.Fatalf("expected missing key error, got %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(headers) != 2 || len(rec.calls) != 2 {
		t.Fatalf("missing-key call should not hit HTTP or recorder: headers=%d calls=%d", len(headers), len(rec.calls))
	}
}

func TestConcurrentSetAPIKeyAndPlanQueries(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer token-") {
			t.Errorf("unexpected Authorization header: %q", r.Header.Get("Authorization"))
		}
		_ = json.NewEncoder(w).Encode(chatCompletionBody(`{"queries":["q"]}`, "stop", 3))
	}))
	defer server.Close()

	client := NewClient(server.URL, "token-initial", "deepseek-chat", 5*time.Second, nil)
	var wg sync.WaitGroup
	errs := make(chan error, 64)
	for i := 0; i < 4; i++ {
		id := i
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				client.SetAPIKey(fmt.Sprintf(" token-%d-%d ", id, j))
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				if _, err := client.PlanQueries(context.Background(), QueryPlanInput{MaxQueries: 1}); err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent PlanQueries failed: %v", err)
	}
}

func TestChatHTTPStatusRetryAndQuotaBranches(t *testing.T) {
	t.Run("408 retries then succeeds", func(t *testing.T) {
		httpCalls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			httpCalls++
			if httpCalls == 1 {
				w.WriteHeader(http.StatusRequestTimeout)
				_, _ = w.Write([]byte(`{"error":{"message":"slow down","code":"request_timeout"}}`))
				return
			}
			_ = json.NewEncoder(w).Encode(chatCompletionBody(`{"queries":["after-408"]}`, "stop", 21))
		}))
		defer server.Close()

		rec := &aiRecorder{}
		client := NewClient(server.URL, "k", "deepseek-chat", 5*time.Second, rec)
		queries, err := client.PlanQueries(context.Background(), QueryPlanInput{MaxQueries: 1})
		if err != nil || len(queries) != 1 || queries[0] != "after-408" {
			t.Fatalf("queries=%v err=%v", queries, err)
		}
		if httpCalls != 2 || len(rec.calls) != 2 || rec.calls[0].Success || rec.calls[0].HTTPStatus != 408 || rec.calls[0].ErrorCode != "request_timeout" || !rec.calls[1].Success {
			t.Fatalf("httpCalls=%d records=%+v", httpCalls, rec.calls)
		}
	})

	t.Run("402 quota is not retried", func(t *testing.T) {
		httpCalls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			httpCalls++
			w.WriteHeader(http.StatusPaymentRequired)
			_, _ = w.Write([]byte(`{"error":{"message":"insufficient balance","code":"insufficient_quota"}}`))
		}))
		defer server.Close()

		rec := &aiRecorder{}
		client := NewClient(server.URL, "k", "deepseek-chat", 5*time.Second, rec)
		_, err := client.PlanQueries(context.Background(), QueryPlanInput{RunID: "run-402", MaxQueries: 1})
		apiErr, ok := provider.AsAPIError(err)
		if !ok || apiErr.HTTPStatus != 402 || !apiErr.Quota || apiErr.Retryable {
			t.Fatalf("expected quota APIError, got %v", err)
		}
		if httpCalls != 1 || len(rec.calls) != 1 || rec.calls[0].Success || rec.calls[0].HTTPStatus != 402 {
			t.Fatalf("httpCalls=%d records=%+v", httpCalls, rec.calls)
		}
	})
}

func TestTotalTokensFallsBackToPromptAndCompletion(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": `{"queries":["q"]}`}, "finish_reason": "stop"}},
			"usage":   map[string]any{"prompt_tokens": 40, "completion_tokens": 12},
		})
	}))
	defer server.Close()

	rec := &aiRecorder{}
	client := NewClient(server.URL, "k", "deepseek-chat", 5*time.Second, rec)
	if _, err := client.PlanQueries(context.Background(), QueryPlanInput{MaxQueries: 1}); err != nil {
		t.Fatalf("PlanQueries: %v", err)
	}
	if len(rec.calls) != 1 || rec.calls[0].Units != 52 {
		t.Fatalf("expected Units=52 fallback, got %+v", rec.calls)
	}
}

func TestRunToolLoopWithCallableRoundTripsToolCallsAndReasoning(t *testing.T) {
	type wireMessage struct {
		Role             string `json:"role"`
		Content          any    `json:"content"`
		ReasoningContent string `json:"reasoning_content"`
		ToolCallID       string `json:"tool_call_id"`
		ToolCalls        []struct {
			ID       string `json:"id"`
			Type     string `json:"type"`
			Function struct {
				Name      string `json:"name"`
				Arguments string `json:"arguments"`
			} `json:"function"`
		} `json:"tool_calls"`
	}
	type wireRequest struct {
		Model          string           `json:"model"`
		Messages       []wireMessage    `json:"messages"`
		Tools          []map[string]any `json:"tools"`
		ResponseFormat map[string]any   `json:"response_format"`
	}
	var mu sync.Mutex
	var requests []wireRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req wireRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
		}
		mu.Lock()
		requests = append(requests, req)
		round := len(requests)
		mu.Unlock()
		if round == 1 {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{
						"role":              "assistant",
						"content":           nil,
						"reasoning_content": "先查一下",
						"tool_calls": []map[string]any{{
							"id": "call_1", "type": "function",
							"function": map[string]any{"name": "search_web", "arguments": `{"query":"callable"}`},
						}},
					},
					"finish_reason": "tool_calls",
				}},
				"usage": map[string]any{"total_tokens": 15},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(chatCompletionBody("最终总结", "stop", 9))
	}))
	defer server.Close()

	rec := &aiRecorder{}
	client := NewClient(server.URL, "tool-key", "deepseek-chat", 5*time.Second, rec)
	var gotArgs string
	res, err := client.RunToolLoop(context.Background(), ToolLoopInput{
		RunID: "run-tools", Operation: "agent_search_tool", System: "sys", User: "user",
		Tools: []ToolSpec{simpleToolSpec("search_web")},
	}, func(ctx context.Context, call ToolCall) (string, error) {
		gotArgs = call.Function.Name + ":" + call.Function.Arguments
		return "RESULT:callable", nil
	})
	if err != nil {
		t.Fatalf("RunToolLoop: %v", err)
	}
	if res.Rounds != 2 || res.ExecutedCalls != 1 || res.FinalContent != "最终总结" {
		t.Fatalf("unexpected loop result: %+v", res)
	}
	if gotArgs != `search_web:{"query":"callable"}` {
		t.Fatalf("unexpected tool call: %q", gotArgs)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 2 {
		t.Fatalf("recorded %d requests, want 2", len(requests))
	}
	first := requests[0]
	if first.Model != "deepseek-chat" || len(first.Tools) != 1 || first.ResponseFormat != nil {
		t.Fatalf("unexpected first request envelope: %+v", first)
	}
	fn, _ := first.Tools[0]["function"].(map[string]any)
	if first.Tools[0]["type"] != "function" || fn["name"] != "search_web" {
		t.Fatalf("unexpected tools payload: %+v", first.Tools)
	}
	second := requests[1]
	var assistant, toolMsg *wireMessage
	for i := range second.Messages {
		switch second.Messages[i].Role {
		case "assistant":
			assistant = &second.Messages[i]
		case "tool":
			toolMsg = &second.Messages[i]
		}
	}
	if assistant == nil || toolMsg == nil {
		t.Fatalf("second request missing assistant/tool messages: %+v", second.Messages)
	}
	if assistant.ReasoningContent != "先查一下" || len(assistant.ToolCalls) != 1 || assistant.ToolCalls[0].ID != "call_1" || assistant.ToolCalls[0].Function.Name != "search_web" || assistant.ToolCalls[0].Function.Arguments != `{"query":"callable"}` {
		t.Fatalf("assistant tool_calls/reasoning not round-tripped: %+v", assistant)
	}
	toolContent, _ := toolMsg.Content.(string)
	if toolMsg.ToolCallID != "call_1" || !strings.Contains(toolContent, "RESULT:callable") {
		t.Fatalf("tool result message not paired: %+v", toolMsg)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.calls) != 2 || !rec.calls[0].Success || rec.calls[0].Units != 15 || !rec.calls[1].Success || rec.calls[1].Units != 9 {
		t.Fatalf("unexpected recorded calls: %+v", rec.calls)
	}
	if rec.calls[0].Operation != "agent_search_tool" || rec.calls[0].RunID != "run-tools" {
		t.Fatalf("unexpected recorded metadata: %+v", rec.calls[0])
	}
	if strings.Contains(string(rec.calls[1].RequestPayload), "tool-key") {
		t.Fatalf("api key leaked into recorded request payload")
	}
}
