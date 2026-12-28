package pipeline

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/great-magician-01/foundation/internal/ai"
	"github.com/great-magician-01/foundation/internal/model"
)

func TestNormalizeURL(t *testing.T) {
	got, err := NormalizeURL("HTTPS://Example.COM:443/news/item/?utm_source=x&b=2&a=1&fbclid=z#section")
	if err != nil {
		t.Fatalf("NormalizeURL: %v", err)
	}
	want := "https://example.com/news/item?a=1&b=2"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	for _, bad := range []string{"", "ftp://example.com/a", "https://user:pass@example.com/a", "not-a-url"} {
		if _, err := NormalizeURL(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
	if URLHash(got) == "" || URLHash(got) == URLHash("https://example.com/other") {
		t.Fatalf("unexpected hash")
	}
}

func TestSanitizeCitations(t *testing.T) {
	allowed := map[string]bool{"S1": true, "S2": true}
	got := SanitizeCitations("A [S1] B [S9] C [S2].", allowed)
	if got != "A [S1] B  C [S2]." {
		t.Fatalf("got %q", got)
	}
}

func TestConvertAISectionDropsInvalidItemsAndSanitizes(t *testing.T) {
	published := time.Date(2026, 12, 26, 8, 0, 0, 0, time.UTC)
	byRef := map[string]evidenceEntry{
		"S1": {Ref: "S1", Candidate: model.Candidate{Title: "First source", URL: "https://example.com/1", Provider: "tavily", PublishedAt: &published}, Source: model.GeneratedSource{SourceKey: "S1", Title: "First source", URL: "https://example.com/1"}},
		"S2": {Ref: "S2", Candidate: model.Candidate{Title: "Second source", URL: "https://example.com/2", Provider: "deepseek"}, Source: model.GeneratedSource{SourceKey: "S2", Title: "Second source", URL: "https://example.com/2"}},
	}
	in := ai.AISection{
		BriefMarkdown: "今日简报 [S1] [S2] [S8]",
		Items: []ai.AIItem{
			{Title: "有效事件", Summary: "摘要 [S1] [S9]", DetailMarkdown: "详细内容 [S1] [S9]", EventKey: "valid-event", Importance: 9, Sources: []string{"s1", "S9", "S1"}},
			{Title: "无有效来源", DetailMarkdown: "内容 [S9]", Sources: []string{"S9"}},
		},
	}
	followID := "fr-1"
	section, dropped := convertAISection(in, byRef, model.SectionFollow, &followID, 5)
	if dropped != 1 {
		t.Fatalf("dropped = %d, want 1", dropped)
	}
	if len(section.Items) != 1 {
		t.Fatalf("items = %d, want 1", len(section.Items))
	}
	item := section.Items[0]
	if item.Title != "有效事件" || item.Importance != 5 || item.FollowRunID == nil || *item.FollowRunID != "fr-1" {
		t.Fatalf("unexpected item: %+v", item)
	}
	if len(item.Sources) != 1 || item.Sources[0].SourceKey != "S1" {
		t.Fatalf("unexpected sources: %+v", item.Sources)
	}
	if strings.Contains(item.DetailMarkdown, "S9") || !strings.Contains(item.DetailMarkdown, "[S1]") {
		t.Fatalf("detail citations not sanitized: %q", item.DetailMarkdown)
	}
	if strings.Contains(item.Summary, "S9") {
		t.Fatalf("summary citation not sanitized: %q", item.Summary)
	}
	if section.Status != model.SectionPartial {
		t.Fatalf("status = %q, want partial", section.Status)
	}
	if strings.Contains(section.BriefMarkdown, "S2") || strings.Contains(section.BriefMarkdown, "S8") || !strings.Contains(section.BriefMarkdown, "[S1]") {
		t.Fatalf("brief citations not sanitized against used item refs: %q", section.BriefMarkdown)
	}
	if item.PublishedAt == nil || !item.PublishedAt.Equal(published) {
		t.Fatalf("published_at not propagated: %v", item.PublishedAt)
	}
	if !strings.HasPrefix(item.ClientItemKey, "follow_up_") || item.EventKey != "valid-event" {
		t.Fatalf("unexpected keys: %+v", item)
	}
}

func TestHistoryStrings(t *testing.T) {
	raw := json.RawMessage(`[{"title":"T1","summary":"S1"},"S1",{"result_summary":"S2"},""]`)
	got := HistoryStrings(raw)
	if len(got) != 2 || got[0] != "S1" || got[1] != "S2" {
		t.Fatalf("unexpected history: %#v", got)
	}
	if cleaned := HistoryStrings(json.RawMessage(`[" ","a","a"]`)); len(cleaned) != 1 || cleaned[0] != "a" {
		t.Fatalf("unexpected cleaned history: %#v", cleaned)
	}
}

func TestRankCandidatesAndKeys(t *testing.T) {
	scoreA, scoreB := 0.5, 0.9
	now := time.Now()
	auth := 3
	items := []model.Candidate{
		{ID: "a", Score: &scoreA, PublishedAt: &now},
		{ID: "b", Score: &scoreB},
		{ID: "c", Authority: &auth},
	}
	rankCandidates(items)
	if items[0].ID != "b" || items[len(items)-1].ID != "a" && items[len(items)-1].ID != "c" {
		t.Fatalf("unexpected order: %s, %s, %s", items[0].ID, items[1].ID, items[2].ID)
	}
	used := map[string]bool{}
	k1 := DeriveItemKey("ai", "evt", "Title", used)
	k2 := DeriveItemKey("ai", "evt", "Title", used)
	if k1 == k2 || !strings.HasPrefix(k1, "ai_") {
		t.Fatalf("item keys not unique: %s %s", k1, k2)
	}
	if SlugEventKey("Hello World!", "") != "hello-world" {
		t.Fatalf("unexpected slug: %q", SlugEventKey("Hello World!", ""))
	}
	if !strings.HasPrefix(SlugEventKey("", "中文标题"), "evt-") {
		t.Fatalf("expected hashed event key")
	}
}

func TestWithinLookbackWindow(t *testing.T) {
	loc := time.UTC
	editionDate := "2026-12-26"
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, loc)
	at := func(s string) *time.Time {
		parsed, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatalf("parse %s: %v", s, err)
		}
		return &parsed
	}
	if !withinLookbackWindow(at("2026-12-26T12:00:00Z"), editionDate, 24, loc, now) {
		t.Fatal("timestamp inside window should pass")
	}
	if !withinLookbackWindow(at("2026-12-26T00:00:00Z"), editionDate, 24, loc, now) {
		t.Fatal("exact windowStart boundary should pass")
	}
	if withinLookbackWindow(at("2026-12-25T23:59:59Z"), editionDate, 24, loc, now) {
		t.Fatal("timestamp before windowStart should be excluded")
	}
	if !withinLookbackWindow(at("2026-12-27T00:00:00Z"), editionDate, 24, loc, now) {
		t.Fatal("exact edition end boundary should pass")
	}
	if withinLookbackWindow(at("2026-12-27T00:00:01Z"), editionDate, 24, loc, now) {
		t.Fatal("timestamp after edition day end should be excluded")
	}

	// Running on the edition day itself bounds the window by current time rather than midnight.
	nowToday := time.Date(2026, 12, 26, 10, 0, 0, 0, loc)
	if withinLookbackWindow(at("2026-12-26T11:00:00Z"), editionDate, 24, loc, nowToday) {
		t.Fatal("future timestamp after now on edition day should be excluded")
	}
	if !withinLookbackWindow(at("2026-12-26T09:00:00Z"), editionDate, 24, loc, nowToday) {
		t.Fatal("recent timestamp before now on edition day should pass")
	}
	if withinLookbackWindow(at("2026-12-25T09:59:59Z"), editionDate, 24, loc, nowToday) {
		t.Fatal("timestamp before today windowStart should be excluded")
	}

	// Default 72h lookback and non-blocking fallbacks.
	if !withinLookbackWindow(at("2026-12-24T00:00:00Z"), editionDate, 0, loc, now) {
		t.Fatal("default 72h lookback should include exact start")
	}
	if withinLookbackWindow(at("2026-12-23T23:00:00Z"), editionDate, -5, loc, now) {
		t.Fatal("default 72h lookback should exclude older timestamp")
	}
	if !withinLookbackWindow(nil, editionDate, 24, loc, now) {
		t.Fatal("nil publishedAt should be kept")
	}
	if !withinLookbackWindow(at("2026-12-26T12:00:00Z"), "bad-date", 24, loc, now) {
		t.Fatal("unparseable editionDate should not block result")
	}
	localNow := now.In(time.Local)
	localToday := localNow.Format("2006-01-02")
	localRecent := localNow.Add(-30 * time.Minute)
	if !withinLookbackWindow(&localRecent, localToday, 24, nil, localNow) {
		t.Fatal("nil loc should fall back to time.Local without blocking recent item")
	}
}

