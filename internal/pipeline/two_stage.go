package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/great-magician-01/foundation/internal/ai"
	"github.com/great-magician-01/foundation/internal/model"
	"github.com/great-magician-01/foundation/internal/provider"
	"github.com/great-magician-01/foundation/internal/store"
)

type normalizedSelectedEvent struct {
	title      string
	summary    string
	eventKey   string
	importance int
	sources    []string
}

func normalizeSelectedEvents(events []ai.SelectedEvent, byRef map[string]evidenceEntry) ([]normalizedSelectedEvent, int) {
	out := []normalizedSelectedEvent{}
	invalid := 0
	for _, se := range events {
		title := strings.TrimSpace(StripNUL(se.Title))
		refs := []string{}
		seenRef := map[string]bool{}
		for _, raw := range se.Sources {
			r := strings.ToUpper(strings.TrimSpace(raw))
			if r == "" || seenRef[r] {
				continue
			}
			if _, ok := byRef[r]; !ok {
				continue
			}
			seenRef[r] = true
			refs = append(refs, r)
		}
		if title == "" || len(refs) == 0 {
			invalid++
			continue
		}
		imp := se.Importance
		if imp < 1 {
			imp = 1
		}
		if imp > 5 {
			imp = 5
		}
		cand := normalizedSelectedEvent{
			title: TruncateRunes(title, 300), summary: TruncateRunes(strings.TrimSpace(StripNUL(se.Summary)), 600),
			eventKey: SlugEventKey(se.EventKey, title), importance: imp, sources: refs,
		}
		merged := false
		for i := range out {
			if out[i].eventKey == cand.eventKey || sameStringSet(out[i].sources, cand.sources) || strings.EqualFold(out[i].title, cand.title) {
				out[i].sources = mergeRefsCapped(out[i].sources, cand.sources, 8)
				if cand.importance > out[i].importance {
					out[i].importance = cand.importance
				}
				if out[i].summary == "" {
					out[i].summary = cand.summary
				}
				merged = true
				break
			}
		}
		if !merged {
			out = append(out, cand)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].importance > out[j].importance
	})
	return out, invalid
}

func sameStringSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	m := map[string]bool{}
	for _, x := range a {
		m[x] = true
	}
	for _, y := range b {
		if !m[y] {
			return false
		}
	}
	return true
}

func mergeRefsCapped(a, b []string, capN int) []string {
	out := append([]string(nil), a...)
	seen := map[string]bool{}
	for _, x := range out {
		seen[x] = true
	}
	for _, y := range b {
		if len(out) >= capN {
			break
		}
		if !seen[y] {
			seen[y] = true
			out = append(out, y)
		}
	}
	return out
}

func (r *Runner) loadCandidateExcerpt(ctx context.Context, c model.Candidate) (string, string, string, error) {
	sourceTitle := c.Title
	siteName := HostFromURL(c.URL)
	excerpt := ""
	if c.SourceArtifactID != nil && *c.SourceArtifactID != "" {
		art, err := r.store.GetSource(ctx, *c.SourceArtifactID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return "", "", "", err
		}
		if art != nil {
			if strings.TrimSpace(art.Title) != "" {
				sourceTitle = art.Title
			}
			if strings.TrimSpace(art.SiteName) != "" {
				siteName = art.SiteName
			}
			if strings.TrimSpace(art.ContentMarkdown) != "" {
				excerpt = art.ContentMarkdown
			} else if strings.TrimSpace(art.Summary) != "" {
				excerpt = art.Summary
			}
		}
	}
	if strings.TrimSpace(excerpt) == "" {
		excerpt = firstNonEmptyText(c.Summary, c.Snippet, c.Title)
	}
	return sourceTitle, siteName, strings.TrimSpace(StripNUL(excerpt)), nil
}

