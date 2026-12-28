package pipeline

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/great-magician-01/foundation/internal/ai"
	"github.com/great-magician-01/foundation/internal/model"
)

func TestRankCandidatesRRFOverRawScoreScale(t *testing.T) {
	s1, s2 := 0.99, 2.4
	items := []model.Candidate{
		{ID: "tavily-low-rrf", Score: &s1, RRFScore: 10},
		{ID: "deepseek-high-rrf", Score: &s2, RRFScore: 15},
	}
	rankCandidates(items)
	if items[0].ID != "deepseek-high-rrf" {
		t.Fatalf("expected higher RRFScore to win over raw provider score scale: %+v", items)
	}
}

func TestClusterAndDiverseFetchSelection(t *testing.T) {
	mk := func(id, title string, rrf float64) model.Candidate {
		return model.Candidate{ID: id, Title: title, URL: "https://site" + id + ".example/news/" + id, RRFScore: rrf}
	}
	items := []model.Candidate{
		mk("1", "OpenAI 发布 GPT-6 模型 - IT之家", 5.0),
		mk("2", "OpenAI 发布 GPT-6 模型 | 新浪科技", 4.8),
		mk("3", "OpenAI 发布 GPT-6 模型正式推出", 4.5),
		mk("4", "Anthropic 推出 Claude 新版本", 4.0),
		mk("5", "任天堂公布 Switch 2 新游戏阵容", 3.5),
		mk("6", "新番动画《星轨》定档明年一月开播", 3.0),
	}
	clusters := clusterCandidates(items)
	if len(clusters) != 4 {
		t.Fatalf("expected 3 reposts merged + 3 distinct events = 4 clusters, got %d: %+v", len(clusters), clusters)
	}
	ids := diverseFetchIDs(items, 3)
	if len(ids) != 3 {
		t.Fatalf("expected 3 diverse fetch IDs, got %d", len(ids))
	}
	seenGroup := map[string]bool{}
	groupOf := func(id string) string {
		switch id {
		case "1", "2", "3":
			return "gpt6"
		default:
			return "other-" + id
		}
	}
	for _, id := range ids {
		g := groupOf(id)
		if seenGroup[g] {
			t.Fatalf("diverseFetchIDs picked two items from same cluster: %v", ids)
		}
		seenGroup[g] = true
	}
	ordered := diverseOrder(items, 4)
	if len(ordered) != 4 {
		t.Fatalf("expected 4 items from diverseOrder, got %d", len(ordered))
	}
	seenOrdered := map[string]bool{}
	for _, c := range ordered {
		seenOrdered[groupOf(c.ID)] = true
	}
	if len(seenOrdered) != 4 {
		t.Fatalf("diverseOrder first 4 should cover 4 distinct clusters: %+v", ordered)
	}
}

func TestFallbackCategoryQueriesCoverageAndCleanliness(t *testing.T) {
	cat := model.Category{
		ID: model.SectionACG, Name: "ACG 动态", MaxQueries: 10,
		FocusAreas: []string{"方向一", "方向二", "方向三", "方向四", "方向五", "方向六", "方向七", "方向八"},
		Languages:  []string{"ja", "zh", "en"},
	}
	qs := fallbackCategoryQueries(cat, "2026-12-28")
	if len(qs) != 10 {
		t.Fatalf("expected 10 fallback queries, got %d (%v)", len(qs), qs)
	}
	dateRe := regexp.MustCompile(`\d{4}-\d{2}-\d{2}`)
	for i, q := range qs {
		if dateRe.MatchString(q) {
			t.Fatalf("fallback query contains literal date suffix: %q", q)
		}
		if i < 8 && q != cat.FocusAreas[i] {
			t.Fatalf("fallback query %d should cover focus area %q first, got %q", i, cat.FocusAreas[i], q)
		}
	}
	joined := strings.Join(qs[8:], " ")
	if !strings.Contains(joined, "アニメ") && !strings.Contains(joined, "お知らせ") {
		t.Fatalf("expected Japanese companion query in tail: %v", qs)
	}
}

func TestNormalizeSelectedEventsMergesAndFilters(t *testing.T) {
	byRef := map[string]evidenceEntry{
		"S1": {Ref: "S1"}, "S2": {Ref: "S2"}, "S3": {Ref: "S3"},
	}
	in := []ai.SelectedEvent{
		{Title: "事件 A", EventKey: "evt-a", Importance: 3, Sources: []string{"s1"}},
		{Title: "事件 A 另一报道", EventKey: "evt-a", Importance: 5, Sources: []string{"S1", "S2"}},
		{Title: "幻觉来源事件", EventKey: "bad", Importance: 5, Sources: []string{"S99"}},
		{Title: "", EventKey: "empty", Sources: []string{"S3"}},
	}
	valid, dropped := normalizeSelectedEvents(in, byRef)
	if dropped != 2 || len(valid) != 1 {
		t.Fatalf("expected 1 valid merged event and 2 dropped invalid, got valid=%+v dropped=%d", valid, dropped)
	}
	if len(valid[0].sources) != 2 || valid[0].importance != 5 {
		t.Fatalf("expected merged sources and max importance, got %+v", valid[0])
	}
}

