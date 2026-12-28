package service

import (
	"errors"
	"testing"
	"time"

	"github.com/great-magician-01/foundation/internal/cloud"
	"github.com/great-magician-01/foundation/internal/model"
)

func TestApplyIntegrationPatch(t *testing.T) {
	cur := model.IntegrationSettings{DeepSeekAPIKey: "old-ds", TavilyAPIKey: "old-tv", CloudBaseURL: "http://old.local:8080", CloudInternalToken: "old-token"}
	sptr := func(s string) *string { return &s }

	same, err := applyIntegrationPatch(cur, IntegrationPatch{})
	if err != nil || same != cur {
		t.Fatalf("empty patch should keep values: %+v err=%v", same, err)
	}

	newKey := " new-ds "
	blank := "   "
	newURL := " http://192.168.1.20:8080/foundation/ "
	updated, err := applyIntegrationPatch(cur, IntegrationPatch{DeepSeekAPIKey: &newKey, TavilyAPIKey: &blank, CloudBaseURL: &newURL})
	if err != nil {
		t.Fatalf("patch: %v", err)
	}
	if updated.DeepSeekAPIKey != "new-ds" || updated.TavilyAPIKey != "old-tv" || updated.CloudBaseURL != "http://192.168.1.20:8080/foundation" || updated.CloudInternalToken != "" {
		t.Fatalf("unexpected patch result: %+v", updated)
	}

	cleared, err := applyIntegrationPatch(updated, IntegrationPatch{ClearDeepSeekKey: true, ClearTavilyKey: true, ClearCloudToken: true, CloudBaseURL: sptr("")})
	if err != nil {
		t.Fatalf("clear: %v", err)
	}
	if cleared.DeepSeekAPIKey != "" || cleared.TavilyAPIKey != "" || cleared.CloudInternalToken != "" || cleared.CloudBaseURL != "" {
		t.Fatalf("expected cleared settings: %+v", cleared)
	}

	for _, bad := range []string{"example.com", "ftp://example.com", "http://user:pass@example.com", "http://example.com/?a=1", "http://example.com/#frag", "http://example.com/pa\nth"} {
		v := bad
		if _, err := applyIntegrationPatch(cur, IntegrationPatch{CloudBaseURL: &v}); err == nil {
			t.Fatalf("expected validation error for cloud base url %q", bad)
		}
	}
	badSecret := "line1\nline2"
	_, err = applyIntegrationPatch(cur, IntegrationPatch{TavilyAPIKey: &badSecret})
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("expected ValidationError for multiline secret, got %v", err)
	}
}

func TestCloudBaseURLChangeProtectsToken(t *testing.T) {
	cur := model.IntegrationSettings{CloudBaseURL: "http://old.local:8080", CloudInternalToken: "old-token"}
	sptr := func(s string) *string { return &s }

	cloudClient := cloud.NewClient(cur.CloudBaseURL, cur.CloudInternalToken, time.Second)
	if !cloudClient.Enabled() {
		t.Fatal("cloud client should start enabled")
	}

	// Changing only the URL must drop the old token so it is never sent to the new host.
	next, err := applyIntegrationPatch(cur, IntegrationPatch{CloudBaseURL: sptr("http://new.local:8080/")})
	if err != nil {
		t.Fatalf("patch url only: %v", err)
	}
	if next.CloudBaseURL != "http://new.local:8080" || next.CloudInternalToken != "" {
		t.Fatalf("expected new url and empty token, got %+v", next)
	}
	cloudClient.Configure(next.CloudBaseURL, next.CloudInternalToken)
	if cloudClient.Enabled() {
		t.Fatal("cloud.Enabled() should be false after URL change without token")
	}

	// Supplying a non-empty token alongside the new URL keeps and applies the new token.
	next, err = applyIntegrationPatch(cur, IntegrationPatch{CloudBaseURL: sptr("http://new.local:8080"), CloudInternalToken: sptr("  new-token  ")})
	if err != nil {
		t.Fatalf("patch url+token: %v", err)
	}
	if next.CloudBaseURL != "http://new.local:8080" || next.CloudInternalToken != "new-token" {
		t.Fatalf("expected new url and new token, got %+v", next)
	}
	cloudClient.Configure(next.CloudBaseURL, next.CloudInternalToken)
	if !cloudClient.Enabled() {
		t.Fatal("cloud.Enabled() should be true with new URL and token")
	}

	// Explicit blank token with new URL also clears token.
	next, err = applyIntegrationPatch(cur, IntegrationPatch{CloudBaseURL: sptr("http://new.local:8080"), CloudInternalToken: sptr("   ")})
	if err != nil || next.CloudInternalToken != "" {
		t.Fatalf("blank token with URL change should clear token: %+v err=%v", next, err)
	}

	// Unchanged URL (after normalization) keeps the existing token.
	next, err = applyIntegrationPatch(cur, IntegrationPatch{CloudBaseURL: sptr("http://old.local:8080/")})
	if err != nil || next.CloudInternalToken != "old-token" {
		t.Fatalf("unchanged URL should keep token: %+v err=%v", next, err)
	}

	// Non-URL patches keep token untouched.
	next, err = applyIntegrationPatch(cur, IntegrationPatch{TavilyAPIKey: sptr("tv-key")})
	if err != nil || next.CloudInternalToken != "old-token" || next.CloudBaseURL != cur.CloudBaseURL {
		t.Fatalf("non-URL patch should keep cloud settings: %+v err=%v", next, err)
	}
}

func TestMaskSecret(t *testing.T) {
	if maskSecret("") != "" || maskSecret("abcd") != "••••" || maskSecret("sk-1234567890abcd") != "••••abcd" {
		t.Fatalf("unexpected masks: %q %q %q", maskSecret(""), maskSecret("abcd"), maskSecret("sk-1234567890abcd"))
	}
}

func TestNormalizeCloudBaseURL(t *testing.T) {
	got, err := NormalizeCloudBaseURL(" https://cloud.example.com/base/ ")
	if err != nil || got != "https://cloud.example.com/base" {
		t.Fatalf("got %q err=%v", got, err)
	}
	if got, err := NormalizeCloudBaseURL("   "); err != nil || got != "" {
		t.Fatalf("blank url should clear: got=%q err=%v", got, err)
	}
	if _, err := NormalizeCloudBaseURL("http://127.0.0.1:8080/"); err != nil {
		t.Fatalf("local http URL should be allowed: %v", err)
	}
}
