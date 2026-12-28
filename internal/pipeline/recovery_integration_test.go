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

func setupRecoveryIsolatedSchema(t *testing.T, categories []model.Category) (context.Context, *store.Store, config.Config) {
	t.Helper()
	skipUnlessDBTests(t)
	if os.Getenv("DB_HOST") == "" {
		_ = godotenv.Load("../../.env")
	}
	if os.Getenv("DB_HOST") == "" {
		t.Skip("no database configuration available")
	}
	schema := fmt.Sprintf("foundation_rec_it_%d", time.Now().UnixNano())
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
	t.Cleanup(func() {
		st.Close()
		conn, err := pgx.Connect(context.Background(), cfg.DSN())
		if err == nil {
			_, _ = conn.Exec(context.Background(), `DROP SCHEMA IF EXISTS "`+schema+`" CASCADE`)
			_ = conn.Close(context.Background())
		}
	})
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if err := st.EnsureDefaults(ctx, model.Settings{ScheduleCron: "0 7 * * *", Timezone: "UTC", LookbackHours: 72, FollowPullLimit: 20}, categories); err != nil {
		t.Fatalf("EnsureDefaults: %v", err)
	}
	return ctx, st, cfg
}

func newRecoveryRouter(st *store.Store, baseURL string) *provider.Router {
	return provider.NewRouter(provider.RouterOptions{
		TavilyAPIKey: "tavily-key", TavilyBaseURL: baseURL,
		Timeout: 5 * time.Second, Recorder: st, UsageSink: st,
		Retry: provider.RetryPolicy{MaxAttempts: 1, BaseDelay: time.Millisecond, MaxDelay: 5 * time.Millisecond},
	})
}

func containsFollowItem(payload model.EditionPayload, followRunID, itemKey string) bool {
	for _, sec := range payload.Sections {
		if sec.Kind != model.SectionFollow {
			continue
		}
		for _, it := range sec.Items {
			if it.FollowRunID != nil && *it.FollowRunID == followRunID {
				if itemKey == "" || it.ClientItemKey == itemKey {
					return true
				}
			}
		}
	}
	return false
}

func publishOutboxPayload(t *testing.T, ctx context.Context, st *store.Store, generationID string) model.EditionPublishPayload {
	t.Helper()
	msgs, err := st.ListOutboxForAggregate(ctx, generationID)
	if err != nil {
		t.Fatalf("ListOutboxForAggregate: %v", err)
	}
	for _, m := range msgs {
		if m.Kind == model.OutboxEditionPublish {
			var p model.EditionPublishPayload
			if err := json.Unmarshal(m.Payload, &p); err != nil {
				t.Fatalf("decode publish outbox payload: %v", err)
			}
			return p
		}
	}
	t.Fatalf("edition_publish outbox row not found for generation %s", generationID)
	return model.EditionPublishPayload{}
}

