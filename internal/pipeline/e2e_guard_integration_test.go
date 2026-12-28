package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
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

func openGuardPipelineIT(t *testing.T) (*store.Store, config.Config) {
	t.Helper()
	if os.Getenv("FOUNDATION_DB_TESTS") != "1" {
		t.Skip("set FOUNDATION_DB_TESTS=1")
	}
	_ = godotenv.Load("../../.env")
	if os.Getenv("DB_HOST") == "" {
		t.Skip("no DB config")
	}
	schema := fmt.Sprintf("foundation_guard_it_%d", time.Now().UnixNano())
	t.Setenv("DB_SCHEMA", schema)
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	st, err := store.Open(ctx, cfg.DSN(), cfg.DB.Schema)
	if err != nil {
		t.Fatal(err)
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
		t.Fatal(err)
	}
	cats := []model.Category{
		{ID: model.SectionAI, Name: "人工智能", Enabled: true, SortOrder: 1, FocusAreas: []string{"AI"}, MaxQueries: 1, MaxResultsPerQuery: 3, MaxItems: 3, MaxFetches: 3},
		{ID: model.SectionACG, Name: "ACG 动态", Enabled: true, SortOrder: 2, FocusAreas: []string{"ACG"}, MaxQueries: 1, MaxResultsPerQuery: 3, MaxItems: 3, MaxFetches: 3},
	}
	if err := st.EnsureDefaults(ctx, model.Settings{ScheduleCron: "0 7 * * *", Timezone: cfg.Timezone, LookbackHours: 72, FollowPullLimit: 20}, cats); err != nil {
		t.Fatal(err)
	}
	return st, cfg
}