func TestDomainHelpers(t *testing.T) {
	if d, ok := NormalizeDomainInput("https://Example.com/path?q=1"); !ok || d != "example.com" {
		t.Fatalf("NormalizeDomainInput failed: %q %v", d, ok)
	}
	if !DomainMatches("www.example.com", "example.com") || DomainMatches("notexample.com", "example.com") {
		t.Fatalf("DomainMatches semantics wrong")
	}
	if !isExcludedDomainURL("https://sub.spam.com/a", []string{"spam.com"}) {
		t.Fatalf("expected subdomain excluded")
	}
}

func TestNewSearchRequestWidensWindow(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	r := &Runner{loc: loc}
	now := time.Date(2026, 12, 28, 7, 0, 0, 0, loc)
	ws, we := lookbackWindowStrings("2026-12-28", 24, loc, now)
	if ws != "2026-12-27T07:00:00+08:00" || we != "2026-12-28T07:00:00+08:00" {
		t.Fatalf("unexpected window strings: %s %s", ws, we)
	}
	req := r.newSearchRequest("run1", "AI news", 15, "en", "news", []string{"openai.com"}, "prefer", nil, "AI", "2026-12-28", 24, now)
	if req.StartDate != "2026-12-26" || req.EndDate != "2026-12-29" || req.Topic != "news" || req.Language != "en" {
		t.Fatalf("unexpected SearchRequest dates/topic: %+v", req)
	}
}

func TestRunDetailQueueSplitsOnTruncationAndTerminates(t *testing.T) {
	byRef := map[string]evidenceEntry{}
	selected := []indexedSelectedEvent{}
	for i := 0; i < 4; i++ {
		ref := string(rune('1' + i))
		ref = "S" + ref
		c := model.Candidate{ID: ref, Title: "标题 " + ref, Summary: "摘要 " + ref}
		byRef[ref] = evidenceEntry{Ref: ref, Candidate: c}
		ev := normalizedSelectedEvent{title: "事件 " + ref, eventKey: "ev-" + ref, importance: 3, sources: []string{ref}}
		selected = append(selected, indexedSelectedEvent{idx: i, ev: ev})
	}

	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		var body struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		user := body.Messages[len(body.Messages)-1].Content
		count := len(fakeEventKeyPattern.FindAllStringSubmatch(user, -1))
		if count > 2 {
			writeTestPipelineChat(w, "partial", "length")
			return
		}
		items := []map[string]any{}
		for _, m := range fakeEventKeyPattern.FindAllStringSubmatch(user, -1) {
			items = append(items, map[string]any{"title": "详情", "summary": "s", "detail_markdown": "d [S1]", "event_key": m[1], "importance": 3, "sources": []string{"S1"}})
		}
		b, _ := json.Marshal(map[string]any{"items": items})
		writeTestPipelineChat(w, string(b), "stop")
	}))
	defer server.Close()

	r := &Runner{ai: ai.NewClient(server.URL, "k", "deepseek-chat", 5*time.Second, nil), loc: time.UTC}
	results := map[int]ai.AIItem{}
	batches, err := r.runDetailQueue(context.Background(), &model.DailyRun{ID: "run"}, model.Category{ID: "ai", Name: "AI"}, "", "", [][]indexedSelectedEvent{selected}, results, byRef, true)
	if err != nil {
		t.Fatalf("runDetailQueue: %v", err)
	}
	if len(results) != 4 || batches != 3 {
		t.Fatalf("expected 4 results from 3 top-level/sub batches, got results=%d batches=%d", len(results), batches)
	}
	if atomic.LoadInt32(&calls) != 4 {
		t.Fatalf("expected 2 truncated batch calls + 2 successful half-batch calls = 4 HTTP calls, got %d", calls)
	}

	// Persistent invalid JSON on all batches must terminate without infinite loops.
	badServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeTestPipelineChat(w, "not json", "stop")
	}))
	defer badServer.Close()
	br := &Runner{ai: ai.NewClient(badServer.URL, "k", "deepseek-chat", 5*time.Second, nil), loc: time.UTC}
	bres := map[int]ai.AIItem{}
	_, berr := br.runDetailQueue(context.Background(), &model.DailyRun{ID: "run"}, model.Category{ID: "ai", Name: "AI"}, "", "", [][]indexedSelectedEvent{selected}, bres, byRef, true)
	if berr != nil || len(bres) != 0 {
		t.Fatalf("expected non-fatal batch failures to yield empty results without error, got res=%d err=%v", len(bres), berr)
	}
}

func writeTestPipelineChat(w http.ResponseWriter, content, finish string) {
	_ = json.NewEncoder(w).Encode(map[string]any{
		"choices": []map[string]any{{"message": map[string]any{"content": content}, "finish_reason": finish}},
	})
}

func TestClusterDoesNotMergeDifferentEntityAnchors(t *testing.T) {
	items := []model.Candidate{
		{ID: "a", Title: "OpenAI 发布新模型", RRFScore: 2},
		{ID: "b", Title: "Anthropic 发布新模型", RRFScore: 1},
	}
	clusters := clusterCandidates(items)
	if len(clusters) != 2 {
		t.Fatalf("different entity anchors must not be merged into one cluster: %+v", clusters)
	}
}