func TestFollowRedeliveryAndCarryForwardWithIsolatedSchema(t *testing.T) {
	ctx, st, _ := setupRecoveryIsolatedSchema(t, nil)
	editionDate := "2026-12-26"

	var mu sync.Mutex
	var uploads []model.EditionPayload
	var acks []model.FollowResult
	cloudServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/api/internal/v1/follow-runs/pull":
			// Subsequent pulls return empty: cloud no longer redelivers acknowledged tasks.
			_, _ = w.Write([]byte(`{"runs":[]}`))
		case "/api/internal/v1/editions/upload":
			var p model.EditionPayload
			if err := json.Unmarshal(body, &p); err != nil {
				t.Errorf("decode upload: %v", err)
			}
			mu.Lock()
			uploads = append(uploads, p)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"status":"draft"}`))
		case "/api/internal/v1/editions/publish":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/api/internal/v1/follow-runs/ack":
			var a model.FollowResult
			if err := json.Unmarshal(body, &a); err != nil {
				t.Errorf("decode ack: %v", err)
			}
			mu.Lock()
			acks = append(acks, a)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer cloudServer.Close()

	cloudClient := cloud.NewClient(cloudServer.URL, "cloud-token", 5*time.Second)
	runner := NewRunner(st, nil, nil, cloudClient, nil, time.UTC)

	// R1 generates follow result F locally but crashes before saving an edition.
	r1, err := st.CreateRun(ctx, model.DailyRun{ID: uuid.NewString(), EditionDate: editionDate, Trigger: model.TriggerManual, GenerationID: uuid.NewString()})
	if err != nil {
		t.Fatalf("CreateRun R1: %v", err)
	}
	followTask := model.FollowTask{
		FollowRunID: "fr-rec-carry-1", FollowUpID: "fu-rec-carry-1", Mode: model.FollowContinuous,
		TargetEditionDate: editionDate, SelectedText: "关注主题", Status: model.FollowPending, AckStatus: "pending",
	}
	if err := st.UpsertPulledFollowTasks(ctx, r1.ID, []model.FollowTask{followTask}); err != nil {
		t.Fatalf("UpsertPulledFollowTasks R1: %v", err)
	}
	itemKey := "follow_item_rec_carry_1"
	ackStatus := runner.ackStatusForCloud()
	if ackStatus != "pending" {
		t.Fatalf("ackStatusForCloud with cloud enabled = %s, want pending", ackStatus)
	}
	if err := st.SetFollowTaskProcessed(ctx, followTask.FollowRunID, model.FollowCompleted, itemKey, "", ackStatus); err != nil {
		t.Fatalf("SetFollowTaskProcessed R1: %v", err)
	}
	secPayload, _ := json.Marshal(model.GeneratedSection{
		Kind: model.SectionFollow, Status: model.SectionReady, BriefMarkdown: "关注简报 [S1]",
		Items: []model.GeneratedItem{{
			ClientItemKey: itemKey, Title: "关注结果条目", Summary: "摘要", DetailMarkdown: "详情 [S1]",
			EventKey: "follow-carry-evt", Importance: 4,
			Sources: []model.GeneratedSource{{SourceKey: "S1", Title: "来源", URL: "https://news.example/f1", NormalizedURL: "https://news.example/f1"}},
		}},
	})
	if err := st.SaveRunSection(ctx, model.RunSection{
		RunID: r1.ID, SectionKey: "follow:" + followTask.FollowRunID, Kind: model.SectionFollow,
		FollowRunID: followTask.FollowRunID, Status: "completed", Payload: secPayload,
	}); err != nil {
		t.Fatalf("SaveRunSection R1: %v", err)
	}
	if err := st.FinishRun(ctx, r1.ID, model.RunFailed, "模拟保存版本前失败"); err != nil {
		t.Fatalf("FinishRun R1: %v", err)
	}

	// R2 on the same date receives the redelivered task: already processed, so reuse result without regenerating.
	r2, err := st.CreateRun(ctx, model.DailyRun{ID: uuid.NewString(), EditionDate: editionDate, Trigger: model.TriggerManual, GenerationID: uuid.NewString()})
	if err != nil {
		t.Fatalf("CreateRun R2: %v", err)
	}
	if err := st.UpsertPulledFollowTasks(ctx, r2.ID, []model.FollowTask{followTask}); err != nil {
		t.Fatalf("UpsertPulledFollowTasks R2 redelivery: %v", err)
	}
	linked, err := st.ListFollowTasksForRun(ctx, r2.ID)
	if err != nil || len(linked) != 1 || linked[0].FollowRunID != followTask.FollowRunID {
		t.Fatalf("ListFollowTasksForRun R2 = %+v err=%v, want linked F", linked, err)
	}
	if linked[0].ProcessedAt == nil {
		t.Fatal("redelivered task should retain ProcessedAt so it is not paid/generated twice")
	}
	// Generate stage in R2 must not reset or regenerate an already-completed redelivered task.
	if err := runner.runGenerateStage(ctx, &r2); err != nil {
		t.Fatalf("runGenerateStage R2: %v", err)
	}
	taskAfterGen2, err := st.GetFollowTask(ctx, followTask.FollowRunID)
	if err != nil || taskAfterGen2.Status != model.FollowCompleted || taskAfterGen2.ProcessedAt == nil || taskAfterGen2.ResultItemKey != itemKey {
		t.Fatalf("redelivered completed task was altered by R2 generate stage: %+v err=%v", taskAfterGen2, err)
	}
	payload2, err := runner.buildEditionPayload(ctx, &r2)
	if err != nil {
		t.Fatalf("buildEditionPayload R2: %v", err)
	}
	if !containsFollowItem(payload2, followTask.FollowRunID, itemKey) {
		t.Fatalf("R2 payload missing carried redelivered follow item: %+v", payload2.Sections)
	}
	if err := runner.runSaveStage(ctx, &r2); err != nil {
		t.Fatalf("runSaveStage R2: %v", err)
	}
	worker := service.NewOutboxWorker(st, cloudClient, nil, time.Millisecond)
	n, err := worker.ProcessOnce(ctx)
	if err != nil || n != 3 {
		t.Fatalf("OutboxWorker ProcessOnce R2 = %d, %v; want 3 (upload/publish/ack)", n, err)
	}
	pub2 := publishOutboxPayload(t, ctx, st, r2.GenerationID)
	if len(pub2.FollowResults) != 1 || pub2.FollowResults[0].FollowRunID != followTask.FollowRunID {
		t.Fatalf("R2 publish payload FollowResults = %+v, want F", pub2.FollowResults)
	}
	mu.Lock()
	ackCountAfterR2 := len(acks)
	uploadCountAfterR2 := len(uploads)
	mu.Unlock()
	if ackCountAfterR2 != 1 || uploadCountAfterR2 != 1 {
		t.Fatalf("cloud HTTP calls after R2: uploads=%d acks=%d, want 1/1", uploadCountAfterR2, ackCountAfterR2)
	}
	taskAfterR2, err := st.GetFollowTask(ctx, followTask.FollowRunID)
	if err != nil || taskAfterR2.AckStatus != "acked" {
		t.Fatalf("F ack_status after R2 = %+v err=%v, want acked", taskAfterR2, err)
	}
	if err := st.FinishRun(ctx, r2.ID, model.RunSucceeded, ""); err != nil {
		t.Fatalf("FinishRun R2: %v", err)
	}

	// R3 on the same date: cloud pull returns empty, but payload still carries forward F while publish acks nothing.
	r3, err := st.CreateRun(ctx, model.DailyRun{ID: uuid.NewString(), EditionDate: editionDate, Trigger: model.TriggerManual, GenerationID: uuid.NewString()})
	if err != nil {
		t.Fatalf("CreateRun R3: %v", err)
	}
	if err := runner.runPullStage(ctx, &r3); err != nil {
		t.Fatalf("runPullStage R3: %v", err)
	}
	linked3, err := st.ListFollowTasksForRun(ctx, r3.ID)
	if err != nil || len(linked3) != 0 {
		t.Fatalf("R3 should have no newly linked tasks after empty pull, got %+v err=%v", linked3, err)
	}
	payload3, err := runner.buildEditionPayload(ctx, &r3)
	if err != nil {
		t.Fatalf("buildEditionPayload R3: %v", err)
	}
	if !containsFollowItem(payload3, followTask.FollowRunID, itemKey) {
		t.Fatalf("R3 payload should carry forward confirmed F item from earlier edition version: %+v", payload3.Sections)
	}
	if err := runner.runSaveStage(ctx, &r3); err != nil {
		t.Fatalf("runSaveStage R3: %v", err)
	}
	n, err = worker.ProcessOnce(ctx)
	if err != nil || n != 2 {
		t.Fatalf("OutboxWorker ProcessOnce R3 = %d, %v; want 2 (upload/publish only, no ack)", n, err)
	}
	pub3 := publishOutboxPayload(t, ctx, st, r3.GenerationID)
	if len(pub3.FollowResults) != 0 {
		t.Fatalf("R3 publish payload FollowResults should be empty for acked task, got %+v", pub3.FollowResults)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(acks) != 1 || len(uploads) != 2 {
		t.Fatalf("cloud calls after R3: uploads=%d acks=%d, want 2 uploads and still 1 ack", len(uploads), len(acks))
	}
	if !containsFollowItem(uploads[1], followTask.FollowRunID, itemKey) {
		t.Fatalf("R3 uploaded edition should still include carried F item: %+v", uploads[1].Sections)
	}
}

func TestFetchResumeRespectsMaxFetchesWithIsolatedSchema(t *testing.T) {
	ctx, st, _ := setupRecoveryIsolatedSchema(t, []model.Category{
		{ID: model.SectionAI, Name: "人工智能", Description: "AI", Enabled: true, SortOrder: 1, FocusAreas: []string{"模型"}, MaxQueries: 1, MaxResultsPerQuery: 8, MaxItems: 2, MaxFetches: 5},
	})

	var mu sync.Mutex
	var fetchedURLs []string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/usage":
			_ = json.NewEncoder(w).Encode(map[string]any{"key": map[string]any{"usage": 1, "limit": 100}})
		case "/extract":
			body, _ := io.ReadAll(r.Body)
			var req struct {
				URLs []string `json:"urls"`
			}
			_ = json.Unmarshal(body, &req)
			url := ""
			if len(req.URLs) > 0 {
				url = req.URLs[0]
			}
			mu.Lock()
			fetchedURLs = append(fetchedURLs, url)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{{"url": url, "raw_content": "# 正文\n\n恢复后抓取的完整正文内容"}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()

	router := newRecoveryRouter(st, backend.URL)
	runner := NewRunner(st, router, nil, nil, nil, time.UTC)
	run, err := st.CreateRun(ctx, model.DailyRun{ID: uuid.NewString(), EditionDate: "2026-12-26", Trigger: model.TriggerManual, GenerationID: uuid.NewString()})
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}

	candidates := make([]model.Candidate, 0, 8)
	for i := 0; i < 8; i++ {
		u := fmt.Sprintf("https://news.example/fetch-item-%d", i)
		candidates = append(candidates, model.Candidate{
			ID: uuid.NewString(), RunID: run.ID, SectionKind: model.SectionAI, QueryHash: "qh",
			URL: u, NormalizedURL: u, URLHash: URLHash(u), Title: fmt.Sprintf("候选 %d", i),
			Snippet: "摘要", Summary: "摘要", Provider: "tavily",
		})
	}
	if _, err := st.InsertCandidates(ctx, run.ID, candidates); err != nil {
		t.Fatalf("InsertCandidates: %v", err)
	}
	stored, err := st.ListCandidates(ctx, run.ID)
	if err != nil || len(stored) != 8 {
		t.Fatalf("ListCandidates = %d err=%v", len(stored), err)
	}
	// Simulate a crash mid-fetch: 5 candidates already selected, 3 of them already fetched.
	selectedIDs := make([]string, 0, 5)
	for i := 0; i < 5; i++ {
		selectedIDs = append(selectedIDs, stored[i].ID)
	}
	if err := st.MarkCandidatesSelected(ctx, selectedIDs); err != nil {
		t.Fatalf("MarkCandidatesSelected: %v", err)
	}
	for i := 0; i < 3; i++ {
		c := stored[i]
		if err := st.SaveCandidateArtifact(ctx, c.ID, model.SourceArtifact{
			ID: uuid.NewString(), NormalizedURL: c.NormalizedURL, URL: c.URL, URLHash: c.URLHash,
			Title: c.Title, ContentMarkdown: "崩溃前已抓取的完整正文", Summary: "摘要", ContentHash: HashString(c.URL + "body"), FetchStatus: "fetched",
		}, "fetched"); err != nil {
			t.Fatalf("pre-seed SaveCandidateArtifact %d: %v", i, err)
		}
	}
	mu.Lock()
	preHTTPFetches := len(fetchedURLs)
	mu.Unlock()
	if preHTTPFetches != 0 {
		t.Fatalf("pre-seed should not call HTTP fetch, got %d", preHTTPFetches)
	}

	// Resume fetch stage without marking it completed before the simulated crash.
	if err := runner.runFetchStage(ctx, &run); err != nil {
		t.Fatalf("runFetchStage resume: %v", err)
	}

	mu.Lock()
	gotFetchURLs := append([]string(nil), fetchedURLs...)
	mu.Unlock()
	if len(gotFetchURLs) != 2 {
		t.Fatalf("resume HTTP fetch calls = %d (%v), want 2 remaining selected URLs", len(gotFetchURLs), gotFetchURLs)
	}
	remainingSelected := map[string]bool{stored[3].URL: true, stored[4].URL: true}
	for _, u := range gotFetchURLs {
		if !remainingSelected[u] {
			t.Fatalf("resume fetched unexpected URL %q (all: %v); pre-fetched URLs must not be refetched", u, gotFetchURLs)
		}
	}

	after, err := st.ListCandidates(ctx, run.ID)
	if err != nil {
		t.Fatalf("ListCandidates after: %v", err)
	}
	fetchedCount, selectedCount := 0, 0
	fetchedDistinct := map[string]bool{}
	for _, c := range after {
		if c.FetchSelected {
			selectedCount++
		}
		if c.FetchStatus == "fetched" {
			fetchedCount++
			fetchedDistinct[c.NormalizedURL] = true
		}
	}
	if selectedCount != 5 || fetchedCount != 5 || len(fetchedDistinct) != 5 {
		t.Fatalf("final selected=%d fetched=%d distinctFetched=%d, want 5/5/5", selectedCount, fetchedCount, len(fetchedDistinct))
	}
}

func TestFailedGenerationRetriedOnResumeWithIsolatedSchema(t *testing.T) {
	ctx, st, _ := setupRecoveryIsolatedSchema(t, []model.Category{
		{ID: model.SectionAI, Name: "人工智能", Description: "AI", Enabled: true, SortOrder: 1, FocusAreas: []string{"模型"}, MaxQueries: 2, MaxResultsPerQuery: 3, MaxItems: 2, MaxFetches: 2},
		{ID: model.SectionACG, Name: "ACG 动态", Description: "ACG", Enabled: true, SortOrder: 2, FocusAreas: []string{"动画"}, MaxQueries: 2, MaxResultsPerQuery: 3, MaxItems: 2, MaxFetches: 2},
	})

	editionDate := time.Now().In(time.UTC).Format("2006-01-02")
	publishedAt := time.Now().In(time.UTC).Add(-time.Hour).Format(time.RFC3339)

	var mu sync.Mutex
	searchCalls, fetchCalls, aiGenCalls, acgGenCalls := 0, 0, 0, 0
	acgFail := true

	writeChat := func(w http.ResponseWriter, content string) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": content}, "finish_reason": "stop"}},
			"usage":   map[string]any{"total_tokens": 20},
		})
	}

	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/usage":
			_ = json.NewEncoder(w).Encode(map[string]any{"key": map[string]any{"usage": 1, "limit": 100}, "account": map[string]any{"current_plan": "Researcher", "plan_limit": 100, "plan_usage": 1}})
		case "/search":
			body, _ := io.ReadAll(r.Body)
			var req struct {
				Query string `json:"query"`
			}
			_ = json.Unmarshal(body, &req)
			mu.Lock()
			searchCalls++
			mu.Unlock()
			u := "https://news.example/q-" + ShortHash(req.Query, 10)
			_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{{
				"title": "搜索结果 " + req.Query, "url": u, "content": "搜索摘要正文内容", "score": 0.9, "published_date": publishedAt,
			}}})
		case "/extract":
			body, _ := io.ReadAll(r.Body)
			var req struct {
				URLs []string `json:"urls"`
			}
			_ = json.Unmarshal(body, &req)
			mu.Lock()
			fetchCalls++
			mu.Unlock()
			u := ""
			if len(req.URLs) > 0 {
				u = req.URLs[0]
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{{"url": u, "raw_content": "# 完整正文\n\n用于整理新闻事件的正文证据材料。"}}})
		case "/chat/completions":
			body, _ := io.ReadAll(r.Body)
			var req struct {
				Tools    []map[string]any `json:"tools"`
				Messages []fakeChatMsg    `json:"messages"`
			}
			_ = json.Unmarshal(body, &req)
			sys, user := "", ""
			for _, m := range req.Messages {
				if m.Role == "system" {
					sys += m.Content
				}
				if m.Role == "user" {
					user += m.Content
				}
			}
			if len(req.Tools) > 0 {
				if hasToolResultMessage(req.Messages) {
					writeChat(w, "分类检索完成")
					return
				}
				q := "测试AI检索查询"
				if strings.Contains(user, "分类：ACG 动态") {
					q = "测试ACG检索查询"
				}
				argsB, _ := json.Marshal(map[string]any{"query": q, "language": "zh"})
				writeFakeToolCalls(w, []map[string]any{fakeFunctionCall("call_rec_search", "search_web", string(argsB))})
				return
			}
			if strings.Contains(user, "【候选卡片】") {
				if strings.Contains(user, "目标分类：ACG 动态") {
					mu.Lock()
					acgGenCalls++
					fail := acgFail
					mu.Unlock()
					if fail {
						writeChat(w, "抱歉，这里不是 JSON 内容。")
						return
					}
					writeChat(w, `{"brief_markdown":"ACG 简报 [S1]","events":[{"title":"ACG 恢复事件","summary":"ACG 摘要","event_key":"acg-recovered","importance":3,"sources":["S1"]}]}`)
					return
				}
				mu.Lock()
				aiGenCalls++
				mu.Unlock()
				writeChat(w, `{"brief_markdown":"AI 简报 [S1]","events":[{"title":"AI 正常事件","summary":"AI 摘要","event_key":"ai-normal","importance":3,"sources":["S1"]}]}`)
				return
			}
			if strings.Contains(user, "【本次需要整理的事件】") {
				if strings.Contains(user, "目标分类：ACG 动态") {
					mu.Lock()
					acgGenCalls++
					fail := acgFail
					mu.Unlock()
					if fail {
						writeChat(w, "抱歉，这里也不是 JSON。")
						return
					}
					writeChat(w, fakeDetailItemsJSON(user, "ACG 恢复事件"))
					return
				}
				mu.Lock()
				aiGenCalls++
				mu.Unlock()
				writeChat(w, fakeDetailItemsJSON(user, "AI 正常事件"))
				return
			}
			if strings.Contains(sys, "研究助理") || strings.Contains(user, "\"queries\"") && strings.Contains(user, "查询词") {
				writeChat(w, `{"queries":["测试新闻查询一 `+editionDate+`","测试新闻查询二 `+editionDate+`"]}`)
				return
			}
			http.Error(w, "unexpected chat prompt", http.StatusBadRequest)
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()

	router := newRecoveryRouter(st, backend.URL)
	aiClient := ai.NewClient(backend.URL, "deepseek-key", "deepseek-chat", 5*time.Second, st)
	runner := NewRunner(st, router, aiClient, nil, nil, time.UTC)

	r1, err := st.CreateRun(ctx, model.DailyRun{ID: uuid.NewString(), EditionDate: editionDate, Trigger: model.TriggerManual, GenerationID: uuid.NewString()})
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	if err := st.MarkRunRunning(ctx, r1.ID); err != nil {
		t.Fatalf("MarkRunRunning: %v", err)
	}
	// Run stages through generate only, simulating an interruption before save ever persisted an edition.
	for _, step := range []func(context.Context, *model.DailyRun) error{
		runner.runPullStage, runner.runPlanStage, runner.runSearchStage, runner.runFetchStage, runner.runGenerateStage,
	} {
		if err := step(ctx, &r1); err != nil {
			t.Fatalf("initial stage %T: %v", step, err)
		}
	}
	if stStatus, exists, err := st.GetStageStatus(ctx, r1.ID, model.StageGen); err != nil || !exists || stStatus != "failed" {
		t.Fatalf("StageGen status after partial failure = %q exists=%v err=%v, want failed", stStatus, exists, err)
	}
	aiSec, err := st.GetRunSection(ctx, r1.ID, model.SectionAI)
	if err != nil || aiSec.Status != "completed" {
		t.Fatalf("AI section after first generate = %+v err=%v, want completed", aiSec, err)
	}
	acgSec, err := st.GetRunSection(ctx, r1.ID, model.SectionACG)
	if err != nil || acgSec.Status != "failed" {
		t.Fatalf("ACG section after first generate = %+v err=%v, want failed", acgSec, err)
	}
	mu.Lock()
	searchAfterFirst, fetchAfterFirst, aiGenAfterFirst, acgGenAfterFirst := searchCalls, fetchCalls, aiGenCalls, acgGenCalls
	mu.Unlock()
	if searchAfterFirst == 0 || aiGenAfterFirst == 0 || acgGenAfterFirst == 0 {
		t.Fatalf("expected first pass calls: search=%d aiGen=%d acgGen=%d", searchAfterFirst, aiGenAfterFirst, acgGenAfterFirst)
	}

	// Fix the model output and resume via Execute; save was never done so the run is still pending/running.
	mu.Lock()
	acgFail = false
	mu.Unlock()
	if err := runner.Execute(ctx, r1); err != nil {
		t.Fatalf("Execute resume: %v", err)
	}

	mu.Lock()
	searchAfterResume, fetchAfterResume, aiGenAfterResume, acgGenAfterResume := searchCalls, fetchCalls, aiGenCalls, acgGenCalls
	mu.Unlock()
	if searchAfterResume != searchAfterFirst {
		t.Fatalf("search HTTP calls increased on resume: before=%d after=%d", searchAfterFirst, searchAfterResume)
	}
	if fetchAfterResume != fetchAfterFirst {
		t.Fatalf("fetch HTTP calls increased on resume: before=%d after=%d", fetchAfterFirst, fetchAfterResume)
	}
	if aiGenAfterResume != aiGenAfterFirst {
		t.Fatalf("already-completed AI generate should be skipped: before=%d after=%d", aiGenAfterFirst, aiGenAfterResume)
	}
	if acgGenAfterResume <= acgGenAfterFirst {
		t.Fatalf("failed ACG generate was not retried: before=%d after=%d", acgGenAfterFirst, acgGenAfterResume)
	}
	finished, err := st.GetRun(ctx, r1.ID)
	if err != nil || finished.Status != model.RunSucceeded {
		t.Fatalf("final run = %+v err=%v, want succeeded", finished, err)
	}
	acgAfter, err := st.GetRunSection(ctx, r1.ID, model.SectionACG)
	if err != nil || acgAfter.Status != "completed" {
		t.Fatalf("ACG section after resume = %+v err=%v, want completed", acgAfter, err)
	}
	if stStatus, _, err := st.GetStageStatus(ctx, r1.ID, model.StageGen); err != nil || stStatus != "completed" {
		t.Fatalf("StageGen status after resume = %s err=%v, want completed", stStatus, err)
	}
}
