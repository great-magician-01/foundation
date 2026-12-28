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
	completedCount, failedCount, candidatesInserted := 0, 0, 0
	outOfWindowSkipped := 0
	now := time.Now()
	providers := map[string]int{}
	lastError := ""

	for _, qt := range plan.Queries {
		if completed[qt.QueryHash] {
			completedCount++
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		resp, err := r.router.Search(ctx, provider.SearchRequest{RunID: run.ID, Query: qt.Query, MaxResults: qt.MaxResults})
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			failedCount++
			lastError = err.Error()
			if recErr := r.store.RecordQueryResult(ctx, run.ID, qt.QueryHash, qt.SectionKind, qt.FollowRunID, qt.Query, "", model.FollowFailed, 0, err.Error()); recErr != nil {
				return recErr
			}
			r.logRun(ctx, run.ID, "warn", "搜索查询失败", "section", qt.SectionKind, "follow_run_id", qt.FollowRunID, "error", err.Error())
			continue
		}
		providerName := resp.Provider
		if providerName == "" {
			providerName = "unknown"
		}
		providers[providerName]++
		candidates := make([]model.Candidate, 0, len(resp.Results))
		for _, res := range resp.Results {
			if err := ctx.Err(); err != nil {
				return err
			}
			if !withinLookbackWindow(res.PublishedAt, run.EditionDate, settings.LookbackHours, r.loc, now) {
				outOfWindowSkipped++
				continue
			}
			normalized, nerr := NormalizeURL(res.URL)
			if nerr != nil {
				continue
			}
			title := strings.TrimSpace(StripNUL(res.Title))
			if title == "" {
				title = StripNUL(res.URL)
			}
			site := strings.TrimSpace(StripNUL(res.SiteName))
			if site == "" {
				site = HostFromURL(normalized)
			}
			raw := res.Raw
			if len(raw) == 0 {
				raw = json.RawMessage("{}")
			}
			candidates = append(candidates, model.Candidate{
				ID: uuid.NewString(), RunID: run.ID, SectionKind: qt.SectionKind, FollowRunID: qt.FollowRunID, QueryHash: qt.QueryHash,
				URL: res.URL, NormalizedURL: normalized, URLHash: URLHash(normalized), Title: TruncateRunes(title, 500),
				Snippet: StripNUL(TruncateRunes(res.Snippet, 4000)), Summary: StripNUL(TruncateRunes(res.Summary, 6000)), PublishedAt: res.PublishedAt,
				Provider: providerName, Score: res.Score, Authority: res.Authority, Raw: raw,
			})
		}
		inserted, err := r.store.InsertCandidates(ctx, run.ID, candidates)
		if err != nil {
			return err
		}
		if err := r.store.RecordQueryResult(ctx, run.ID, qt.QueryHash, qt.SectionKind, qt.FollowRunID, qt.Query, providerName, "completed", inserted, ""); err != nil {
			return err
		}
		completed[qt.QueryHash] = true
		completedCount++
		candidatesInserted += inserted
	}

	summary := map[string]any{"total": len(plan.Queries), "completed": completedCount, "failed": failedCount, "candidates": candidatesInserted, "providers": providers, "out_of_window_skipped": outOfWindowSkipped}
	if len(plan.Queries) > 0 && completedCount == 0 && failedCount > 0 {
		msg := "所有搜索查询均失败"
		if lastError != "" {
			msg += "：" + lastError
		}
		if err := r.store.FailStage(ctx, run.ID, model.StageSearch, msg); err != nil {
			return err
		}
		r.logRun(ctx, run.ID, "error", msg)
		return nil
	}
	if err := r.store.CompleteStage(ctx, run.ID, model.StageSearch, summary); err != nil {
		return err
	}
	if failedCount > 0 {
		r.logRun(ctx, run.ID, "warn", fmt.Sprintf("搜索完成：%d 个成功，%d 个失败，新增 %d 个候选", completedCount, failedCount, candidatesInserted), "failed", failedCount)
	} else {
		r.logRun(ctx, run.ID, "info", fmt.Sprintf("搜索完成：%d 个查询，新增 %d 个候选", completedCount, candidatesInserted), "candidates", candidatesInserted)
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
		rankCandidates(pending)
		for _, c := range pending {
			if used >= budget {
				break
			}
			selectedIDs = append(selectedIDs, c.ID)
			used++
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
	if err := r.store.CompleteStage(ctx, run.ID, model.StageFetch, map[string]any{"selected": len(toFetch), "fetched": fetched, "summary_only": summaryOnly}); err != nil {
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