func TestFailedRerunDoesNotPublishOverGoodEditionWithIsolatedSchema(t *testing.T) {
	st, cfg := openGuardPipelineIT(t)
	ctx := context.Background()
	var searchFail atomic.Bool
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/usage":
			_ = json.NewEncoder(w).Encode(map[string]any{"key": map[string]any{"usage": 1, "limit": 100}})
		case "/search":
			if searchFail.Load() {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":"search service unavailable"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{{"title": "src", "url": "https://news.example/good", "content": "snippet"}}})
		case "/extract":
			_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{{"url": "https://news.example/good", "raw_content": "full verified content"}}})
		case "/chat/completions":
			var req struct {
				Tools    []map[string]any `json:"tools"`
				Messages []fakeChatMsg    `json:"messages"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			user := ""
			for _, m := range req.Messages {
				if m.Role == "user" {
					user = m.Content
				}
			}
			if len(req.Tools) > 0 {
				if hasToolResultMessage(req.Messages) {
					writeFakeChatText(w, "检索结束")
					return
				}
				writeFakeToolCalls(w, []map[string]any{fakeFunctionCall("call_guard_1", "search_web", `{"query":"测试查询"}`)})
				return
			}
			if strings.Contains(user, "【候选卡片】") {
				writeFakeChatText(w, `{"brief_markdown":"简报 [S1]","events":[{"title":"有效新闻","summary":"s","event_key":"ev","importance":3,"sources":["S1"]}]}`)
				return
			}
			if strings.Contains(user, "【本次需要整理的事件】") {
				writeFakeChatText(w, fakeDetailItemsJSON(user, "有效新闻"))
				return
			}
			content := `{"brief_markdown":"简报 [S1]","items":[{"title":"有效新闻","summary":"s","detail_markdown":"d [S1]","event_key":"ev","importance":3,"sources":["S1"]}]}`
			if strings.Contains(user, "请生成最多") || strings.HasPrefix(user, "分类：") {
				content = `{"queries":["测试查询"]}`
			}
			writeFakeChatText(w, content)
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()

	var mu sync.Mutex
	var cloudPublishes, cloudUploads []string
	fakeCloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/internal/v1/follow-runs/pull":
			_, _ = w.Write([]byte(`{"runs":[]}`))
		case "/api/internal/v1/editions/upload":
			var p model.EditionPayload
			_ = json.NewDecoder(r.Body).Decode(&p)
			mu.Lock()
			cloudUploads = append(cloudUploads, p.GenerationID)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/api/internal/v1/editions/publish":
			var p model.EditionPublishPayload
			_ = json.NewDecoder(r.Body).Decode(&p)
			mu.Lock()
			cloudPublishes = append(cloudPublishes, p.GenerationID)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/api/internal/v1/follow-runs/ack":
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer fakeCloud.Close()

	router := provider.NewRouter(provider.RouterOptions{TavilyAPIKey: "tv", TavilyBaseURL: backend.URL, Timeout: 3 * time.Second, Retry: provider.RetryPolicy{MaxAttempts: 1}})
	aiClient := ai.NewClient(backend.URL, "ds", "deepseek-chat", 3*time.Second, st)
	cloudClient := cloud.NewClient(fakeCloud.URL, "ctok", 3*time.Second)
	runner := NewRunner(st, router, aiClient, cloudClient, nil, cfg.Location)
	outbox := service.NewOutboxWorker(st, cloudClient, nil, time.Millisecond, 3*time.Second)

	date := "2026-12-26"
	r1, err := st.CreateRun(ctx, model.DailyRun{ID: uuid.NewString(), EditionDate: date, Trigger: model.TriggerScheduled, GenerationID: uuid.NewString()})
	if err != nil {
		t.Fatal(err)
	}
	if err := runner.Execute(ctx, r1); err != nil {
		t.Fatal(err)
	}
	if _, err := outbox.ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}
	snap1, _ := st.GetEditionSnapshot(ctx, date)
	if snap1 == nil || snap1.ItemCount == 0 || snap1.Status != "published" {
		t.Fatalf("expected good published baseline, got %+v", snap1)
	}

	searchFail.Store(true)
	r2, err := st.CreateRun(ctx, model.DailyRun{ID: uuid.NewString(), EditionDate: date, Trigger: model.TriggerManual, GenerationID: uuid.NewString()})
	if err != nil {
		t.Fatal(err)
	}
	if err := runner.Execute(ctx, r2); err != nil {
		t.Fatal(err)
	}
	if n, err := outbox.ProcessOnce(ctx); err != nil || n != 0 {
		t.Fatalf("expected 0 outbox messages processed after failed run, got n=%d err=%v", n, err)
	}
	fin2, _ := st.GetRun(ctx, r2.ID)
	snap2, _ := st.GetEditionSnapshot(ctx, date)
	mu.Lock()
	pubCount, upCount := len(cloudPublishes), len(cloudUploads)
	mu.Unlock()
	if fin2.Status != model.RunFailed {
		t.Fatalf("expected run2 failed, got %s", fin2.Status)
	}
	if pubCount != 1 || upCount != 1 {
		t.Fatalf("failed run must not upload/publish: uploads=%d publishes=%d", upCount, pubCount)
	}
	if snap2.ID != r1.GenerationID || snap2.ItemCount != snap1.ItemCount || snap2.Status != "published" {
		t.Fatalf("failed run replaced good snapshot: %+v vs %+v", snap2, snap1)
	}

	// Offline-only mode must also keep the good snapshot.
	cloudClient.Configure("", "")
	date2 := "2026-12-27"
	searchFail.Store(false)
	o1, _ := st.CreateRun(ctx, model.DailyRun{ID: uuid.NewString(), EditionDate: date2, Trigger: model.TriggerManual, GenerationID: uuid.NewString()})
	if err := runner.Execute(ctx, o1); err != nil {
		t.Fatal(err)
	}
	os1, _ := st.GetEditionSnapshot(ctx, date2)
	searchFail.Store(true)
	o2, _ := st.CreateRun(ctx, model.DailyRun{ID: uuid.NewString(), EditionDate: date2, Trigger: model.TriggerManual, GenerationID: uuid.NewString()})
	if err := runner.Execute(ctx, o2); err != nil {
		t.Fatal(err)
	}
	os2, _ := st.GetEditionSnapshot(ctx, date2)
	if os1 == nil || os2 == nil || os2.ID != os1.ID || os2.ItemCount != os1.ItemCount {
		t.Fatalf("offline failed rerun replaced good snapshot: %+v vs %+v", os2, os1)
	}
}

func TestOutboxWorkerSkipsSupersededPublishWithIsolatedSchema(t *testing.T) {
	st, _ := openGuardPipelineIT(t)
	ctx := context.Background()

	var mu sync.Mutex
	var publishSeq []string
	fakeCloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/internal/v1/editions/publish" {
			var p model.EditionPublishPayload
			_ = json.NewDecoder(r.Body).Decode(&p)
			mu.Lock()
			publishSeq = append(publishSeq, p.GenerationID)
			mu.Unlock()
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer fakeCloud.Close()
	cc := cloud.NewClient(fakeCloud.URL, "tok", 3*time.Second)
	worker := service.NewOutboxWorker(st, cc, nil, time.Millisecond, 3*time.Second)

	date := "2026-12-25"
	mkRun := func() model.DailyRun {
		r, err := st.CreateRun(ctx, model.DailyRun{ID: uuid.NewString(), EditionDate: date, Trigger: model.TriggerManual, GenerationID: uuid.NewString()})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	mkPayload := func(gen string, key string) model.EditionPayload {
		return model.EditionPayload{GenerationID: gen, EditionDate: date, Sections: []model.GeneratedSection{{
			Kind: "ai", Status: model.SectionReady, BriefMarkdown: "b",
			Items: []model.GeneratedItem{{ClientItemKey: key, Title: "t", DetailMarkdown: "d"}},
		}}}
	}

	r1 := mkRun()
	if err := st.SaveEditionDraft(ctx, r1, mkPayload(r1.GenerationID, "g1_item"), "h1", true); err != nil {
		t.Fatal(err)
	}
	// Simulate U1 upload failure via worker? Put U1 into backoff directly to create a clean delayed-retry setup.
	b1, _ := st.ClaimOutbox(ctx, 10)
	if err := st.MarkOutboxRetry(ctx, b1[0], "temporary timeout", time.Now().Add(200*time.Millisecond), false); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishRun(ctx, r1.ID, model.RunSucceeded, ""); err != nil {
		t.Fatal(err)
	}

	r2 := mkRun()
	if err := st.SaveEditionDraft(ctx, r2, mkPayload(r2.GenerationID, "g2_item"), "h2", true); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishRun(ctx, r2.ID, model.RunSucceeded, ""); err != nil {
		t.Fatal(err)
	}
	// Process due messages -> G2 upload + publish completes before G1's backoff expires.
	if _, err := worker.ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}
	// Now wait for U1's retry backoff to expire naturally and let worker process it.
	time.Sleep(250 * time.Millisecond)
	if _, err := worker.ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	gotSeq := append([]string(nil), publishSeq...)
	mu.Unlock()
	if len(gotSeq) != 1 || gotSeq[0] != r2.GenerationID {
		t.Fatalf("expected only G2 to be published remotely, got publish sequence %v (G1=%s)", gotSeq, r1.GenerationID)
	}
	snap, _ := st.GetEditionSnapshot(ctx, date)
	if snap == nil || snap.ID != r2.GenerationID {
		t.Fatalf("local current version not G2: %+v", snap)
	}
}