func TestNormalizeURLEdgeCases(t *testing.T) {
	encSlash, err := NormalizeURL("https://example.com/a%2Fb")
	if err != nil {
		t.Fatalf("NormalizeURL encoded slash: %v", err)
	}
	plainSlash, err := NormalizeURL("https://example.com/a/b")
	if err != nil {
		t.Fatalf("NormalizeURL plain slash: %v", err)
	}
	if encSlash == plainSlash || !strings.Contains(encSlash, "a%2Fb") {
		t.Fatalf("encoded slash collided with path slash: %q vs %q", encSlash, plainSlash)
	}
	cases := map[string]string{
		"https://[2001:db8::1]:8443/news/":            "https://[2001:db8::1]:8443/news",
		"https://[2001:DB8::1]/news":                  "https://[2001:db8::1]/news",
		"https://[2001:db8::1]:443/news?utm_source=a": "https://[2001:db8::1]/news",
		"http://[2001:db8::1]:80/news":                "http://[2001:db8::1]/news",
		"https://example.com:443/a%2Fb/?utm_medium=x": "https://example.com/a%2Fb",
	}
	for raw, want := range cases {
		got, err := NormalizeURL(raw)
		if err != nil || got != want {
			t.Fatalf("NormalizeURL(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
}

func TestTextCleaningDelegatesToTextclean(t *testing.T) {
	if got := StripNUL("a\x00b\xffc"); got != "abc" {
		t.Fatalf("StripNUL = %q", got)
	}
	if got := TruncateRunes("短\x00文本\xff内容", 10); got != "短文本内容" {
		t.Fatalf("TruncateRunes short dirty string = %q", got)
	}
	if got := TruncateRunes("一二三四\x00五", 3); got != "一二三" {
		t.Fatalf("TruncateRunes capped string = %q", got)
	}
}

func TestSanitizeEvidenceLinks(t *testing.T) {
	allowed := map[string]bool{}
	addAllowedEvidenceURL(allowed, "https://example.com/news/1?utm_source=x")
	allowedComplex := "https://example.com/news/a%20b-c_d~?x=1&y=2%2F3"
	addAllowedEvidenceURL(allowed, allowedComplex)
	in := "[钓鱼](https://phish.example) 裸链 https://forged.example/x。![img](https://evil.example/a.png)" +
		" https://forged.example/a（注）【附】<https://auto.example/bad>" +
		" [来源](https://example.com/news/1) <https://example.com/news/1> https://example.com/news/1" +
		" " + allowedComplex + "（见来源）[S1]\x00"
	got := sanitizeEvidenceLinks(in, allowed)
	for _, bad := range []string{"phish.example", "forged.example", "evil.example", "auto.example", "\x00"} {
		if strings.Contains(got, bad) {
			t.Fatalf("sanitized output still contains %q: %q", bad, got)
		}
	}
	for _, want := range []string{"钓鱼", "。img", "（注）", "【附】", "[来源](https://example.com/news/1)", "https://example.com/news/1", allowedComplex + "（见来源）", "[S1]"} {
		if !strings.Contains(got, want) {
			t.Fatalf("sanitized output missing %q: %q", want, got)
		}
	}
	if !strings.Contains(sanitizeMarkdownLinks("[bad](https://phish.example)", nil), "bad") {
		t.Fatal("sanitizeMarkdownLinks wrapper should degrade disallowed link to label")
	}
}

func TestConvertAISectionStripsForgedLinks(t *testing.T) {
	byRef := map[string]evidenceEntry{
		"S1": {
			Ref:       "S1",
			Candidate: model.Candidate{Title: "合法来源", URL: "https://example.com/news/1"},
			Source:    model.GeneratedSource{SourceKey: "S1", Title: "合法来源", URL: "https://example.com/news/1", NormalizedURL: "https://example.com/news/1"},
		},
	}
	in := ai.AISection{
		BriefMarkdown: "简报 [S1] [S2] https://forged.example/brief [S2链接](https://example.com/other)\x00",
		Items: []ai.AIItem{{
			Title:   "有效事件\x00",
			Summary: "摘要 [S1] https://forged.example/sum",
			DetailMarkdown: "详细 [S1] [钓鱼](https://phish.example) ![img](https://evil.example/a.png)" +
				" <https://forged.example/auto> [原文](https://example.com/news/1)\x00",
			EventKey: "clean-event", Importance: 3, Sources: []string{"S1"},
		}},
	}
	sec, dropped := convertAISection(in, byRef, model.SectionAI, nil, 5)
	if dropped != 0 || len(sec.Items) != 1 {
		t.Fatalf("unexpected convert result: dropped=%d items=%d", dropped, len(sec.Items))
	}
	item := sec.Items[0]
	for name, text := range map[string]string{"summary": item.Summary, "detail": item.DetailMarkdown, "brief": sec.BriefMarkdown} {
		for _, bad := range []string{"phish.example", "forged.example", "evil.example", "\x00"} {
			if strings.Contains(text, bad) {
				t.Fatalf("%s still contains %q: %q", name, bad, text)
			}
		}
		if !strings.Contains(text, "[S1]") {
			t.Fatalf("%s lost valid citation [S1]: %q", name, text)
		}
	}
	if !strings.Contains(item.DetailMarkdown, "https://example.com/news/1") {
		t.Fatalf("detail lost allowed source link: %q", item.DetailMarkdown)
	}
	if strings.Contains(sec.BriefMarkdown, "[S2]") || strings.Contains(sec.BriefMarkdown, "example.com/other") {
		t.Fatalf("brief should only allow URLs from usedRefs (S1): %q", sec.BriefMarkdown)
	}
}
