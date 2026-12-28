package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/great-magician-01/foundation/internal/config"
	"github.com/great-magician-01/foundation/internal/model"
	"github.com/jackc/pgx/v5"
	"github.com/joho/godotenv"
)

func openConsistencyIT(t *testing.T) (*Store, context.Context) {
	t.Helper()
	if os.Getenv("FOUNDATION_DB_TESTS") != "1" {
		t.Skip("set FOUNDATION_DB_TESTS=1 to run PostgreSQL integration tests")
	}
	_ = godotenv.Load("../../.env")
	if os.Getenv("DB_HOST") == "" {
		t.Skip("no database configuration available")
	}
	schema := fmt.Sprintf("foundation_it_cons_%d", time.Now().UnixNano())
	t.Setenv("DB_SCHEMA", schema)
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	ctx := context.Background()
	st, err := Open(ctx, cfg.DSN(), cfg.DB.Schema)
	if err != nil {
		t.Fatalf("open: %v", err)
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
		t.Fatalf("migrate: %v", err)
	}
	return st, ctx
}

func itRun(t *testing.T, st *Store, ctx context.Context, date string) model.DailyRun {
	t.Helper()
	r, err := st.CreateRun(ctx, model.DailyRun{ID: uuid.NewString(), EditionDate: date, Trigger: model.TriggerManual, GenerationID: uuid.NewString()})
	if err != nil {
		t.Fatalf("CreateRun %s: %v", date, err)
	}
	return r
}

func itPayload(gen, date, key string) model.EditionPayload {
	return model.EditionPayload{
		SchemaVersion: 1, GenerationID: gen, EditionDate: date,
		Sections: []model.GeneratedSection{{
			Kind: model.SectionAI, Status: model.SectionReady, BriefMarkdown: "brief",
			Items: []model.GeneratedItem{{
				ClientItemKey: key, Title: "title-" + key, Summary: "s", DetailMarkdown: "d", EventKey: key,
				Sources: []model.GeneratedSource{{SourceKey: "S1", Title: "src", URL: "https://example.com/" + key, Provider: "tavily"}},
			}},
		}},
	}
}

