package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/great-magician-01/foundation/internal/ai"
	"github.com/great-magician-01/foundation/internal/model"
)

type QueryTask struct {
	Query       string `json:"query"`
	SectionKind string `json:"section_kind"`
	FollowRunID string `json:"follow_run_id,omitempty"`
	QueryHash   string `json:"query_hash"`
	MaxResults  int    `json:"max_results"`
	Agent       bool   `json:"agent,omitempty"`
	MaxQueries  int    `json:"max_queries,omitempty"`
}

type RunPlan struct {
	Queries []QueryTask `json:"queries"`
}

func queryHash(sectionKind, followRunID, query string) string {
	return HashString(sectionKind + "|" + followRunID + "|" + strings.TrimSpace(query))
}

func (r *Runner) runPullStage(ctx context.Context, run *model.DailyRun) error {
	done, err := r.stageDone(ctx, run.ID, model.StagePull)
	if err != nil {
		return err
	}
	if done {
		return nil
	}
	if err := r.beginStage(ctx, run.ID, model.StagePull); err != nil {
		return err
	}
	if !r.cloud.Enabled() {
		if err := r.store.CompleteStage(ctx, run.ID, model.StagePull, map[string]any{"skipped": true, "reason": "cloud_not_configured"}); err != nil {
			return err
		}
		r.logRun(ctx, run.ID, "info", "未配置云端同步，跳过关注任务拉取")
		return nil
	}
	settings, err := r.store.GetSettings(ctx)
	if err != nil {
		return err
	}
	tasks, err := r.cloud.PullFollowRuns(ctx, run.EditionDate, settings.FollowPullLimit)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		msg := "拉取云端关注任务失败：" + err.Error()
		if failErr := r.store.FailStage(ctx, run.ID, model.StagePull, msg); failErr != nil {
			return failErr
		}
		r.logRun(ctx, run.ID, "warn", msg)
		return nil
	}
	clean := make([]model.FollowTask, 0, len(tasks))
	seen := map[string]bool{}
	for _, t := range tasks {
		t.FollowRunID = strings.TrimSpace(StripNUL(t.FollowRunID))
		t.FollowUpID = strings.TrimSpace(StripNUL(t.FollowUpID))
		t.SelectedText = strings.TrimSpace(StripNUL(t.SelectedText))
		t.Mode = strings.TrimSpace(StripNUL(t.Mode))
		t.TargetEditionDate = strings.TrimSpace(StripNUL(t.TargetEditionDate))
		t.SourceEditionDate = StripNUL(t.SourceEditionDate)
		if t.FollowRunID == "" || t.SelectedText == "" || t.FollowUpID == "" || seen[t.FollowRunID] {
			continue
		}
		if t.Mode != model.FollowOnce && t.Mode != model.FollowContinuous {
			continue
		}
		seen[t.FollowRunID] = true
		t.SelectedText = TruncateRunes(t.SelectedText, 4000)
		t.Prefix = TruncateRunes(StripNUL(t.Prefix), 1500)
		t.Suffix = TruncateRunes(StripNUL(t.Suffix), 1500)
		t.Note = TruncateRunes(StripNUL(t.Note), 1000)
		t.SourceItemTitle = TruncateRunes(StripNUL(t.SourceItemTitle), 500)
		if t.TargetEditionDate == "" {
			t.TargetEditionDate = run.EditionDate
		}
		if len(t.Raw) == 0 {
			t.Raw = json.RawMessage("{}")
		}
		if len(t.History) == 0 {
			t.History = json.RawMessage("[]")
		}
		clean = append(clean, t)
	}
	if err := r.store.UpsertPulledFollowTasks(ctx, run.ID, clean); err != nil {
		return err
	}
	if err := r.store.CompleteStage(ctx, run.ID, model.StagePull, map[string]any{"pulled": len(clean), "received": len(tasks)}); err != nil {
		return err
	}
	r.logRun(ctx, run.ID, "info", fmt.Sprintf("拉取到 %d 条待处理关注任务", len(clean)), "pulled", len(clean))
	return nil
}

