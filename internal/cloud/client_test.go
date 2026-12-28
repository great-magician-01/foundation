package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/great-magician-01/foundation/internal/model"
)

type capturedRequest struct {
	Path      string
	Auth      string
	RequestID string
	Body      map[string]any
}

func TestClientContractAndPullParsing(t *testing.T) {
	var mu sync.Mutex
	var captured []capturedRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if r.Header.Get("Authorization") != "Bearer secret-token" {
			t.Errorf("missing bearer token")
		}
		if r.Header.Get("X-Request-Id") == "" {
			t.Errorf("missing X-Request-Id")
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		captured = append(captured, capturedRequest{Path: r.URL.Path, Auth: r.Header.Get("Authorization"), RequestID: r.Header.Get("X-Request-Id"), Body: body})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/internal/v1/follow-runs/pull":
			_ = json.NewEncoder(w).Encode(map[string]any{"runs": []map[string]any{{"follow_run_id": "fr-1", "follow_up_id": "fu-1", "mode": "continuous", "selected_text": "关注内容", "note": "备注", "attempt_number": 2}}})
		case "/api/internal/v1/editions/upload":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"status":"draft"}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer server.Close()
	client := NewClient(server.URL, "secret-token", 5*time.Second)
	runs, err := client.PullFollowRuns(context.Background(), "2026-12-26", 25)
	if err != nil {
		t.Fatalf("PullFollowRuns: %v", err)
	}
	if len(runs) != 1 || runs[0].FollowRunID != "fr-1" || runs[0].SelectedText != "关注内容" || runs[0].Mode != "continuous" || runs[0].AttemptNumber != 2 {
		t.Fatalf("unexpected runs: %+v", runs)
	}
	payload := model.EditionPayload{SchemaVersion: 1, GenerationID: "gen-1", EditionDate: "2026-12-26", Sections: []model.GeneratedSection{{Kind: "ai", Status: "ready", BriefMarkdown: "brief", Items: []model.GeneratedItem{}}}}
	if err := client.UploadEdition(context.Background(), payload); err != nil {
		t.Fatalf("UploadEdition: %v", err)
	}
	if err := client.PublishEdition(context.Background(), model.EditionPublishPayload{EditionDate: "2026-12-26", GenerationID: "gen-1"}); err != nil {
		t.Fatalf("PublishEdition: %v", err)
	}
	if err := client.AckFollowResult(context.Background(), model.FollowResult{FollowRunID: "fr-1", GenerationID: "gen-1", EditionDate: "2026-12-26", Status: "completed", ResultItemKey: "ai_1"}); err != nil {
		t.Fatalf("AckFollowResult: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(captured) != 4 {
		t.Fatalf("captured %d requests, want 4", len(captured))
	}
	paths := []string{"/api/internal/v1/follow-runs/pull", "/api/internal/v1/editions/upload", "/api/internal/v1/editions/publish", "/api/internal/v1/follow-runs/ack"}
	for i, p := range paths {
		if captured[i].Path != p {
			t.Fatalf("request[%d] path = %s, want %s", i, captured[i].Path, p)
		}
	}
	if captured[0].Body["edition_date"] != "2026-12-26" || captured[0].Body["limit"] != float64(25) {
		t.Fatalf("unexpected pull body: %+v", captured[0].Body)
	}
	if _, exists := captured[2].Body["follow_results"]; exists {
		t.Fatalf("publish body must not include follow_results: %+v", captured[2].Body)
	}
	if captured[2].Body["generation_id"] != "gen-1" || captured[2].Body["edition_date"] != "2026-12-26" {
		t.Fatalf("unexpected publish body: %+v", captured[2].Body)
	}
}

func TestClientCanBeReconfiguredAtRuntime(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer new-token" {
			t.Errorf("unexpected auth header: %q", r.Header.Get("Authorization"))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"runs": []any{}})
	}))
	defer server.Close()
	c := NewClient("", "", 5*time.Second)
	if c.Enabled() {
		t.Fatalf("new empty client must be disabled")
	}
	c.Configure(server.URL+"/", " new-token ")
	if !c.Enabled() {
		t.Fatalf("client should be enabled after Configure")
	}
	if _, err := c.PullFollowRuns(context.Background(), "2026-12-26", 5); err != nil {
		t.Fatalf("PullFollowRuns after Configure: %v", err)
	}
	c.Configure("", "")
	if c.Enabled() {
		t.Fatalf("client should be disabled after clearing config")
	}
}

func TestClientErrorClassification(t *testing.T) {
	var mu sync.Mutex
	status := http.StatusConflict
	retryAfter := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		st, ra := status, retryAfter
		mu.Unlock()
		if ra != "" {
			w.Header().Set("Retry-After", ra)
		}
		w.WriteHeader(st)
		_, _ = w.Write([]byte(`{"error":{"code":"conflict","message":"generation content mismatch"}}`))
	}))
	defer server.Close()
	client := NewClient(server.URL, "token", 5*time.Second)
	err := client.AckFollowResult(context.Background(), model.FollowResult{FollowRunID: "fr"})
	if err == nil {
		t.Fatalf("expected 409 error")
	}
	var apiErr *Error
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 409 || apiErr.Code != "conflict" || !apiErr.Permanent() || !IsPermanent(err) {
		t.Fatalf("unexpected 409 error: %#v", err)
	}
	mu.Lock()
	status, retryAfter = http.StatusTooManyRequests, "7"
	mu.Unlock()
	err = client.AckFollowResult(context.Background(), model.FollowResult{FollowRunID: "fr"})
	if err == nil || !errors.As(err, &apiErr) || apiErr.StatusCode != 429 || apiErr.Permanent() || IsPermanent(err) || apiErr.RetryAfter != 7*time.Second {
		t.Fatalf("unexpected 429 error: %#v", err)
	}
}

func TestDisabledClient(t *testing.T) {
	c := NewClient("", "", time.Second)
	if c.Enabled() {
		t.Fatalf("empty client must be disabled")
	}
	if err := c.UploadEdition(context.Background(), model.EditionPayload{}); err == nil {
		t.Fatalf("expected error from disabled client")
	}
}
