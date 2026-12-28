package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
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

func TestHTTPDashboardAndRunContractsWithIsolatedSchema(t *testing.T) {
	if os.Getenv("FOUNDATION_DB_TESTS") != "1" {
		t.Skip("set FOUNDATION_DB_TESTS=1")
	}
	_ = godotenv.Load("../../.env")
	if os.Getenv("DB_HOST") == "" {
		t.Skip("no DB config")
	}
	schema := fmt.Sprintf("foundation_it_http_%d", time.Now().UnixNano())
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
	cats := []model.Category{{ID: model.SectionAI, Name: "人工智能", Enabled: true, SortOrder: 1, FocusAreas: []string{"AI"}, MaxQueries: 2, MaxResultsPerQuery: 5, MaxItems: 5, MaxFetches: 5}}
	if err := st.EnsureDefaults(ctx, model.Settings{ScheduleCron: "0 7 * * *", Timezone: cfg.Timezone, LookbackHours: 72, FollowPullLimit: 50}, cats); err != nil {
		t.Fatal(err)
	}

	now := time.Now().In(cfg.Location)
	today := now.Format("2006-01-02")
	yesterday := now.AddDate(0, 0, -1).Format("2006-01-02")

	// Today's run created first and completed.
	rToday, err := st.CreateRun(ctx, model.DailyRun{ID: uuid.NewString(), EditionDate: today, Trigger: model.TriggerScheduled, GenerationID: uuid.NewString()})
	if err != nil {
		t.Fatal(err)
	}
	pToday := model.EditionPayload{Sections: []model.GeneratedSection{{
		Kind: "ai", Status: model.SectionPartial, BriefMarkdown: "b", ErrorSummary: "已过滤 1 条无来源输出",
		Items: []model.GeneratedItem{{ClientItemKey: "it1", Title: "t", DetailMarkdown: "d", Sources: []model.GeneratedSource{{SourceKey: "S1", URL: "https://example.com/a", Title: "s"}}}},
	}}}
	if err := st.SaveEditionDraft(ctx, rToday, pToday, "ht", true); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishRun(ctx, rToday.ID, model.RunPartial, "部分完成"); err != nil {
		t.Fatal(err)
	}
	// Partial run_section payload inside a completed table row.
	secPayload, _ := json.Marshal(model.GeneratedSection{Kind: "ai", Status: model.SectionPartial, BriefMarkdown: "部分简报", ErrorSummary: "已过滤 1 条", Items: []model.GeneratedItem{{ClientItemKey: "it1", Title: "t"}}})
	if err := st.SaveRunSection(ctx, model.RunSection{RunID: rToday.ID, SectionKey: "ai", Kind: "ai", Status: "completed", Payload: secPayload}); err != nil {
		t.Fatal(err)
	}

	// Yesterday backfill created LATER so latest_run is yesterday, today_run must still be today.
	rYest, err := st.CreateRun(ctx, model.DailyRun{ID: uuid.NewString(), EditionDate: yesterday, Trigger: model.TriggerManual, GenerationID: uuid.NewString()})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.FinishRun(ctx, rYest.ID, model.RunSucceeded, ""); err != nil {
		t.Fatal(err)
	}

	cc := cloud.NewClient("http://127.0.0.1:1", "tok", time.Second)
	router := provider.NewRouter(provider.RouterOptions{Timeout: time.Second})
	aiClient := ai.NewClient("http://127.0.0.1:1", "k", "m", time.Second, st)
	integSvc := service.NewIntegrationService(st, router, aiClient, cc, cfg)
	worker := service.NewRunWorker(st, nil, nil, cfg.Location, time.Minute, time.Second)
	handler := New(Deps{Store: st, Worker: worker, Router: router, Cloud: cc, Integrations: integSvc, Location: cfg.Location, Logger: slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))}).Handler()

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:16893/api/dashboard", nil)
	req.Host = "127.0.0.1:16893"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("dashboard status=%d body=%s", rec.Code, rec.Body.String())
	}
	var dash dashboardResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &dash); err != nil {
		t.Fatal(err)
	}
	if dash.TodayRun == nil || dash.TodayRun.ID != rToday.ID || dash.TodayRun.EditionDate != today {
		t.Fatalf("today_run mismatch: %+v (latest_run=%+v)", dash.TodayRun, dash.LatestRun)
	}
	if dash.LatestRun == nil || dash.LatestRun.ID != rYest.ID {
		t.Fatalf("precondition: expected latest_run to be yesterday backfill, got %+v", dash.LatestRun)
	}

	req2 := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:16893/api/runs/"+rToday.ID, nil)
	req2.Host = "127.0.0.1:16893"
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("run detail status=%d body=%s", rec2.Code, rec2.Body.String())
	}
	var detail struct {
		Sections []struct {
			Status       string `json:"status"`
			ErrorSummary string `json:"error_summary"`
		} `json:"sections"`
		SyncSummary map[string]int `json:"sync_summary"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if len(detail.Sections) == 0 || detail.Sections[0].Status != model.SectionPartial {
		t.Fatalf("expected partial section status from payload, got %+v", detail.Sections)
	}
	if detail.SyncSummary["total"] != 1 || detail.SyncSummary["pending"] != 1 || detail.SyncSummary["failed"] != 0 {
		t.Fatalf("sync_summary = %v", detail.SyncSummary)
	}

	// Cross-site plain-text POST blocked by 415 even before touching DB.
	req3 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:16893/api/runs/start", strings.NewReader(`{}`))
	req3.Host = "127.0.0.1:16893"
	req3.Header.Set("Content-Type", "text/plain")
	req3.Header.Set("Origin", "https://evil.example")
	rec3 := httptest.NewRecorder()
	handler.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for text/plain cross-site POST, got %d", rec3.Code)
	}
}
