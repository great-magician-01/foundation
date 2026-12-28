package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTavilySearchStructuredOptionsAndRFC1123Date(t *testing.T) {
	var payload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&payload)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{{
				"title": "T", "url": "https://openai.com/blog/x", "content": "snippet", "score": 0.8,
				"published_date": "Tue, 11 Mar 2025 17:00:00 GMT",
			}},
		})
	}))
	defer server.Close()

	c := NewTavilyClient(server.URL, "k", 5*time.Second, nil)
	loc, _ := time.LoadLocation("Asia/Shanghai")
	c.SetLocation(loc)
	resp, err := c.Search(context.Background(), SearchRequest{
		Query: "AI 发布", MaxResults: 50, Topic: "news", StartDate: "2025-03-10", EndDate: "2025-03-12",
		Language: "zh", IncludeDomains: []string{"Example.com"}, DomainMode: "prefer", ExcludeDomains: []string{"Spam.com"},
	})
	if err != nil || len(resp.Results) != 1 {
		t.Fatalf("Search: %+v err=%v", resp, err)
	}
	if payload["max_results"] != float64(20) {
		t.Fatalf("expected Tavily max_results clamped to 20, got %v", payload["max_results"])
	}
	if payload["topic"] != "news" || payload["include_published_date"] != true || payload["start_date"] != "2025-03-10" || payload["end_date"] != "2025-03-12" {
		t.Fatalf("unexpected tavily topic/date fields: %v", payload)
	}
	if payload["language"] != "zh-cn" || payload["include_domains_mode"] != "prefer" {
		t.Fatalf("unexpected language/domain mode: %v", payload)
	}
	inc, _ := payload["include_domains"].([]any)
	if len(inc) != 1 || inc[0] != "example.com" {
		t.Fatalf("unexpected include_domains: %v", payload["include_domains"])
	}
	pub := resp.Results[0].PublishedAt
	if pub == nil || pub.UTC().Format(time.RFC3339) != "2025-03-11T17:00:00Z" {
		t.Fatalf("RFC1123 published_date not parsed correctly: %v", pub)
	}
}

func TestTavilySearchOmitsInvalidOptionalParams(t *testing.T) {
	var payload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&payload)
		_ = json.NewEncoder(w).Encode(map[string]any{"results": []any{}})
	}))
	defer server.Close()
	c := NewTavilyClient(server.URL, "k", 5*time.Second, nil)
	if _, err := c.Search(context.Background(), SearchRequest{Query: "q", MaxResults: 0, DomainMode: "prefer", Language: "bad_lang!"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := payload["include_domains_mode"]; ok {
		t.Fatalf("include_domains_mode must not be sent without include_domains (Tavily returns 400): %v", payload)
	}
	if _, ok := payload["language"]; ok {
		t.Fatalf("invalid language should be omitted: %v", payload)
	}
	if payload["max_results"] != float64(10) {
		t.Fatalf("expected default max_results 10, got %v", payload["max_results"])
	}
}

func TestParsePublishedInLocNaiveTimezone(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	tm := parsePublishedInLoc("2026-12-28T09:00:00", loc)
	if tm == nil || tm.In(loc).Hour() != 9 {
		t.Fatalf("naive datetime should be interpreted in business location, got %v", tm)
	}
	d := parsePublishedInLoc("2026-12-28", loc)
	if d == nil || d.In(loc).Day() != 28 || d.In(loc).Hour() != 0 {
		t.Fatalf("date-only should be local midnight, got %v", d)
	}
}

func TestDeepSeekSearchWireQueryOperatorsAndCount(t *testing.T) {
	var payload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&payload)
		_ = json.NewEncoder(w).Encode(map[string]any{"type": "text", "results": []any{}})
	}))
	defer server.Close()
	c := NewDeepSeekSearchClient(server.URL, "k", 5*time.Second, nil)
	_, err := c.Search(context.Background(), SearchRequest{
		Query: "Claude 发布", MaxResults: 80, StartDate: "2026-12-26", EndDate: "2026-12-29",
		DomainMode: "restrict", IncludeDomains: []string{"anthropic.com", "openai.com"}, Goal: "追踪 AI 模型发布",
	})
	if err != nil {
		t.Fatal(err)
	}
	if payload["count"] != float64(50) || payload["type"] != "text" || payload["need_content"] != false || payload["ori_question"] != "追踪 AI 模型发布" {
		t.Fatalf("unexpected deepseek payload fields: %v", payload)
	}
	q, _ := payload["query"].(string)
	for _, part := range []string{"Claude 发布", "after:2026-12-26", "before:2026-12-29", "site:anthropic.com OR site:openai.com"} {
		if !strings.Contains(q, part) {
			t.Fatalf("deepseek wire query missing %q: %q", part, q)
		}
	}

	_, err = c.Search(context.Background(), SearchRequest{Query: "anime", MaxResults: 5, DomainMode: "prefer", IncludeDomains: []string{"natalie.mu"}})
	if err != nil {
		t.Fatal(err)
	}
	q2, _ := payload["query"].(string)
	if strings.Contains(q2, "site:") {
		t.Fatalf("prefer domain mode must not restrict deepseek query with site:: %q", q2)
	}
}