func TestConsistencyStoreGuardsWithIsolatedSchema(t *testing.T) {
	st, ctx := openConsistencyIT(t)

	// 1) Global single active run unique index.
	r1 := itRun(t, st, ctx, "2026-12-20")
	if _, err := st.CreateRun(ctx, model.DailyRun{ID: uuid.NewString(), EditionDate: "2026-12-21", Trigger: model.TriggerManual, GenerationID: uuid.NewString()}); err == nil {
		t.Fatal("expected global active run unique index to reject second active run on another date")
	}
	if err := st.FinishRun(ctx, r1.ID, model.RunSucceeded, ""); err != nil {
		t.Fatal(err)
	}
	r2 := itRun(t, st, ctx, "2026-12-21")

	// 2) UTF-8 byte cut + NUL strings never fail text/jsonb columns.
	cut := (strings.Repeat("a", 998) + "中文")[:1000] // cuts inside 3-byte rune
	if utf8.ValidString(cut) {
		t.Fatal("precondition: cut should be invalid UTF-8")
	}
	if err := st.RecordQueryResult(ctx, r2.ID, "qh1", "ai", "", "query\x00text", "tavily", "failed", 0, cut); err != nil {
		t.Fatalf("RecordQueryResult with invalid UTF-8 summary failed: %v", err)
	}
	ft := model.FollowTask{FollowRunID: "fr-cons-enc", FollowUpID: "fu-cons-enc", Mode: model.FollowOnce, SelectedText: "sel\x00ect", Note: "n\x00ote", AttemptNumber: 1}
	if err := st.UpsertPulledFollowTasks(ctx, r2.ID, []model.FollowTask{ft}); err != nil {
		t.Fatalf("UpsertPulledFollowTasks with NUL failed: %v", err)
	}
	storedTask, err := st.GetFollowTask(ctx, ft.FollowRunID)
	if err != nil || strings.ContainsRune(storedTask.SelectedText, '\x00') || strings.ContainsRune(storedTask.Note, '\x00') {
		t.Fatalf("stored follow text not cleaned: %+v err=%v", storedTask, err)
	}
	if err := st.InsertProviderCall(ctx, model.ProviderCall{Provider: "tavily", Operation: "search", RequestPayload: json.RawMessage(`{}`), ResponsePayload: json.RawMessage(`<html>502 Bad Gateway</html>`), HTTPStatus: 502, Success: false, ErrorMessage: cut}); err != nil {
		t.Fatalf("InsertProviderCall with HTML body should wrap cleanly: %v", err)
	}
	var rawText string
	if err := st.pool.QueryRow(ctx, `SELECT response_payload->>'raw' FROM provider_calls LIMIT 1`).Scan(&rawText); err != nil || !strings.Contains(rawText, "502 Bad Gateway") {
		t.Fatalf("wrapped raw payload = %q err=%v", rawText, err)
	}
	nulPayload := itPayload(r2.GenerationID, r2.EditionDate, "enc1")
	nulPayload.Sections[0].Items[0].Title = "ti\x00tle"
	if err := st.SaveEditionDraft(ctx, r2, nulPayload, "h-enc", false); err != nil {
		t.Fatalf("SaveEditionDraft with NUL title failed: %v", err)
	}
	var storedTitle string
	if err := st.pool.QueryRow(ctx, `SELECT title FROM edition_items WHERE version_id = $1::uuid`, r2.GenerationID).Scan(&storedTitle); err != nil || storedTitle != "title" {
		t.Fatalf("stored edition item title = %q err=%v", storedTitle, err)
	}
	if err := st.FinishRun(ctx, r2.ID, model.RunSucceeded, ""); err != nil {
		t.Fatal(err)
	}

	// 3) Cross-run artifact merge preserves content_hash, raw_response and aligns candidate status.
	rA := itRun(t, st, ctx, "2026-12-22")
	u := "https://example.com/shared-article"
	nu := u
	cA := model.Candidate{ID: uuid.NewString(), SectionKind: "ai", QueryHash: "q", URL: u, NormalizedURL: nu, URLHash: "uhash-shared", Title: "t", Provider: "tavily"}
	if _, err := st.InsertCandidates(ctx, rA.ID, []model.Candidate{cA}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveCandidateArtifact(ctx, cA.ID, model.SourceArtifact{URL: u, NormalizedURL: nu, URLHash: "uhash-shared", Title: "t", Provider: "tavily", ContentMarkdown: "full body text", Summary: "old summary", ContentHash: "full-hash-123", FetchStatus: "fetched", Raw: json.RawMessage(`{"raw_content":"full body text"}`)}, "fetched"); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishRun(ctx, rA.ID, model.RunSucceeded, ""); err != nil {
		t.Fatal(err)
	}
	rB := itRun(t, st, ctx, "2026-12-23")
	cB := model.Candidate{ID: uuid.NewString(), SectionKind: "ai", QueryHash: "q", URL: u, NormalizedURL: nu, URLHash: "uhash-shared", Title: "t", Provider: "tavily"}
	if _, err := st.InsertCandidates(ctx, rB.ID, []model.Candidate{cB}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveCandidateArtifact(ctx, cB.ID, model.SourceArtifact{URL: u, NormalizedURL: nu, URLHash: "uhash-shared", Title: "t", Provider: "tavily", Summary: "new summary", ContentHash: "summary-hash-999", FetchStatus: "summary_only"}, "summary_only"); err != nil {
		t.Fatal(err)
	}
	listB, err := st.ListCandidates(ctx, rB.ID)
	if err != nil || len(listB) != 1 || listB[0].FetchStatus != "fetched" || listB[0].SourceArtifactID == nil {
		t.Fatalf("candidate status should reflect reused full artifact: %+v err=%v", listB, err)
	}
	art, err := st.GetSource(ctx, *listB[0].SourceArtifactID)
	if err != nil {
		t.Fatal(err)
	}
	if art.ContentMarkdown != "full body text" || art.ContentHash != "full-hash-123" || !strings.Contains(string(art.Raw), "raw_content") {
		t.Fatalf("merged artifact invariants broken: content=%q hash=%q raw=%s", art.ContentMarkdown, art.ContentHash, string(art.Raw))
	}
	if err := st.FinishRun(ctx, rB.ID, model.RunSucceeded, ""); err != nil {
		t.Fatal(err)
	}
}

func TestOutboxVersionOrderingLeaseAndListWithIsolatedSchema(t *testing.T) {
	st, ctx := openConsistencyIT(t)
	date := "2026-12-24"
	rA := itRun(t, st, ctx, date)
	if err := st.SaveEditionDraft(ctx, rA, itPayload(rA.GenerationID, date, "old_item"), "hA", true); err != nil {
		t.Fatal(err)
	}
	b1, err := st.ClaimOutbox(ctx, 10)
	if err != nil || len(b1) != 1 {
		t.Fatalf("claim A: %+v %v", b1, err)
	}
	if err := st.MarkOutboxRetry(ctx, b1[0], "timeout", time.Now().Add(time.Hour), false); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishRun(ctx, rA.ID, model.RunSucceeded, ""); err != nil {
		t.Fatal(err)
	}

	rB := itRun(t, st, ctx, date)
	if err := st.SaveEditionDraft(ctx, rB, itPayload(rB.GenerationID, date, "new_item"), "hB", true); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishRun(ctx, rB.ID, model.RunSucceeded, ""); err != nil {
		t.Fatal(err)
	}
	flush := func() {
		for {
			batch, err := st.ClaimOutbox(ctx, 10)
			if err != nil {
				t.Fatal(err)
			}
			if len(batch) == 0 {
				return
			}
			for _, m := range batch {
				if m.Kind == model.OutboxEditionPublish {
					skip, err := st.ShouldSkipOutbox(ctx, m)
					if err != nil {
						t.Fatal(err)
					}
					if skip {
						if err := st.MarkOutboxSkipped(ctx, m); err != nil {
							t.Fatal(err)
						}
						continue
					}
				}
				if err := st.MarkOutboxSent(ctx, m); err != nil {
					t.Fatalf("MarkOutboxSent kind=%s: %v", m.Kind, err)
				}
			}
		}
	}
	flush()
	snap, _ := st.GetEditionSnapshot(ctx, date)
	if snap == nil || snap.ID != rB.GenerationID {
		t.Fatalf("expected B current, got %+v", snap)
	}
	// A's delayed upload retry becomes due and flushes after B published.
	if _, err := st.pool.Exec(ctx, `UPDATE outbox_messages SET next_attempt_at = now() WHERE dedupe_key = $1`, "upload:"+rA.GenerationID); err != nil {
		t.Fatal(err)
	}
	flush()
	snap2, _ := st.GetEditionSnapshot(ctx, date)
	if snap2 == nil || snap2.ID != rB.GenerationID {
		t.Fatalf("delayed A publish must not regress current version: got %+v want B=%s", snap2, rB.GenerationID)
	}
	// Even if MarkOutboxSent is invoked directly on an old claimed publish, the SQL guard holds.
	var oldPubPayload []byte
	pubID := uuid.NewString()
	oldPub := model.EditionPublishPayload{EditionDate: date, GenerationID: rA.GenerationID}
	oldPubBytes, _ := json.Marshal(oldPub)
	if _, err := st.pool.Exec(ctx, `INSERT INTO outbox_messages (id, kind, aggregate_id, dedupe_key, payload, status, next_attempt_at) VALUES ($1, 'edition_publish', $2, $3, $4, 'pending', now())`, pubID, rA.GenerationID, "manual-old-pub:"+rA.GenerationID, oldPubBytes); err != nil {
		t.Fatal(err)
	}
	_ = oldPubPayload
	claimedOld, err := st.ClaimOutbox(ctx, 50)
	if err != nil {
		t.Fatal(err)
	}
	foundManual := false
	for _, m := range claimedOld {
		if m.ID == pubID {
			foundManual = true
			if err := st.MarkOutboxSent(ctx, m); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !foundManual {
		t.Fatal("expected manual old publish row to be claimable")
	}
	var finalStatus string
	if err := st.pool.QueryRow(ctx, `SELECT status FROM outbox_messages WHERE id = $1::uuid`, pubID).Scan(&finalStatus); err != nil || finalStatus != model.OutboxSkipped {
		t.Fatalf("direct stale publish MarkOutboxSent status = %s err=%v", finalStatus, err)
	}
	snap3, _ := st.GetEditionSnapshot(ctx, date)
	if snap3.ID != rB.GenerationID {
		t.Fatalf("current pointer changed after direct stale MarkOutboxSent: %+v", snap3)
	}

	// Lease timeout vs fresh sending + release + claim-lost guards.
	rC := itRun(t, st, ctx, "2026-12-25")
	if err := st.SaveEditionDraft(ctx, rC, itPayload(rC.GenerationID, "2026-12-25", "lease_item"), "hC", true); err != nil {
		t.Fatal(err)
	}
	lc, _ := st.ClaimOutbox(ctx, 10)
	if len(lc) != 1 {
		t.Fatalf("expected 1 lease message claimed, got %d", len(lc))
	}
	if n, _ := st.RecoverStaleOutbox(ctx, time.Now().Add(-time.Minute)); n != 0 {
		t.Fatalf("fresh sending message must not be recovered by past cutoff, got %d", n)
	}
	if n, _ := st.RecoverStaleOutbox(ctx, time.Now().Add(time.Minute)); n != 1 {
		t.Fatalf("expected stale sending recovery with future cutoff, got %d", n)
	}
	lc2, _ := st.ClaimOutbox(ctx, 10)
	if len(lc2) != 1 {
		t.Fatalf("expected re-claim after stale recovery, got %d", len(lc2))
	}
	if err := st.ReleaseOutboxMessages(ctx, []string{lc2[0].ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.pool.Exec(ctx, `UPDATE outbox_messages SET next_attempt_at = now() WHERE id = $1::uuid`, lc2[0].ID); err != nil {
		t.Fatal(err)
	}
	lc3, _ := st.ClaimOutbox(ctx, 10)
	if len(lc3) != 1 {
		t.Fatalf("expected claim after release, got %d", len(lc3))
	}
	if err := st.MarkOutboxSkipped(ctx, lc3[0]); err != nil {
		t.Fatal(err)
	}
	// Reusing an old claim snapshot after skip must fail with ErrOutboxClaimLost.
	if err := st.MarkOutboxSent(ctx, lc3[0]); !errors.Is(err, ErrOutboxClaimLost) {
		t.Fatalf("expected ErrOutboxClaimLost on stale MarkOutboxSent, got %v", err)
	}

	// Outbox aggregate list: >50 acks + stats accuracy and failed-first priority.
	if err := st.FinishRun(ctx, rC.ID, model.RunFailed, "lease test finished"); err != nil {
		t.Fatal(err)
	}
	rD := itRun(t, st, ctx, "2026-12-26")
	if err := st.SaveEditionDraft(ctx, rD, itPayload(rD.GenerationID, "2026-12-26", "agg_item"), "hD", true); err != nil {
		t.Fatal(err)
	}
	// Clean pending messages from earlier runs not yet flushed, then focus on rD aggregate.
	ub, _ := st.ClaimOutbox(ctx, 50)
	for _, m := range ub {
		if m.AggregateID == rD.GenerationID {
			if err := st.MarkOutboxSent(ctx, m); err != nil {
				t.Fatal(err)
			}
		} else {
			_ = st.MarkOutboxSkipped(ctx, m)
		}
	}
	pubResults := make([]model.FollowResult, 55)
	for i := range pubResults {
		pubResults[i] = model.FollowResult{FollowRunID: fmt.Sprintf("fr-agg-%02d", i), Status: model.FollowNoUpdate}
	}
	pubJSON, _ := json.Marshal(model.EditionPublishPayload{EditionDate: "2026-12-26", GenerationID: rD.GenerationID, FollowResults: pubResults})
	if _, err := st.pool.Exec(ctx, `UPDATE outbox_messages SET payload = $1 WHERE kind = 'edition_publish' AND aggregate_id = $2`, pubJSON, rD.GenerationID); err != nil {
		t.Fatal(err)
	}
	pb, _ := st.ClaimOutbox(ctx, 50)
	foundPub := false
	for _, m := range pb {
		if m.AggregateID == rD.GenerationID && m.Kind == model.OutboxEditionPublish {
			foundPub = true
			if err := st.MarkOutboxSent(ctx, m); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !foundPub {
		t.Fatal("expected rD publish message claimed")
	}
	allRows, err := st.ListOutboxForAggregate(ctx, rD.GenerationID)
	if err != nil || len(allRows) != 57 {
		t.Fatalf("expected 57 total outbox rows for rD (upload+publish+55 acks), got %d err=%v", len(allRows), err)
	}
	if _, err := st.pool.Exec(ctx, `UPDATE outbox_messages SET status = 'failed', last_error = 'boom' WHERE id = (SELECT id FROM outbox_messages WHERE aggregate_id = $1 AND kind = 'follow_ack' ORDER BY id LIMIT 1)`, rD.GenerationID); err != nil {
		t.Fatal(err)
	}
	small, err := st.ListOutboxForAggregate(ctx, rD.GenerationID, 10)
	if err != nil || len(small) != 10 || small[0].Status != model.OutboxFailed {
		t.Fatalf("failed message must be prioritized in truncated list: len=%d first=%+v err=%v", len(small), small[0], err)
	}
	stAgg, err := st.OutboxStatsForAggregate(ctx, rD.GenerationID)
	if err != nil || stAgg["total"] != 57 || stAgg["failed"] != 1 || stAgg["pending"] != 54 || stAgg["sent"] != 2 {
		t.Fatalf("OutboxStatsForAggregate = %v err=%v", stAgg, err)
	}
}
