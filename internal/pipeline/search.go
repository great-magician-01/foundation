package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/great-magician-01/foundation/internal/model"
	"github.com/great-magician-01/foundation/internal/provider"
)

func (r *Runner) runSearchStage(ctx context.Context, run *model.DailyRun) error {
	done, err := r.stageDone(ctx, run.ID, model.StageSearch)
	if err != nil {
		return err
	}
	if done {
		return nil
	}
	settings, err := r.store.GetSettings(ctx)
	if err != nil {
		return err
	}
	if err := r.beginStage(ctx, run.ID, model.StageSearch); err != nil {
		return err
	}
	plan, err := r.loadPlan(ctx, run.ID)
	if err != nil {
		return err
	}
	completed, err := r.store.GetCompletedQueries(ctx, run.ID)
	if err != nil {
		return err
	}
	priorScopes, err := r.store.GetRunSearchScopes(ctx, run.ID)
	if err != nil {
		return err
	}
	cats, err := r.store.ListCategories(ctx)
	if err != nil {
		return err
	}
	catByID := map[string]model.Category{}
	catOrder := []string{}
	for _, c := range cats {
		if c.Enabled {
			catByID[c.ID] = c
			catOrder = append(catOrder, c.ID)
		}
	}
	catStats := map[string]*scopeSearchStats{}
	for _, id := range catOrder {
		catStats[id] = &scopeSearchStats{ScopeKey: "cat:" + id, SectionKind: id, Label: catByID[id].Name, PlannerMode: "static"}
	}

	providers := map[string]int{}
	now := time.Now()
	lookbackHours := settings.LookbackHours
	agentScopeCount := 0

	// 1) Agent tool-loop scopes for normal categories.
	for _, qt := range plan.Queries {
		if !qt.Agent {
			continue
		}
		cat, ok := catByID[qt.SectionKind]
		if !ok {
			continue
		}
		scopeKey := "cat:" + cat.ID
		if sc, ok := priorScopes[scopeKey]; ok && sc.Status == "completed" {
			var st scopeSearchStats
			if json.Unmarshal(sc.Summary, &st) == nil && st.SectionKind != "" {
				catStats[cat.ID] = &st
			}
			agentScopeCount++
			continue
		}
		st, err := r.runAgentCategoryScope(ctx, run, cat, qt, lookbackHours, now, completed, providers)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		scopeStatus := "completed"
		if st.QueriesCompleted == 0 && st.QueriesFailed > 0 {
			scopeStatus = "failed"
		}
		sumBytes, _ := json.Marshal(st)
		if err := r.store.CompleteRunSearchScope(ctx, model.RunSearchScope{
			RunID: run.ID, ScopeKey: scopeKey, SectionKind: cat.ID, Status: scopeStatus, Summary: sumBytes,
		}); err != nil {
			return err
		}
		catStats[cat.ID] = &st
		agentScopeCount++
	}

	// 2) Static queries (legacy plans, non-AI fallback plans, and follow-up tasks).
	staticIdx := 0
	for _, qt := range plan.Queries {
		if qt.Agent || completed[qt.QueryHash] {
			continue
		}
		cat, hasCat := catByID[qt.SectionKind]
		statKey := qt.SectionKind
		topic := "general"
		excludeDomains := []string{}
		prefDomains := []string{}
		goal := qt.SectionKind
		if qt.FollowRunID != "" || qt.SectionKind == model.SectionFollow {
			statKey = model.SectionFollow
			if _, ok := catStats[statKey]; !ok {
				catStats[statKey] = &scopeSearchStats{ScopeKey: "follow", SectionKind: model.SectionFollow, Label: "关注追踪", PlannerMode: "follow_static"}
			}
			goal = "关注主题最新进展"
		} else if hasCat {
			excludeDomains = cat.ExcludeDomains
			prefDomains = cat.PreferredDomains
			goal = strings.TrimSpace(cat.Name + " " + cat.Description)
			if cat.SearchTopic == "news" || (cat.SearchTopic != "general" && staticIdx%2 == 1) {
				topic = "news"
			}
			if catStats[cat.ID] == nil {
				catStats[cat.ID] = &scopeSearchStats{ScopeKey: "cat:" + cat.ID, SectionKind: cat.ID, Label: cat.Name, PlannerMode: "fallback_no_ai_key"}
			}
			catStats[cat.ID].PlannerMode = "fallback_no_ai_key"
		}
		st := catStats[statKey]
		if st == nil {
			st = &scopeSearchStats{ScopeKey: "static:" + statKey, SectionKind: statKey, Label: statKey, PlannerMode: "static"}
			catStats[statKey] = st
			catOrder = append(catOrder, statKey)
		}
		req := r.newSearchRequest(run.ID, qt.Query, qt.MaxResults, "", topic, nil, "prefer", excludeDomains, goal, run.EditionDate, lookbackHours, now)
		_, _, provName, err := r.executeAndStoreSearch(ctx, run, req, qt.QueryHash, qt.SectionKind, qt.FollowRunID, qt.Query, prefDomains, st, completed, lookbackHours, now)
		staticIdx++
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if isStoreError(err) {
				return err
			}
			continue
		}
		providers[provName]++
	}

	// 3) Aggregate funnel numbers with DB ground truth for queries and candidates.
	scopeDBStats, err := r.store.GetScopeSearchStats(ctx, run.ID)
	if err != nil {
		return err
	}
	totalCompleted, totalFailed := 0, 0
	for _, s := range scopeDBStats {
		totalCompleted += s.Completed
		totalFailed += s.Failed
	}
	allCands, err := r.store.ListCandidates(ctx, run.ID)
	if err != nil {
		return err
	}
	totalCandidates := len(allCands)
	candBySection := map[string]int{}
	for _, c := range allCands {
		k := c.SectionKind
		if c.FollowRunID != "" {
			k = model.SectionFollow
		}
		candBySection[k]++
	}

	outOfWindow, excludedDomain, undated, rawResults, toolRounds, searchToolCalls, fetchToolCalls, fallbackScopes := 0, 0, 0, 0, 0, 0, 0, 0
	byCategory := map[string]any{}
	orderedKeys := append([]string(nil), catOrder...)
	if _, ok := catStats[model.SectionFollow]; ok {
		orderedKeys = append(orderedKeys, model.SectionFollow)
	}
	for _, key := range orderedKeys {
		st := catStats[key]
		if st == nil {
			continue
		}
		outOfWindow += st.OutOfWindowSkipped
		excludedDomain += st.ExcludedDomainSkipped
		undated += st.UndatedCandidates
		rawResults += st.RawResults
		toolRounds += st.ToolRounds
		searchToolCalls += st.SearchToolCalls
		fetchToolCalls += st.FetchToolCalls
		if strings.HasPrefix(st.PlannerMode, "fallback") {
			fallbackScopes++
		}
		b, _ := json.Marshal(st)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		m["candidates"] = candBySection[key]
		byCategory[key] = m
	}

	summary := map[string]any{
		"total": len(plan.Queries), "completed": totalCompleted, "failed": totalFailed, "candidates": totalCandidates,
		"providers": providers, "out_of_window_skipped": outOfWindow, "excluded_domain_skipped": excludedDomain,
		"raw_results": rawResults, "undated_candidates": undated, "agent_scopes": agentScopeCount,
		"fallback_scopes": fallbackScopes, "tool_rounds": toolRounds, "search_tool_calls": searchToolCalls,
		"fetch_tool_calls": fetchToolCalls, "by_category": byCategory,
	}
	if len(plan.Queries) > 0 && totalCompleted == 0 && totalFailed > 0 {
		lastError := ""
		for _, s := range scopeDBStats {
			if s.Failed > 0 && s.LastError != "" {
				lastError = s.LastError
			}
		}
		msg := "所有搜索查询均失败"
		if lastError != "" {
			msg += "：" + lastError
		}
		if err := r.store.FailStage(ctx, run.ID, model.StageSearch, msg); err != nil {
			return err
		}
		// Persist summary separately so run detail still shows funnel for failed searches via logs; keep FailStage summary semantics.
		r.logRun(ctx, run.ID, "error", msg)
		return nil
	}
	if err := r.store.CompleteStage(ctx, run.ID, model.StageSearch, summary); err != nil {
		return err
	}
	if totalFailed > 0 {
		r.logRun(ctx, run.ID, "warn", fmt.Sprintf("搜索完成：%d 个查询成功，%d 个失败，累计 %d 个去重候选", totalCompleted, totalFailed, totalCandidates), "failed", totalFailed)
	} else {
		r.logRun(ctx, run.ID, "info", fmt.Sprintf("搜索完成：%d 个查询成功，累计 %d 个去重候选", totalCompleted, totalCandidates), "candidates", totalCandidates)
	}
	return nil
}

