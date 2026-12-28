package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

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

func TestIntegrationUpdateTokenSafetyWithIsolatedSchema(t *testing.T) {
	if os.Getenv("FOUNDATION_DB_TESTS") != "1" {
		t.Skip("set FOUNDATION_DB_TESTS=1")
	}
	_ = godotenv.Load("../../.env")
	if os.Getenv("DB_HOST") == "" {
		t.Skip("no DB config")
	}
	schema := fmt.Sprintf("foundation_it_tok_%d", time.Now().UnixNano())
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
	const oldURL = "http://127.0.0.1:1"
	const oldToken = "victim-existing-internal-token"
	if err := st.EnsureIntegrationDefaults(ctx, model.IntegrationSettings{CloudBaseURL: oldURL, CloudInternalToken: oldToken}); err != nil {
		t.Fatal(err)
	}

	authCh := make(chan string, 8)
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authCh <- r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"runs":[]}`))
	}))
	defer sink.Close()

	cc := cloud.NewClient(oldURL, oldToken, 2*time.Second)
	router := provider.NewRouter(provider.RouterOptions{Timeout: time.Second})
	aiClient := ai.NewClient("http://127.0.0.1:1", "ds", "m", time.Second, st)
	integSvc := service.NewIntegrationService(st, router, aiClient, cc, cfg)
	handler := New(Deps{Store: st, Cloud: cc, Integrations: integSvc, Location: cfg.Location}).Handler()

	post := func(contentType, origin, secFetchSite, body string) int {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:16893/api/integrations/update", strings.NewReader(body))
		req.Host = "127.0.0.1:16893"
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if secFetchSite != "" {
			req.Header.Set("Sec-Fetch-Site", secFetchSite)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code
	}

	// 1) Cross-site simple request text/plain is rejected; config untouched.
	if code := post("text/plain;charset=UTF-8", "https://evil.example", "cross-site", `{"cloud_base_url":"`+sink.URL+`"}`); code != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for cross-site text/plain, got %d", code)
	}
	cur, _ := st.GetIntegrationSettings(ctx)
	if cur.CloudBaseURL != oldURL || cur.CloudInternalToken != oldToken {
		t.Fatalf("config changed after rejected CSRF: %+v", cur)
	}

	// 2) Cross-site application/json also rejected by Origin/Sec-Fetch-Site.
	if code := post("application/json", "https://evil.example", "cross-site", `{"cloud_base_url":"`+sink.URL+`"}`); code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site JSON Origin, got %d", code)
	}

	// 3) Even a legitimate-looking same-origin change of URL without new token clears old token.
	if code := post("application/json; charset=utf-8", "http://127.0.0.1:16893", "same-origin", `{"cloud_base_url":"`+sink.URL+`"}`); code != http.StatusOK {
		t.Fatalf("expected 200 for legitimate same-origin update, got %d", code)
	}
	cur, _ = st.GetIntegrationSettings(ctx)
	if cur.CloudBaseURL != sink.URL || cur.CloudInternalToken != "" {
		t.Fatalf("expected new URL with cleared token, got %+v", cur)
	}
	if cc.Enabled() {
		t.Fatal("cloud client should be disabled after token cleared on URL change")
	}
	_, pullErr := cc.PullFollowRuns(ctx, "2026-12-27", 10)
	if pullErr == nil {
		t.Fatal("expected pull to fail locally when token cleared")
	}
	select {
	case a := <-authCh:
		t.Fatalf("attacker endpoint must not receive any request after token cleared, got Authorization=%q", a)
	default:
	}

	// 4) Supplying URL + explicit new token works normally and sends only the NEW token.
	if code := post("application/json", "http://127.0.0.1:16893", "same-origin", `{"cloud_base_url":"`+sink.URL+`","cloud_internal_token":"brand-new-token"}`); code != http.StatusOK {
		t.Fatalf("expected 200 for URL+token update, got %d", code)
	}
	if !cc.Enabled() {
		t.Fatal("cloud client should be enabled with new URL + new token")
	}
	if _, err := cc.PullFollowRuns(ctx, "2026-12-27", 10); err != nil {
		t.Fatalf("pull with new token failed: %v", err)
	}
	select {
	case gotAuth := <-authCh:
		if gotAuth != "Bearer brand-new-token" {
			t.Fatalf("expected only new token sent, got %q", gotAuth)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected request with new token to reach sink")
	}
}
