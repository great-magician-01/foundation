package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/joho/godotenv"

	"github.com/great-magician-01/foundation/internal/config"
	"github.com/great-magician-01/foundation/internal/model"
)

func TestOutboxRetryResetAndStatsWithIsolatedSchema(t *testing.T) {
	if os.Getenv("FOUNDATION_DB_TESTS") != "1" {
		t.Skip("set FOUNDATION_DB_TESTS=1 to run PostgreSQL integration tests against an isolated schema")
	}
	if os.Getenv("DB_HOST") == "" {
		_ = godotenv.Load("../../.env")
	}
	if os.Getenv("DB_HOST") == "" {
		t.Skip("no database configuration available")
	}
	schema := fmt.Sprintf("foundation_it_store_%d", time.Now().UnixNano())
	t.Setenv("DB_SCHEMA", schema)
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	ctx := context.Background()
	st, err := Open(ctx, cfg.DSN(), cfg.DB.Schema)
	if err != nil {
		t.Fatalf("Open: %v", err)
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
	if err := st.EnsureDefaults(ctx, model.Settings{ScheduleCron: "0 7 * * *", Timezone: "Asia/Shanghai", LookbackHours: 72, FollowPullLimit: 20}, nil); err != nil {
		t.Fatalf("EnsureDefaults: %v", err)
	}
	defaults := model.IntegrationSettings{DeepSeekAPIKey: "ds-default", TavilyAPIKey: "tv-default", CloudBaseURL: "http://cloud.local:8080", CloudInternalToken: "token-default"}
	if err := st.EnsureIntegrationDefaults(ctx, defaults); err != nil {
		t.Fatalf("EnsureIntegrationDefaults: %v", err)
	}
	integ, err := st.GetIntegrationSettings(ctx)
	if err != nil || integ.DeepSeekAPIKey != "ds-default" || integ.TavilyAPIKey != "tv-default" || integ.CloudBaseURL != "http://cloud.local:8080" || integ.CloudInternalToken != "token-default" {
		t.Fatalf("unexpected seeded integration settings: %+v err=%v", integ, err)
	}
	if err := st.EnsureIntegrationDefaults(ctx, model.IntegrationSettings{DeepSeekAPIKey: "other"}); err != nil {
		t.Fatalf("second EnsureIntegrationDefaults: %v", err)
	}
	integ, _ = st.GetIntegrationSettings(ctx)
	if integ.DeepSeekAPIKey != "ds-default" {
		t.Fatalf("EnsureIntegrationDefaults must not overwrite existing row: %+v", integ)
	}
	integ.DeepSeekAPIKey = "ds-updated"
	integ.CloudBaseURL = ""
	updated, err := st.UpdateIntegrationSettings(ctx, integ)
	if err != nil || updated.DeepSeekAPIKey != "ds-updated" || updated.CloudBaseURL != "" || updated.UpdatedAt.IsZero() {
		t.Fatalf("UpdateIntegrationSettings: %+v err=%v", updated, err)
	}

	run, err := st.CreateRun(ctx, model.DailyRun{ID: uuid.NewString(), EditionDate: "2026-12-26", Trigger: model.TriggerManual, GenerationID: uuid.NewString()})
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	editionPayload := model.EditionPayload{
		SchemaVersion: 1, GenerationID: run.GenerationID, EditionDate: "2026-12-26",
		Sections: []model.GeneratedSection{{
			Kind: model.SectionAI, Status: model.SectionReady, BriefMarkdown: "简报",
			Items: []model.GeneratedItem{{
				ClientItemKey: "ai_1", Title: "事件", Summary: "摘要", DetailMarkdown: "详情 [S1]", EventKey: "evt",
				Sources: []model.GeneratedSource{{SourceKey: "S1", Title: "来源", URL: "https://example.com/a", Provider: "tavily"}},
			}},
		}},
	}
	if err := st.SaveEditionDraft(ctx, run, editionPayload, "hash-1", true); err != nil {
		t.Fatalf("SaveEditionDraft: %v", err)
	}
	if err := st.MarkRunRunning(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishRun(ctx, run.ID, model.RunFailed, "test run finished"); err != nil {
		t.Fatal(err)
	}
	runs, err := st.ListRuns(ctx, 10)
	if err != nil || len(runs) != 1 || runs[0].ItemCount != 1 || runs[0].SourceCount != 1 || runs[0].SyncStatus != "pending" {
		t.Fatalf("runs after save: %+v err=%v", runs, err)
	}

	msgs, err := st.ClaimOutbox(ctx, 10)
	if err != nil || len(msgs) != 1 || msgs[0].Kind != model.OutboxEditionUpload || msgs[0].Attempts != 1 {
		t.Fatalf("claimed messages: %+v err=%v", msgs, err)
	}
	msg := msgs[0]
	if err := st.MarkOutboxRetry(ctx, msg, "temporary network error", time.Now().Add(time.Hour), false); err != nil {
		t.Fatalf("MarkOutboxRetry temporary: %v", err)
	}
	again, _ := st.ClaimOutbox(ctx, 10)
	if len(again) != 0 {
		t.Fatalf("message should not be due yet: %+v", again)
	}
	stats, _ := st.SyncStats(ctx)
	if stats.Pending != 1 || stats.Failed != 0 {
		t.Fatalf("stats after temporary retry: %+v", stats)
	}
	// Re-claim before the second retry attempt so the claim/attempt guard matches a live lease.
	if _, err := st.pool.Exec(ctx, `UPDATE outbox_messages SET next_attempt_at = now() WHERE id = $1::uuid`, msg.ID); err != nil {
		t.Fatal(err)
	}
	claimedAgain, err := st.ClaimOutbox(ctx, 10)
	if err != nil || len(claimedAgain) != 1 {
		t.Fatalf("re-claim due message: %+v err=%v", claimedAgain, err)
	}
	// Stale snapshot from the previous attempt must not overwrite the live lease.
	if err := st.MarkOutboxRetry(ctx, msg, "stale write", time.Now(), false); !errors.Is(err, ErrOutboxClaimLost) {
		t.Fatalf("expected stale MarkOutboxRetry to fail with ErrOutboxClaimLost, got %v", err)
	}
	if err := st.MarkOutboxRetry(ctx, claimedAgain[0], "permanent validation error", time.Now(), true); err != nil {
		t.Fatalf("MarkOutboxRetry permanent: %v", err)
	}
	stats, _ = st.SyncStats(ctx)
	if stats.Failed != 1 || stats.Pending != 0 {
		t.Fatalf("stats after permanent failure: %+v", stats)
	}
	runs, _ = st.ListRuns(ctx, 10)
	if len(runs) != 1 || runs[0].SyncStatus != "failed" {
		t.Fatalf("sync status after failure: %+v", runs)
	}
	reset, err := st.ResetFailedOutbox(ctx)
	if err != nil || reset != 1 {
		t.Fatalf("ResetFailedOutbox: reset=%d err=%v", reset, err)
	}
	stats, _ = st.SyncStats(ctx)
	if stats.Pending != 1 || stats.Failed != 0 {
		t.Fatalf("stats after reset: %+v", stats)
	}
	msgs, err = st.ClaimOutbox(ctx, 10)
	if err != nil || len(msgs) != 1 || msgs[0].Attempts != 1 {
		t.Fatalf("claimed after reset: %+v err=%v", msgs, err)
	}

	dates, err := st.EditionDatesWithRuns(ctx, "2026-12-20", "2026-12-26")
	if err != nil || !dates["2026-12-26"] {
		t.Fatalf("EditionDatesWithRuns: %v err=%v", dates, err)
	}
	last, err := st.LastCompletedEditionDate(ctx)
	if err != nil || last != nil {
		t.Fatalf("LastCompletedEditionDate before success: %v err=%v", last, err)
	}
	finishedRun, err := st.CreateRun(ctx, model.DailyRun{ID: uuid.NewString(), EditionDate: "2026-12-25", Trigger: model.TriggerManual, GenerationID: uuid.NewString()})
	if err != nil {
		t.Fatalf("CreateRun 25: %v", err)
	}
	if err := st.FinishRun(ctx, finishedRun.ID, model.RunSucceeded, ""); err != nil {
		t.Fatal(err)
	}
	last, err = st.LastCompletedEditionDate(ctx)
	if err != nil || last == nil || *last != "2026-12-25" {
		t.Fatalf("LastCompletedEditionDate: %v err=%v", last, err)
	}

	tasks := []model.FollowTask{
		{FollowRunID: "fr-1", FollowUpID: "fu-1", Mode: model.FollowContinuous, SelectedText: "主题一"},
		{FollowRunID: "fr-2", FollowUpID: "fu-2", Mode: model.FollowOnce, SelectedText: "主题二"},
		{FollowRunID: "fr-3", FollowUpID: "fu-3", Mode: model.FollowContinuous, SelectedText: "主题三"},
		{FollowRunID: "fr-4", FollowUpID: "fu-4", Mode: model.FollowContinuous, SelectedText: "主题四"},
	}
	if err := st.UpsertPulledFollowTasks(ctx, run.ID, tasks); err != nil {
		t.Fatalf("UpsertPulledFollowTasks: %v", err)
	}
	_ = st.SetFollowTaskProcessed(ctx, "fr-1", model.FollowCompleted, "ai_1", "", "local")
	_ = st.SetFollowTaskProcessed(ctx, "fr-2", model.FollowNoUpdate, "", "", "local")
	_ = st.SetFollowTaskProcessed(ctx, "fr-3", model.FollowNoUpdate, "", "", "local")
	now := time.Now().In(cfg.Location)
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, cfg.Location)
	followStats, err := st.FollowStats(ctx, dayStart, dayStart.AddDate(0, 0, 1))
	if err != nil {
		t.Fatalf("FollowStats: %v", err)
	}
	if followStats.Total != 4 || followStats.Pending != 1 || followStats.Continuous != 3 || followStats.NewToday != 1 || followStats.Failed != 0 {
		t.Fatalf("unexpected follow stats: %+v", followStats)
	}
}
