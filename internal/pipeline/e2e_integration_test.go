package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/great-magician-01/foundation/internal/ai"
	"github.com/great-magician-01/foundation/internal/cloud"
	"github.com/great-magician-01/foundation/internal/config"
	"github.com/great-magician-01/foundation/internal/model"
	"github.com/great-magician-01/foundation/internal/provider"
	"github.com/great-magician-01/foundation/internal/service"
	"github.com/great-magician-01/foundation/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/joho/godotenv"
)

func skipUnlessDBTests(t *testing.T) {
	t.Helper()
	if os.Getenv("FOUNDATION_DB_TESTS") != "1" {
		t.Skip("set FOUNDATION_DB_TESTS=1 to run PostgreSQL integration tests against an isolated schema")
	}
}

func TestPipelineEndToEndWithIsolatedSchema(t *testing.T) {
	skipUnlessDBTests(t)
	if os.Getenv("DB_HOST") == "" {
		_ = godotenv.Load("../../.env")
	}
	if os.Getenv("DB_HOST") == "" {
		t.Skip("no database configuration available")
	}
	schema := fmt.Sprintf("foundation_it_%d", time.Now().UnixNano())
	t.Setenv("DB_SCHEMA", schema)
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	ctx := context.Background()
	st, err := store.Open(ctx, cfg.DSN(), cfg.DB.Schema)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() {
		st.Close()
		conn, err := pgx.Connect(context.Background(), cfg.DSN())
		if err == nil {
			_, _ = conn.Exec(context.Background(), `DROP SCHEMA IF EXISTS "`+schema+`" CASCADE`)
			_ = conn.Close(context.Background())
		}
	}()
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if err := st.EnsureDefaults(ctx, model.Settings{ScheduleCron: "0 7 * * *", Timezone: "Asia/Shanghai", LookbackHours: 72, FollowPullLimit: 20}, []model.Category{
		{ID: model.SectionAI, Name: "人工智能", Description: "AI 新闻", Enabled: true, SortOrder: 1, FocusAreas: []string{"大模型", "AI Agent"}, MaxQueries: 2, MaxResultsPerQuery: 3, MaxItems: 2, MaxFetches: 2},
		{ID: model.SectionACG, Name: "ACG 动态", Description: "ACG 新闻", Enabled: true, SortOrder: 2, FocusAreas: []string{"动画", "游戏"}, MaxQueries: 2, MaxResultsPerQuery: 3, MaxItems: 2, MaxFetches: 2},
	}); err != nil {
		t.Fatalf("EnsureDefaults: %v", err)
	}

	// Fake search / model backend.
	modelCalls := 0
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/usage":
			_ = json.NewEncoder(w).Encode(map[string]any{"key": map[string]any{"usage": 10, "limit": 100}, "account": map[string]any{"current_plan": "Researcher", "plan_limit": 100, "plan_usage": 10}})
		case "/search":
			var body struct {
				Query string `json:"query"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			title := "测试搜索结果：" + TruncateRunes(body.Query, 30)
			_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{{"title": title, "url": "https://news.example/article-1", "content": "搜索摘要内容", "score": 0.9, "published_date": "2026-12-26"}}})
		case "/extract":
			_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{{"url": "https://news.example/article-1", "raw_content": "# 测试正文\n\n这是用于集成测试的来源正文内容。"}}})
		case "/chat/completions":
			modelCalls++
			var req struct {
				Tools    []map[string]any `json:"tools"`
				Messages []fakeChatMsg    `json:"messages"`
			}
			body, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(body, &req)
			user := ""
			for _, m := range req.Messages {
				if m.Role == "user" {
					user = m.Content
				}
			}
			if len(req.Tools) > 0 {
				if hasToolResultMessage(req.Messages) {
					writeFakeChatText(w, "已完成中英文及多方向检索覆盖。")
					return
				}
				writeFakeToolCalls(w, []map[string]any{fakeFunctionCall("call_e2e_1", "search_web", `{"query":"测试新闻与官方动态","language":"zh"}`)})
				return
			}
			if strings.Contains(user, "【候选卡片】") {
				writeFakeChatText(w, `{"brief_markdown":"今日分类简报 [S1]","events":[{"title":"测试新闻事件","summary":"测试摘要","event_key":"test-event","importance":3,"sources":["S1"]}]}`)
				return
			}
			if strings.Contains(user, "【本次需要整理的事件】") {
				writeFakeChatText(w, fakeDetailItemsJSON(user, "测试新闻事件"))
				return
			}
			var content string
			switch {
			case strings.Contains(user, "请生成最多") || strings.HasPrefix(user, "分类："):
				content = `{"queries":["测试查询一 2026-12-26","测试查询二 2026-12-26"]}`
			case strings.Contains(user, "用户划词原文"):
				content = `{"brief_markdown":"关注主题发现新进展 [S1]","items":[{"title":"关注主题新进展","summary":"来自关注任务的摘要","detail_markdown":"关注主题的详细整理 [S1]","event_key":"follow-progress","importance":4,"sources":["S1"]}]}`
			default:
				content = `{"brief_markdown":"今日分类简报 [S1]","items":[{"title":"测试新闻事件","summary":"测试摘要","detail_markdown":"测试详细整理 [S1]","event_key":"test-event","importance":3,"sources":["S1"]}]}`
			}
			writeFakeChatText(w, content)
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()

	// Fake Front-line backend capturing cloud contract calls.
	var cloudMu sync.Mutex
	var uploads []model.EditionPayload
	var publishCount, ackCount int
	var ackBody model.FollowResult
	cloudServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer cloud-token" {
			t.Errorf("bad cloud auth on %s", r.URL.Path)
		}
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/api/internal/v1/follow-runs/pull":
			_ = json.NewEncoder(w).Encode(map[string]any{"runs": []map[string]any{{"follow_run_id": "fr-e2e-1", "follow_up_id": "fu-e2e-1", "mode": "continuous", "selected_text": "关注测试主题", "note": "看实验结果", "target_edition_date": "2026-12-26", "history": []string{"之前的结果"}}}})
		case "/api/internal/v1/editions/upload":
			var p model.EditionPayload
			if err := json.Unmarshal(body, &p); err != nil {
				t.Errorf("decode cloud upload: %v", err)
			}
			cloudMu.Lock()
			uploads = append(uploads, p)
			cloudMu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "draft"})
		case "/api/internal/v1/editions/publish":
			cloudMu.Lock()
			publishCount++
			cloudMu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/api/internal/v1/follow-runs/ack":
			var a model.FollowResult
			_ = json.Unmarshal(body, &a)
			cloudMu.Lock()
			ackCount++
			ackBody = a
			cloudMu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer cloudServer.Close()

	router := provider.NewRouter(provider.RouterOptions{
		TavilyAPIKey: "tavily-key", TavilyBaseURL: backend.URL,
		DeepSeekAPIKey: "deepseek-key", DeepSeekBaseURL: backend.URL,
		Timeout: 5 * time.Second, Recorder: st, UsageSink: st, Retry: provider.RetryPolicy{MaxAttempts: 2, BaseDelay: time.Millisecond, MaxDelay: 5 * time.Millisecond},
	})
	aiClient := ai.NewClient(backend.URL, "deepseek-key", "deepseek-chat", 5*time.Second, st)
	cloudClient := cloud.NewClient(cloudServer.URL, "cloud-token", 5*time.Second)
	runner := NewRunner(st, router, aiClient, cloudClient, nil, cfg.Location)
	run, err := st.CreateRun(ctx, model.DailyRun{ID: uuid.NewString(), EditionDate: "2026-12-26", Trigger: model.TriggerManual, GenerationID: uuid.NewString()})
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	if err := runner.Execute(ctx, run); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	finished, err := st.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if finished.Status != model.RunSucceeded {
		t.Fatalf("run status = %s, failure = %s", finished.Status, finished.FailureSummary)
	}
	stages, err := st.GetRunStages(ctx, run.ID)
	if err != nil || len(stages) != 6 {
		t.Fatalf("stages = %d, err=%v", len(stages), err)
	}
	for _, s := range stages {
		if s.Status != "completed" {
			t.Fatalf("stage %s status = %s (%s)", s.Stage, s.Status, s.ErrorSummary)
		}
	}
	snap, err := st.GetEditionSnapshot(ctx, "2026-12-26")
	if err != nil || snap == nil {
		t.Fatalf("snapshot: %v err=%v", snap, err)
	}
	if snap.ItemCount != 3 || snap.AICount != 1 || snap.ACGCount != 1 || snap.FollowCount != 1 || snap.SourceCount != 3 {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
	if snap.Status != "draft" {
		t.Fatalf("version status before cloud sync = %s, want draft", snap.Status)
	}
	task, err := st.GetFollowTask(ctx, "fr-e2e-1")
	if err != nil || task.Status != model.FollowCompleted || task.ResultItemKey == "" {
		t.Fatalf("follow task: %+v err=%v", task, err)
	}
	if task.AckStatus != "pending" {
		t.Fatalf("follow ack status before sync = %s, want pending", task.AckStatus)
	}
	stats, _ := st.SyncStats(ctx)
	if stats.Pending != 1 || stats.Sent != 0 || stats.Failed != 0 {
		t.Fatalf("outbox before sync: %+v", stats)
	}

	worker := service.NewOutboxWorker(st, cloudClient, nil, time.Millisecond)
	n, err := worker.ProcessOnce(ctx)
	if err != nil {
		t.Fatalf("ProcessOnce: %v", err)
	}
	if n != 3 {
		t.Fatalf("processed %d outbox messages, want 3 (upload/publish/ack)", n)
	}
	cloudMu.Lock()
	if len(uploads) != 1 || publishCount != 1 || ackCount != 1 {
		t.Fatalf("cloud calls upload=%d publish=%d ack=%d", len(uploads), publishCount, ackCount)
	}
	upload := uploads[0]
	ack := ackBody
	cloudMu.Unlock()
	if len(upload.Sections) != 3 {
		t.Fatalf("uploaded sections = %d, want 3", len(upload.Sections))
	}
	if ack.FollowRunID != "fr-e2e-1" || ack.Status != model.FollowCompleted || ack.ResultItemKey != task.ResultItemKey {
		t.Fatalf("unexpected ack: %+v (task result key %s)", ack, task.ResultItemKey)
	}
	snapAfter, _ := st.GetEditionSnapshot(ctx, "2026-12-26")
	if snapAfter == nil || snapAfter.Status != "published" || snapAfter.PublishedAt == nil {
		t.Fatalf("version not published: %+v", snapAfter)
	}
	taskAfter, _ := st.GetFollowTask(ctx, "fr-e2e-1")
	if taskAfter.AckStatus != "acked" {
		t.Fatalf("follow ack status after sync = %s", taskAfter.AckStatus)
	}
	stats, _ = st.SyncStats(ctx)
	if stats.Pending != 0 || stats.Sent != 3 || stats.Failed != 0 {
		t.Fatalf("outbox after sync: %+v", stats)
	}
	runs, err := st.ListRuns(ctx, 5)
	if err != nil || len(runs) != 1 || runs[0].ItemCount != 3 || runs[0].SyncStatus != "sent" {
		t.Fatalf("runs after sync: %+v err=%v", runs, err)
	}
	if modelCalls == 0 {
		t.Fatalf("expected model calls")
	}
}