func (r *Runner) runPlanStage(ctx context.Context, run *model.DailyRun) error {
	done, err := r.stageDone(ctx, run.ID, model.StagePlan)
	if err != nil {
		return err
	}
	if done {
		return nil
	}
	if err := r.beginStage(ctx, run.ID, model.StagePlan); err != nil {
		return err
	}
	cats, err := r.store.ListCategories(ctx)
	if err != nil {
		return err
	}
	tasks, err := r.store.ListFollowTasksForRun(ctx, run.ID)
	if err != nil {
		return err
	}
	plan := RunPlan{Queries: []QueryTask{}}
	seenHash := map[string]bool{}
	addQueries := func(sectionKind, followRunID string, queries []string, maxResults int) {
		for _, q := range queries {
			q = strings.TrimSpace(q)
			if q == "" {
				continue
			}
			q = TruncateRunes(q, 900)
			h := queryHash(sectionKind, followRunID, q)
			if seenHash[h] {
				continue
			}
			seenHash[h] = true
			plan.Queries = append(plan.Queries, QueryTask{Query: q, SectionKind: sectionKind, FollowRunID: followRunID, QueryHash: h, MaxResults: maxResults})
		}
	}

	agentScopes := 0
	if r.ai == nil || !r.ai.Enabled() {
		r.logRun(ctx, run.ID, "warn", "DeepSeek 模型未配置，普通分类搜索使用本地兜底查询模板")
	}
	for _, cat := range cats {
		if !cat.Enabled {
			continue
		}
		if r.ai != nil && r.ai.Enabled() {
			qt := QueryTask{
				Query:       cat.Name + "（AI 工具循环自主检索）",
				SectionKind: cat.ID,
				MaxResults:  cat.MaxResultsPerQuery,
				MaxQueries:  cat.MaxQueries,
				Agent:       true,
				QueryHash:   HashString("agent-scope|" + cat.ID),
			}
			if !seenHash[qt.QueryHash] {
				seenHash[qt.QueryHash] = true
				plan.Queries = append(plan.Queries, qt)
				agentScopes++
			}
			continue
		}
		queries := fallbackCategoryQueries(cat, run.EditionDate)
		addQueries(cat.ID, "", queries, cat.MaxResultsPerQuery)
	}

	for _, task := range tasks {
		if task.ProcessedAt != nil {
			continue
		}
		queries := r.planFollowQueries(ctx, run, task)
		addQueries(model.SectionFollow, task.FollowRunID, queries, 5)
	}

	if err := r.store.SaveRunPlan(ctx, run.ID, plan); err != nil {
		return err
	}
	if err := r.store.CompleteStage(ctx, run.ID, model.StagePlan, map[string]any{"queries": len(plan.Queries), "follow_tasks": len(tasks), "agent_scopes": agentScopes, "static_queries": len(plan.Queries) - agentScopes}); err != nil {
		return err
	}
	r.logRun(ctx, run.ID, "info", fmt.Sprintf("搜索计划已生成，共 %d 个查询", len(plan.Queries)), "queries", len(plan.Queries))
	return nil
}

func (r *Runner) loadPlan(ctx context.Context, runID string) (RunPlan, error) {
	raw, err := r.store.GetRawRunPlan(ctx, runID)
	if err != nil {
		return RunPlan{}, err
	}
	var plan RunPlan
	if len(raw) == 0 || string(raw) == "{}" {
		return RunPlan{Queries: []QueryTask{}}, nil
	}
	if err := json.Unmarshal(raw, &plan); err != nil {
		return plan, fmt.Errorf("decode run plan: %w", err)
	}
	return plan, nil
}

func fallbackCategoryQueries(cat model.Category, date string) []string {
	_ = date // Freshness is enforced via structured provider date parameters, not literal date strings in queries.
	max := cat.MaxQueries
	if max <= 0 {
		max = 10
	}
	if max > 20 {
		max = 20
	}
	out := []string{}
	seen := map[string]bool{}
	add := func(q string) {
		q = strings.TrimSpace(StripNUL(q))
		q = TruncateRunes(q, 200)
		if q == "" || seen[strings.ToLower(q)] || len(out) >= max {
			return
		}
		seen[strings.ToLower(q)] = true
		out = append(out, q)
	}
	for _, area := range cat.FocusAreas {
		area = strings.TrimSpace(area)
		if area == "" {
			continue
		}
		add(area)
	}
	hasLang := func(code string) bool {
		for _, l := range cat.Languages {
			if strings.EqualFold(strings.TrimSpace(l), code) {
				return true
			}
		}
		return false
	}
	if hasLang("ja") {
		if cat.ID == model.SectionACG {
			add("アニメ 新作 発表 公式")
			add("ゲーム 最新 お知らせ 発売")
		} else {
			add(cat.Name + " 最新 発表")
		}
	}
	if hasLang("en") {
		if cat.ID == model.SectionAI {
			add("AI model release announcement")
			add("LLM benchmark open source release")
		} else if cat.ID == model.SectionACG {
			add("anime game official announcement release")
		} else {
			add(cat.Name + " latest news")
		}
	}
	add(cat.Name + " 最新进展")
	add(cat.Name + " 官方公告")
	return out
}

func (r *Runner) planFollowQueries(ctx context.Context, run *model.DailyRun, task model.FollowTask) []string {
	follow := &ai.FollowPromptInput{SelectedText: task.SelectedText, Note: task.Note, Prefix: task.Prefix, Suffix: task.Suffix, SourceTitle: task.SourceItemTitle, History: HistoryStrings(task.History)}
	if r.ai.Enabled() {
		queries, err := r.ai.PlanQueries(ctx, ai.QueryPlanInput{RunID: run.ID, CategoryName: "关注追踪", Description: "用户划词关注", Date: run.EditionDate, MaxQueries: 2, Follow: follow})
		if err == nil && len(queries) > 0 {
			return queries
		}
	}
	base := TruncateRunes(strings.TrimSpace(task.SelectedText), 240)
	if base == "" {
		return nil
	}
	out := []string{base + " 最新进展 " + run.EditionDate}
	if strings.TrimSpace(task.Note) != "" {
		out = append(out, base+" "+TruncateRunes(strings.TrimSpace(task.Note), 120)+" "+run.EditionDate)
	}
	return out
}
