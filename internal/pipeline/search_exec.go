package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/great-magician-01/foundation/internal/model"
	"github.com/great-magician-01/foundation/internal/provider"
)

type searchStoreError struct{ err error }

func (e *searchStoreError) Error() string { return e.err.Error() }
func (e *searchStoreError) Unwrap() error { return e.err }

func storeErr(err error) error {
	if err == nil {
		return nil
	}
	return &searchStoreError{err: err}
}

func isStoreError(err error) bool {
	var se *searchStoreError
	return errors.As(err, &se)
}

type scopeSearchStats struct {
	ScopeKey              string `json:"scope_key"`
	SectionKind           string `json:"section_kind"`
	FollowRunID           string `json:"follow_run_id,omitempty"`
	Label                 string `json:"label"`
	PlannerMode           string `json:"planner_mode"`
	ToolRounds            int    `json:"tool_rounds"`
	SearchToolCalls       int    `json:"search_tool_calls"`
	FetchToolCalls        int    `json:"fetch_tool_calls"`
	QueriesCompleted      int    `json:"queries_completed"`
	QueriesFailed         int    `json:"queries_failed"`
	RawResults            int    `json:"raw_results"`
	OutOfWindowSkipped    int    `json:"out_of_window_skipped"`
	ExcludedDomainSkipped int    `json:"excluded_domain_skipped"`
	UndatedCandidates     int    `json:"undated_candidates"`
	CandidatesInserted    int    `json:"candidates_inserted"`
	AgentSummary          string `json:"agent_summary,omitempty"`
	FallbackReason        string `json:"fallback_reason,omitempty"`
}

func (r *Runner) newSearchRequest(runID, query string, maxResults int, lang, topic string, includeDomains []string, domainMode string, excludeDomains []string, goal, editionDate string, lookbackHours int, now time.Time) provider.SearchRequest {
	startDate, endDate := "", ""
	if start, end, ok := lookbackWindowBounds(editionDate, lookbackHours, r.loc, now); ok {
		loc := r.loc
		if loc == nil {
			loc = time.Local
		}
		startDate = start.In(loc).AddDate(0, 0, -1).Format("2006-01-02")
		endDate = end.In(loc).AddDate(0, 0, 1).Format("2006-01-02")
	}
	if topic != "news" {
		topic = "general"
	}
	return provider.SearchRequest{
		RunID:          runID,
		Query:          query,
		MaxResults:     maxResults,
		Topic:          topic,
		StartDate:      startDate,
		EndDate:        endDate,
		Language:       lang,
		IncludeDomains: includeDomains,
		DomainMode:     domainMode,
		ExcludeDomains: excludeDomains,
		Goal:           goal,
	}
}

func (r *Runner) executeAndStoreSearch(ctx context.Context, run *model.DailyRun, req provider.SearchRequest, queryHash, sectionKind, followRunID, queryText string, preferredDomains []string, st *scopeSearchStats, completed map[string]bool, lookbackHours int, now time.Time) ([]model.Candidate, int, string, error) {
	if st == nil {
		st = &scopeSearchStats{SectionKind: sectionKind}
	}
	if r.router == nil {
		err := provider.ErrNoSearchProvider
		st.QueriesFailed++
		if recErr := r.store.RecordQueryResult(ctx, run.ID, queryHash, sectionKind, followRunID, queryText, "", "failed", 0, err.Error()); recErr != nil {
			return nil, 0, "", storeErr(recErr)
		}
		return nil, 0, "", err
	}
	resp, err := r.router.Search(ctx, req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, "", ctx.Err()
		}
		st.QueriesFailed++
		if recErr := r.store.RecordQueryResult(ctx, run.ID, queryHash, sectionKind, followRunID, queryText, "", "failed", 0, err.Error()); recErr != nil {
			return nil, 0, "", recErr
		}
		r.logRun(ctx, run.ID, "warn", "搜索查询失败", "section", sectionKind, "follow_run_id", followRunID, "error", err.Error())
		return nil, 0, "", err
	}
	providerName := resp.Provider
	if providerName == "" {
		providerName = "unknown"
	}
	st.RawResults += len(resp.Results)
	candidates := make([]model.Candidate, 0, len(resp.Results))
	for i, res := range resp.Results {
		if ctx.Err() != nil {
			return nil, 0, providerName, ctx.Err()
		}
		if isExcludedDomainURL(res.URL, req.ExcludeDomains) {
			st.ExcludedDomainSkipped++
			continue
		}
		if !withinLookbackWindow(res.PublishedAt, run.EditionDate, lookbackHours, r.loc, now) {
			st.OutOfWindowSkipped++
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
		w := 1.0 / (60.0 + float64(i+1))
		if res.PublishedAt == nil {
			w *= 0.7
			st.UndatedCandidates++
		}
		if hostMatchesAnyDomain(site, preferredDomains) || hostMatchesAnyDomain(HostFromURL(normalized), preferredDomains) {
			w += 0.004
		}
		candidates = append(candidates, model.Candidate{
			ID: uuid.NewString(), RunID: run.ID, SectionKind: sectionKind, FollowRunID: followRunID, QueryHash: queryHash,
			URL: res.URL, NormalizedURL: normalized, URLHash: URLHash(normalized), Title: TruncateRunes(title, 500),
			Snippet: StripNUL(TruncateRunes(res.Snippet, 4000)), Summary: StripNUL(TruncateRunes(res.Summary, 6000)), PublishedAt: res.PublishedAt,
			Provider: providerName, Score: res.Score, Authority: res.Authority, RRFScore: w * 100.0, HitCount: 1, Raw: raw,
		})
	}
	inserted, err := r.store.InsertCandidates(ctx, run.ID, candidates)
	if err != nil {
		return nil, 0, providerName, storeErr(err)
	}
	if err := r.store.RecordQueryResult(ctx, run.ID, queryHash, sectionKind, followRunID, queryText, providerName, "completed", inserted, ""); err != nil {
		return nil, 0, providerName, storeErr(err)
	}
	if completed != nil {
		completed[queryHash] = true
	}
	st.QueriesCompleted++
	st.CandidatesInserted += inserted
	return candidates, inserted, providerName, nil
}

func intVal(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	default:
		return 0
	}
}