func (r *Runner) runFetchStage(ctx context.Context, run *model.DailyRun) error {
	done, err := r.stageDone(ctx, run.ID, model.StageFetch)
	if err != nil {
		return err
	}
	if done {
		return nil
	}
	if err := r.beginStage(ctx, run.ID, model.StageFetch); err != nil {
		return err
	}
	cats, err := r.store.ListCategories(ctx)
	if err != nil {
		return err
	}
	catByID := map[string]model.Category{}
	for _, c := range cats {
		catByID[c.ID] = c
	}
	candidates, err := r.store.ListCandidates(ctx, run.ID)
	if err != nil {
		return err
	}
	groups := map[string][]model.Candidate{}
	for _, c := range candidates {
		key := c.SectionKind + "|" + c.FollowRunID
		groups[key] = append(groups[key], c)
	}
	var selectedIDs []string
	for key, items := range groups {
		budget := 3
		parts := strings.SplitN(key, "|", 2)
		if len(parts) == 2 && parts[1] == "" {
			if cat, ok := catByID[parts[0]]; ok {
				budget = cat.MaxFetches
			}
		}
		used := 0
		pending := []model.Candidate{}
		for _, c := range items {
			if c.FetchSelected {
				used++
			}
			if !c.FetchSelected && c.FetchStatus == "pending" {
				pending = append(pending, c)
			}
		}
		remaining := budget - used
		if remaining > 0 {
			isFollow := len(parts) == 2 && parts[1] != ""
			if isFollow {
				rankCandidates(pending)
				for _, c := range pending {
					if remaining <= 0 {
						break
					}
					selectedIDs = append(selectedIDs, c.ID)
					used++
					remaining--
				}
			} else {
				for _, id := range diverseFetchIDs(pending, remaining) {
					selectedIDs = append(selectedIDs, id)
					used++
				}
			}
		}
	}
	if err := r.store.MarkCandidatesSelected(ctx, selectedIDs); err != nil {
		return err
	}
	selectedSet := map[string]bool{}
	for _, id := range selectedIDs {
		selectedSet[id] = true
	}
	toFetch := []model.Candidate{}
	for _, c := range candidates {
		if c.FetchSelected && (c.FetchStatus == "selected" || c.FetchStatus == "pending") {
			toFetch = append(toFetch, c)
			continue
		}
		if selectedSet[c.ID] {
			c.FetchSelected = true
			c.FetchStatus = "selected"
			toFetch = append(toFetch, c)
		}
	}
	r.logRun(ctx, run.ID, "info", fmt.Sprintf("开始抓取正文，共 %d 个入选候选", len(toFetch)), "selected", len(toFetch))
	fetched, summaryOnly := 0, 0
	for _, c := range toFetch {
		if err := ctx.Err(); err != nil {
			return err
		}
		fetchResp, ferr := r.router.Fetch(ctx, provider.FetchRequest{RunID: run.ID, URL: c.URL, Title: c.Title, Site: HostFromURL(c.URL)})
		if ferr == nil {
			content := StripNUL(TruncateRunes(fetchResp.ContentMarkdown, 200000))
			hash := fetchResp.ContentHash
			if hash == "" {
				hash = HashString(content)
			}
			title := strings.TrimSpace(fetchResp.Title)
			if title == "" {
				title = c.Title
			}
			site := strings.TrimSpace(fetchResp.SiteName)
			if site == "" {
				site = HostFromURL(c.URL)
			}
			artifact := model.SourceArtifact{
				ID: uuid.NewString(), NormalizedURL: c.NormalizedURL, URL: c.URL, URLHash: c.URLHash, Title: TruncateRunes(title, 500),
				SiteName: site, PublishedAt: c.PublishedAt, Provider: fetchResp.Provider, ContentMarkdown: content, Summary: c.Summary,
				ContentHash: hash, FetchStatus: "fetched", Raw: fetchResp.Raw,
			}
			if err := r.store.SaveCandidateArtifact(ctx, c.ID, artifact, "fetched"); err != nil {
				return err
			}
			fetched++
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		summary := firstNonEmptyText(c.Summary, c.Snippet)
		title := c.Title
		if title == "" {
			title = c.URL
		}
		artifact := model.SourceArtifact{
			ID: uuid.NewString(), NormalizedURL: c.NormalizedURL, URL: c.URL, URLHash: c.URLHash, Title: TruncateRunes(title, 500),
			SiteName: HostFromURL(c.URL), PublishedAt: c.PublishedAt, Provider: c.Provider, ContentMarkdown: "", Summary: summary,
			ContentHash: HashString(summary), FetchStatus: "summary_only", Raw: json.RawMessage("{}"),
		}
		if err := r.store.SaveCandidateArtifact(ctx, c.ID, artifact, "summary_only"); err != nil {
			return err
		}
		summaryOnly++
	}
	finalCands, lerr := r.store.ListCandidates(ctx, run.ID)
	byCatFetch := map[string]map[string]any{}
	if lerr == nil {
		for _, c := range finalCands {
			k := c.SectionKind
			if c.FollowRunID != "" {
				k = model.SectionFollow
			}
			m := byCatFetch[k]
			if m == nil {
				m = map[string]any{}
				byCatFetch[k] = m
			}
			m["candidates"] = intVal(m["candidates"]) + 1
			if c.FetchSelected {
				m["selected_total"] = intVal(m["selected_total"]) + 1
			}
			if c.FetchStatus == "fetched" {
				m["fetched_total"] = intVal(m["fetched_total"]) + 1
			}
			if c.FetchStatus == "summary_only" {
				m["summary_only_total"] = intVal(m["summary_only_total"]) + 1
			}
		}
	}
	if err := r.store.CompleteStage(ctx, run.ID, model.StageFetch, map[string]any{"selected": len(toFetch), "fetched": fetched, "summary_only": summaryOnly, "by_category": byCatFetch}); err != nil {
		return err
	}
	r.logRun(ctx, run.ID, "info", fmt.Sprintf("正文抓取完成：%d 篇成功，%d 篇仅保留摘要", fetched, summaryOnly), "fetched", fetched, "summary_only", summaryOnly)
	return nil
}

func firstNonEmptyText(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