// buildEvidenceForRefs loads full excerpts for specific Ref IDs while PRESERVING their Ref labels.
func (r *Runner) buildEvidenceForRefs(ctx context.Context, refs []string, byRef map[string]evidenceEntry, maxExcerptRunes, totalBudget int) ([]ai.Evidence, error) {
	out := []ai.Evidence{}
	remaining := totalBudget
	for _, ref := range refs {
		if remaining < 200 {
			break
		}
		entry, ok := byRef[ref]
		if !ok {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		c := entry.Candidate
		sourceTitle, siteName, excerpt, err := r.loadCandidateExcerpt(ctx, c)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(excerpt) == "" {
			continue
		}
		limit := maxExcerptRunes
		if remaining < limit {
			limit = remaining
		}
		excerpt = TruncateRunes(excerpt, limit)
		remaining -= utf8.RuneCountInString(excerpt)
		published := ""
		if c.PublishedAt != nil {
			published = c.PublishedAt.In(locOrLocal(r.loc)).Format(time.RFC3339)
		}
		entry.Source.Title = sourceTitle
		entry.Source.SiteName = siteName
		byRef[ref] = entry
		out = append(out, ai.Evidence{
			Ref: ref, Title: sourceTitle, URL: c.URL, SiteName: siteName, PublishedAt: published, Provider: c.Provider,
			Summary: TruncateRunes(firstNonEmptyText(c.Summary, c.Snippet), 1000), ContentExcerpt: excerpt,
			HasFullContent: c.FetchStatus == "fetched",
		})
	}
	return out, nil
}

type indexedSelectedEvent struct {
	idx int
	ev  normalizedSelectedEvent
}

func (r *Runner) writeDetailBatch(ctx context.Context, run *model.DailyRun, cat model.Category, winStart, winEnd string, batch []indexedSelectedEvent, byRef map[string]evidenceEntry) (map[int]ai.AIItem, error) {
	specs := make([]ai.DetailEventSpec, 0, len(batch))
	refs := []string{}
	seenRef := map[string]bool{}
	for _, item := range batch {
		specs = append(specs, ai.DetailEventSpec{
			EventKey: item.ev.eventKey, Title: item.ev.title, Summary: item.ev.summary, Importance: item.ev.importance, Sources: append([]string(nil), item.ev.sources...),
		})
		for _, r := range item.ev.sources {
			if !seenRef[r] {
				seenRef[r] = true
				refs = append(refs, r)
			}
		}
	}
	evidence, err := r.buildEvidenceForRefs(ctx, refs, byRef, 2400, 28000)
	if err != nil {
		return nil, err
	}
	if len(evidence) == 0 {
		return nil, errors.New("批次没有可用证据正文或摘要")
	}
	items, err := r.ai.GenerateEventDetails(ctx, ai.DetailBatchInput{
		RunID: run.ID, Kind: cat.ID, Label: cat.Name, Description: cat.Description, FocusAreas: cat.FocusAreas,
		Date: run.EditionDate, WindowStart: winStart, WindowEnd: winEnd, Events: specs, Evidence: evidence,
	})
	if err != nil {
		return nil, err
	}

	usedItem := make([]bool, len(items))
	out := map[int]ai.AIItem{}
	for _, reqEv := range batch {
		pick := -1
		for i, it := range items {
			if !usedItem[i] && strings.TrimSpace(it.EventKey) == reqEv.ev.eventKey {
				pick = i
				break
			}
		}
		if pick < 0 {
			for i, it := range items {
				if !usedItem[i] && SlugEventKey(it.EventKey, it.Title) == reqEv.ev.eventKey {
					pick = i
					break
				}
			}
		}
		if pick < 0 && len(items) == len(batch) {
			for i := range items {
				if !usedItem[i] {
					pick = i
					break
				}
			}
		}
		if pick < 0 {
			continue
		}
		usedItem[pick] = true
		it := items[pick]
		allowed := map[string]bool{}
		for _, r := range reqEv.ev.sources {
			allowed[r] = true
		}
		cleanSources := []string{}
		seenS := map[string]bool{}
		for _, rawS := range it.Sources {
			r := strings.ToUpper(strings.TrimSpace(rawS))
			if allowed[r] && !seenS[r] {
				seenS[r] = true
				cleanSources = append(cleanSources, r)
			}
		}
		if len(cleanSources) == 0 {
			cleanSources = append([]string(nil), reqEv.ev.sources...)
		}
		it.Sources = cleanSources
		it.EventKey = reqEv.ev.eventKey
		if strings.TrimSpace(it.Title) == "" {
			it.Title = reqEv.ev.title
		}
		if strings.TrimSpace(it.Summary) == "" {
			it.Summary = reqEv.ev.summary
		}
		if it.Importance <= 0 {
			it.Importance = reqEv.ev.importance
		}
		out[reqEv.idx] = it
	}
	return out, nil
}

func isFatalDetailErr(ctx context.Context, err error) bool {
	if err == nil {
		return false
	}
	if ctx.Err() != nil {
		return true
	}
	if apiErr, ok := provider.AsAPIError(err); ok {
		return apiErr.HTTPStatus == 401 || apiErr.HTTPStatus == 402 || apiErr.HTTPStatus == 403
	}
	return false
}

func summarizeSavedCategoryStat(label string, rs *model.RunSection) map[string]any {
	m := map[string]any{"label": label, "published_items": 0, "section_status": rs.Status, "reused_completed": true}
	if rs != nil {
		m["section_status"] = rs.Status
		var sec model.GeneratedSection
		if json.Unmarshal(rs.Payload, &sec) == nil {
			m["published_items"] = len(sec.Items)
			m["section_status"] = sec.Status
		}
	}
	return m
}

func (r *Runner) generateCategorySection(ctx context.Context, run *model.DailyRun, cat model.Category, candidates []model.Candidate, stat model.ScopeSearchStat) (map[string]any, error) {
	statsOut := map[string]any{"label": cat.Name, "candidates_total": len(candidates), "events_found": 0, "published_items": 0, "invalid_dropped": 0, "overflow_events": 0}
	if len(candidates) == 0 {
		if stat.Completed == 0 && stat.Failed > 0 {
			return statsOut, fmt.Errorf("所有搜索查询均失败：%s", stat.LastError)
		}
		if stat.Completed == 0 && stat.Failed == 0 {
			return statsOut, errors.New("未生成搜索查询")
		}
		return statsOut, errors.New("未检索到候选内容")
	}
	settings, err := r.store.GetSettings(ctx)
	if err != nil {
		return statsOut, err
	}
	winStart, winEnd := lookbackWindowStrings(run.EditionDate, settings.LookbackHours, r.loc, time.Now())
	maxCards := minInt(90, maxInt(40, cat.MaxItems*6))
	cardCands := diverseOrder(candidates, maxCards)

	cards := make([]ai.EventCandidateCard, 0, len(cardCands))
	byRef := map[string]evidenceEntry{}
	for _, c := range cardCands {
		ref := fmt.Sprintf("S%d", len(cards)+1)
		published := ""
		if c.PublishedAt != nil {
			published = c.PublishedAt.In(locOrLocal(r.loc)).Format(time.RFC3339)
		}
		summary := TruncateRunes(firstNonEmptyText(c.Summary, c.Snippet, c.Title), 360)
		siteName := HostFromURL(c.URL)
		cards = append(cards, ai.EventCandidateCard{
			Ref: ref, Title: c.Title, URL: c.URL, SiteName: siteName, PublishedAt: published, Provider: c.Provider,
			Summary: summary, HasFullContent: c.FetchStatus == "fetched",
		})
		byRef[ref] = evidenceEntry{
			Ref: ref, Candidate: c,
			Source: model.GeneratedSource{
				SourceKey: ref, Title: c.Title, URL: c.URL, NormalizedURL: c.NormalizedURL, SiteName: siteName,
				PublishedAt: c.PublishedAt, Provider: c.Provider, SourceArtifactID: c.SourceArtifactID,
			},
		}
	}
	statsOut["stage1_cards"] = len(cards)

	recentRows, recErr := r.store.RecentEventRefs(ctx, cat.ID, 20)
	recentEvents := []ai.RecentEventRef{}
	if recErr == nil {
		for _, rr := range recentRows {
			recentEvents = append(recentEvents, ai.RecentEventRef{Title: rr.Title, EventKey: rr.EventKey})
		}
	} else {
		r.logRun(ctx, run.ID, "warn", "读取近期已报道事件失败，继续按本轮候选整理", "category", cat.ID, "error", recErr.Error())
	}

	sel, err := r.ai.SelectEvents(ctx, ai.EventSelectionInput{
		RunID: run.ID, Kind: cat.ID, Label: cat.Name, Description: cat.Description, FocusAreas: cat.FocusAreas,
		Date: run.EditionDate, WindowStart: winStart, WindowEnd: winEnd, LookbackHours: settings.LookbackHours,
		MaxItems: cat.MaxItems, Cards: cards, RecentEvents: recentEvents,
	})
	if err != nil {
		return statsOut, err
	}
	validEvents, invalidDropped := normalizeSelectedEvents(sel.Events, byRef)
	statsOut["events_found"] = len(validEvents)
	statsOut["invalid_dropped"] = invalidDropped
	discovered := make([]map[string]any, 0, minInt(100, len(validEvents)))
	for i, ev := range validEvents {
		if i >= 100 {
			break
		}
		discovered = append(discovered, map[string]any{"title": ev.title, "importance": ev.importance})
	}
	statsOut["discovered"] = discovered

	selectedCount := minInt(len(validEvents), cat.MaxItems)
	statsOut["overflow_events"] = maxInt(0, len(validEvents)-selectedCount)
	if selectedCount == 0 {
		return statsOut, errors.New("模型未返回可验证的新闻条目")
	}
	selected := make([]indexedSelectedEvent, 0, selectedCount)
	for i := 0; i < selectedCount; i++ {
		selected = append(selected, indexedSelectedEvent{idx: i, ev: validEvents[i]})
	}

	results := map[int]ai.AIItem{}
	batchesTotal := 0
	// Pass 1: batches of 4, splitting failing batches in half (bounded by batch size).
	initialQueue := [][]indexedSelectedEvent{}
	for i := 0; i < len(selected); i += 4 {
		end := minInt(len(selected), i+4)
		initialQueue = append(initialQueue, selected[i:end])
	}
	b1, err := r.runDetailQueue(ctx, run, cat, winStart, winEnd, initialQueue, results, byRef, true)
	batchesTotal += b1
	if err != nil {
		return statsOut, err
	}
	// Pass 2: one bounded retry pass in pairs for any events still missing a detail item.
	missing := []indexedSelectedEvent{}
	for _, item := range selected {
		if _, ok := results[item.idx]; !ok {
			missing = append(missing, item)
		}
	}
	if len(missing) > 0 {
		retryQueue := [][]indexedSelectedEvent{}
		for i := 0; i < len(missing); i += 2 {
			end := minInt(len(missing), i+2)
			retryQueue = append(retryQueue, missing[i:end])
		}
		b2, err := r.runDetailQueue(ctx, run, cat, winStart, winEnd, retryQueue, results, byRef, false)
		batchesTotal += b2
		if err != nil {
			return statsOut, err
		}
	}

	aiItems := []ai.AIItem{}
	for i := 0; i < selectedCount; i++ {
		if it, ok := results[i]; ok {
			aiItems = append(aiItems, it)
		}
	}
	missingDetails := selectedCount - len(aiItems)
	statsOut["batches_total"] = batchesTotal
	statsOut["missing_details"] = missingDetails

	section, droppedConv := convertAISection(ai.AISection{BriefMarkdown: sel.BriefMarkdown, Items: aiItems}, byRef, cat.ID, nil, cat.MaxItems)
	statsOut["dropped_invalid_items"] = droppedConv
	totalDrop := missingDetails + droppedConv
	if len(section.Items) > 0 {
		if totalDrop > 0 {
			section.Status = model.SectionPartial
			if section.ErrorSummary == "" {
				section.ErrorSummary = fmt.Sprintf("事件整理中有 %d 条未能生成有效内容，已保留其余有效条目", totalDrop)
			}
		} else {
			section.Status = model.SectionReady
			section.ErrorSummary = ""
		}
	}
	if section.Status == model.SectionFailed || len(section.Items) == 0 {
		errMsg := firstNonEmptyText(section.ErrorSummary, "模型未返回可验证的新闻条目")
		return statsOut, errors.New(errMsg)
	}
	payload, _ := json.Marshal(section)
	if err := r.store.SaveRunSection(ctx, model.RunSection{RunID: run.ID, SectionKey: cat.ID, Kind: cat.ID, Status: "completed", Payload: payload, ErrorSummary: section.ErrorSummary}); err != nil {
		return statsOut, err
	}
	if err := ctx.Err(); err != nil {
		return statsOut, err
	}
	statsOut["published_items"] = len(section.Items)
	statsOut["section_status"] = section.Status
	r.logRun(ctx, run.ID, "info", fmt.Sprintf("%s 已生成 %d 条事件", cat.Name, len(section.Items)), "category", cat.ID, "items", len(section.Items))
	if section.Status == model.SectionPartial {
		r.logRun(ctx, run.ID, "warn", section.ErrorSummary, "category", cat.ID)
	}
	return statsOut, nil
}

func (r *Runner) runDetailQueue(ctx context.Context, run *model.DailyRun, cat model.Category, winStart, winEnd string, queue [][]indexedSelectedEvent, results map[int]ai.AIItem, byRef map[string]evidenceEntry, splitOnError bool) (int, error) {
	batches := 0
	for len(queue) > 0 {
		batch := queue[0]
		queue = queue[1:]
		if len(batch) == 0 {
			continue
		}
		batches++
		res, err := r.writeDetailBatch(ctx, run, cat, winStart, winEnd, batch, byRef)
		if err != nil {
			if isFatalDetailErr(ctx, err) {
				return batches, err
			}
			if splitOnError && len(batch) > 1 {
				mid := len(batch) / 2
				left := append([]indexedSelectedEvent(nil), batch[:mid]...)
				right := append([]indexedSelectedEvent(nil), batch[mid:]...)
				queue = append([][]indexedSelectedEvent{left, right}, queue...)
				continue
			}
			continue
		}
		for k, v := range res {
			results[k] = v
		}
	}
	return batches, nil
}
