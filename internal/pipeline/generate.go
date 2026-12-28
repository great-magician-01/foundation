package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/great-magician-01/foundation/internal/ai"
	"github.com/great-magician-01/foundation/internal/model"
	"github.com/great-magician-01/foundation/internal/store"
)

type evidenceEntry struct {
	Ref       string
	Candidate model.Candidate
	Source    model.GeneratedSource
}

func (r *Runner) buildEvidence(ctx context.Context, candidates []model.Candidate, maxEvidence, maxExcerptRunes, totalBudget int) ([]ai.Evidence, map[string]evidenceEntry, error) {
	items := append([]model.Candidate(nil), candidates...)
	rankCandidates(items)
	evidence := []ai.Evidence{}
	byRef := map[string]evidenceEntry{}
	remaining := totalBudget
	for _, c := range items {
		if len(evidence) >= maxEvidence || remaining < 300 {
			break
		}
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		excerpt := ""
		sourceTitle := c.Title
		siteName := HostFromURL(c.URL)
		if c.SourceArtifactID != nil && *c.SourceArtifactID != "" {
			art, err := r.store.GetSource(ctx, *c.SourceArtifactID)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return nil, nil, err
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
		excerpt = strings.TrimSpace(StripNUL(excerpt))
		limit := maxExcerptRunes
		if remaining < limit {
			limit = remaining
		}
		excerpt = TruncateRunes(excerpt, limit)
		if strings.TrimSpace(excerpt) == "" {
			continue
		}
		remaining -= utf8.RuneCountInString(excerpt)
		ref := fmt.Sprintf("S%d", len(evidence)+1)
		published := ""
		if c.PublishedAt != nil {
			published = c.PublishedAt.In(r.loc).Format(time.RFC3339)
		}
		score := 0.0
		if c.Score != nil {
			score = *c.Score
		}
		evidence = append(evidence, ai.Evidence{
			Ref: ref, Title: sourceTitle, URL: c.URL, SiteName: siteName, PublishedAt: published, Provider: c.Provider,
			Summary: TruncateRunes(firstNonEmptyText(c.Summary, c.Snippet), 1200), ContentExcerpt: excerpt, Score: score,
			HasFullContent: len(strings.TrimSpace(excerpt)) > 0 && c.FetchStatus == "fetched",
		})
		byRef[ref] = evidenceEntry{
			Ref: ref, Candidate: c,
			Source: model.GeneratedSource{
				SourceKey: ref, Title: sourceTitle, URL: c.URL, NormalizedURL: c.NormalizedURL, SiteName: siteName,
				PublishedAt: c.PublishedAt, Provider: c.Provider, SourceArtifactID: c.SourceArtifactID,
			},
		}
	}
	return evidence, byRef, nil
}

func convertAISection(in ai.AISection, byRef map[string]evidenceEntry, kind string, followRunID *string, maxItems int) (model.GeneratedSection, int) {
	if maxItems <= 0 {
		maxItems = 8
	}
	usedKeys := map[string]bool{}
	items := []model.GeneratedItem{}
	dropped := 0
	usedRefs := map[string]bool{}
	for _, aiItem := range in.Items {
		if len(items) >= maxItems {
			break
		}
		title := strings.TrimSpace(aiItem.Title)
		if title == "" {
			dropped++
			continue
		}
		refs := []string{}
		seenRef := map[string]bool{}
		for _, rawRef := range aiItem.Sources {
			ref := strings.ToUpper(strings.TrimSpace(rawRef))
			if ref == "" || seenRef[ref] {
				continue
			}
			if _, ok := byRef[ref]; !ok {
				continue
			}
			seenRef[ref] = true
			refs = append(refs, ref)
		}
		if len(refs) == 0 {
			dropped++
			continue
		}
		allowed := map[string]bool{}
		allowedURLs := map[string]bool{}
		for _, ref := range refs {
			allowed[ref] = true
			usedRefs[ref] = true
			src := byRef[ref].Source
			addAllowedEvidenceURL(allowedURLs, src.URL)
			addAllowedEvidenceURL(allowedURLs, src.NormalizedURL)
		}
		detail := StripNUL(sanitizeEvidenceLinks(SanitizeCitations(strings.TrimSpace(aiItem.DetailMarkdown), allowed), allowedURLs))
		summary := StripNUL(sanitizeEvidenceLinks(SanitizeCitations(strings.TrimSpace(aiItem.Summary), allowed), allowedURLs))
		if detail == "" {
			detail = summary
		}
		if summary == "" {
			summary = SummaryFromMarkdown(detail, 160)
		}
		if detail == "" {
			dropped++
			continue
		}
		var sources []model.GeneratedSource
		var latest *time.Time
		for _, ref := range refs {
			entry := byRef[ref]
			sources = append(sources, entry.Source)
			if entry.Candidate.PublishedAt != nil && (latest == nil || entry.Candidate.PublishedAt.After(*latest)) {
				t := *entry.Candidate.PublishedAt
				latest = &t
			}
		}
		eventKey := SlugEventKey(aiItem.EventKey, title)
		key := DeriveItemKey(kind, eventKey, title, usedKeys)
		importance := aiItem.Importance
		if importance < 1 {
			importance = 1
		}
		if importance > 5 {
			importance = 5
		}
		var followPtr *string
		if followRunID != nil {
			v := *followRunID
			followPtr = &v
		}
		items = append(items, model.GeneratedItem{
			ClientItemKey: key, Title: TruncateRunes(title, 300), Summary: TruncateRunes(summary, 1200),
			DetailMarkdown: detail, PublishedAt: latest, EventKey: eventKey, FollowRunID: followPtr,
			Importance: importance, SortOrder: len(items), Sources: sources,
		})
	}
	briefURLs := map[string]bool{}
	for ref := range usedRefs {
		src := byRef[ref].Source
		addAllowedEvidenceURL(briefURLs, src.URL)
		addAllowedEvidenceURL(briefURLs, src.NormalizedURL)
	}
	brief := StripNUL(sanitizeEvidenceLinks(SanitizeCitations(strings.TrimSpace(in.BriefMarkdown), usedRefs), briefURLs))
	status := model.SectionReady
	errSummary := ""
	if len(items) > 0 && dropped > 0 {
		status = model.SectionPartial
		errSummary = fmt.Sprintf("已过滤 %d 条缺少有效来源或内容的模型输出", dropped)
	} else if len(items) == 0 && dropped > 0 {
		status = model.SectionFailed
		errSummary = "模型输出没有通过引用或来源校验"
	}
	if strings.TrimSpace(brief) == "" && len(items) > 0 {
		brief = fmt.Sprintf("已整理 %d 条值得关注的内容，详见下方。", len(items))
	}
	return model.GeneratedSection{Kind: kind, Status: status, BriefMarkdown: brief, ErrorSummary: errSummary, Items: items}, dropped
}

func (r *Runner) runGenerateStage(ctx context.Context, run *model.DailyRun) error {
	done, err := r.stageDone(ctx, run.ID, model.StageGen)
	if err != nil {
		return err
	}
	if done {
		return nil
	}
	if err := r.beginStage(ctx, run.ID, model.StageGen); err != nil {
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
	candidates, err := r.store.ListCandidates(ctx, run.ID)
	if err != nil {
		return err
	}
	stats, err := r.store.GetScopeSearchStats(ctx, run.ID)
	if err != nil {
		return err
	}
	plan, err := r.loadPlan(ctx, run.ID)
	if err != nil {
		return err
	}
	plannedFollow := map[string]bool{}
	for _, q := range plan.Queries {
		if q.SectionKind == model.SectionFollow && q.FollowRunID != "" {
			plannedFollow[q.FollowRunID] = true
		}
	}
	byScope := map[string][]model.Candidate{}
	for _, c := range candidates {
		key := c.SectionKind + "|" + c.FollowRunID
		byScope[key] = append(byScope[key], c)
	}
	succeeded, failed := 0, 0
	for _, cat := range cats {
		if !cat.Enabled {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		existing, err := r.store.GetRunSection(ctx, run.ID, cat.ID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if existing != nil && existing.Status == "completed" {
			succeeded++
			continue
		}
		if err := r.generateCategorySection(ctx, run, cat, byScope[cat.ID+"|"], stats[cat.ID+"|"]); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			r.logRun(ctx, run.ID, "warn", "分类整理失败", "category", cat.Name, "error", err.Error())
			if saveErr := r.saveFailedSection(ctx, run.ID, cat.ID, cat.ID, "", "分类整理失败："+err.Error()); saveErr != nil {
				return saveErr
			}
		}
		if sec, gerr := r.store.GetRunSection(ctx, run.ID, cat.ID); gerr == nil && sec != nil && sec.Status == "completed" {
			succeeded++
		} else {
			failed++
		}
	}

	for _, task := range tasks {
		if err := ctx.Err(); err != nil {
			return err
		}
		sectionKey := "follow:" + task.FollowRunID
		existing, err := r.store.GetRunSection(ctx, run.ID, sectionKey)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if existing != nil && existing.Status == "completed" {
			if err := r.reconcileFollowSection(ctx, task, existing); err != nil {
				return err
			}
			succeeded++
			continue
		}
		if (existing == nil && task.ProcessedAt != nil && task.Status == model.FollowFailed) || (existing != nil && existing.Status == "failed") {
			if err := r.store.ResetUnackedFollowTask(ctx, task.FollowRunID); err != nil {
				return err
			}
			fresh, err := r.store.GetFollowTask(ctx, task.FollowRunID)
			if err != nil {
				return err
			}
			if fresh != nil {
				task = *fresh
			}
			if task.ProcessedAt != nil {
				if existing != nil {
					if err := r.reconcileFollowSection(ctx, task, existing); err != nil {
						return err
					}
					if existing.Status == "completed" {
						succeeded++
					} else {
						failed++
					}
				} else if task.Status == model.FollowFailed {
					failed++
				} else {
					succeeded++
				}
				continue
			}
		} else if existing != nil {
			if err := r.reconcileFollowSection(ctx, task, existing); err != nil {
				return err
			}
			if existing.Status == "completed" {
				succeeded++
			} else {
				failed++
			}
			continue
		} else if task.ProcessedAt != nil {
			// Redelivered completed/no_update tasks owned by an earlier run keep their result and are not regenerated.
			succeeded++
			continue
		}
		if !plannedFollow[task.FollowRunID] {
			if err := r.failFollowTask(ctx, run.ID, task.FollowRunID, "未生成关注搜索计划"); err != nil {
				return err
			}
			failed++
			continue
		}
		if err := r.generateFollowSection(ctx, run, task, byScope[model.SectionFollow+"|"+task.FollowRunID], stats[model.SectionFollow+"|"+task.FollowRunID], plannedFollow[task.FollowRunID]); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			r.logRun(ctx, run.ID, "warn", "关注任务整理失败", "follow_run_id", task.FollowRunID, "error", err.Error())
			if saveErr := r.failFollowTask(ctx, run.ID, task.FollowRunID, "关注任务整理失败："+err.Error()); saveErr != nil {
				return saveErr
			}
		}
		if sec, gerr := r.store.GetRunSection(ctx, run.ID, sectionKey); gerr == nil && sec != nil && sec.Status == "completed" {
			succeeded++
		} else {
			failed++
		}
	}

	if failed > 0 {
		if err := r.store.FailStage(ctx, run.ID, model.StageGen, fmt.Sprintf("有 %d 项内容整理失败，可在恢复时重试", failed)); err != nil {
			return err
		}
		r.logRun(ctx, run.ID, "warn", fmt.Sprintf("AI 整理完成：成功 %d 项，失败 %d 项", succeeded, failed), "succeeded", succeeded, "failed", failed)
		return nil
	}
	if err := r.store.CompleteStage(ctx, run.ID, model.StageGen, map[string]any{"succeeded": succeeded, "failed": failed}); err != nil {
		return err
	}
	r.logRun(ctx, run.ID, "info", fmt.Sprintf("AI 整理完成：成功 %d 项，失败 %d 项", succeeded, failed), "succeeded", succeeded, "failed", failed)
	return nil
}

func (r *Runner) generateCategorySection(ctx context.Context, run *model.DailyRun, cat model.Category, candidates []model.Candidate, stat model.ScopeSearchStat) error {
	if len(candidates) == 0 {
		if stat.Completed == 0 && stat.Failed > 0 {
			return fmt.Errorf("所有搜索查询均失败：%s", stat.LastError)
		}
		if stat.Completed == 0 && stat.Failed == 0 {
			return errors.New("未生成搜索查询")
		}
		return errors.New("未检索到候选内容")
	}
	evidence, byRef, err := r.buildEvidence(ctx, candidates, 20, 2200, 36000)
	if err != nil {
		return err
	}
	if len(evidence) == 0 {
		return errors.New("候选内容缺少可用证据")
	}
	aiSection, err := r.ai.GenerateSection(ctx, ai.SectionPromptInput{RunID: run.ID, Kind: cat.ID, Label: cat.Name, Date: run.EditionDate, MaxItems: cat.MaxItems, Evidence: evidence})
	if err != nil {
		return err
	}
	section, dropped := convertAISection(aiSection, byRef, cat.ID, nil, cat.MaxItems)
	if section.Status == model.SectionFailed || len(section.Items) == 0 {
		errMsg := firstNonEmptyText(section.ErrorSummary, "模型未返回可验证的新闻条目")
		if dropped > 0 && section.ErrorSummary == "" {
			errMsg = fmt.Sprintf("过滤 %d 条无效模型输出后没有可发布内容", dropped)
		}
		return errors.New(errMsg)
	}
	payload, _ := json.Marshal(section)
	if err := r.store.SaveRunSection(ctx, model.RunSection{RunID: run.ID, SectionKey: cat.ID, Kind: cat.ID, Status: "completed", Payload: payload, ErrorSummary: section.ErrorSummary}); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	r.logRun(ctx, run.ID, "info", fmt.Sprintf("%s 已生成 %d 条事件", cat.Name, len(section.Items)), "category", cat.ID, "items", len(section.Items))
	if section.Status == model.SectionPartial {
		r.logRun(ctx, run.ID, "warn", section.ErrorSummary, "category", cat.ID)
	}
	return nil
}

func (r *Runner) generateFollowSection(ctx context.Context, run *model.DailyRun, task model.FollowTask, candidates []model.Candidate, stat model.ScopeSearchStat, planned bool) error {
	ack := r.ackStatusForCloud()
	if !planned {
		return r.failFollowTask(ctx, run.ID, task.FollowRunID, "未生成关注搜索计划")
	}
	if len(candidates) == 0 {
		if stat.Completed == 0 && stat.Failed > 0 {
			return fmt.Errorf("搜索查询失败：%s", firstNonEmptyText(stat.LastError, "全部查询失败"))
		}
		if stat.Completed == 0 {
			return errors.New("未执行关注搜索查询")
		}
		return r.saveFollowNoUpdate(ctx, run, task, "没有发现新的可靠进展。", ack)
	}
	evidence, byRef, err := r.buildEvidence(ctx, candidates, 10, 2600, 24000)
	if err != nil {
		return err
	}
	if len(evidence) == 0 {
		return r.saveFollowNoUpdate(ctx, run, task, "检索到候选内容，但没有可用于核验的正文或摘要。", ack)
	}
	follow := &ai.FollowPromptInput{SelectedText: task.SelectedText, Note: task.Note, Prefix: task.Prefix, Suffix: task.Suffix, SourceTitle: task.SourceItemTitle, History: HistoryStrings(task.History)}
	aiSection, err := r.ai.GenerateSection(ctx, ai.SectionPromptInput{RunID: run.ID, Kind: "follow_up", Label: "关注追踪", Date: run.EditionDate, MaxItems: 2, Evidence: evidence, Follow: follow})
	if err != nil {
		return err
	}
	section, _ := convertAISection(aiSection, byRef, model.SectionFollow, &task.FollowRunID, 2)
	if len(aiSection.Items) > 0 && len(section.Items) == 0 {
		return errors.New(firstNonEmptyText(section.ErrorSummary, "模型输出未通过引用校验"))
	}
	if len(section.Items) == 0 {
		brief := StripNUL(sanitizeEvidenceLinks(SanitizeCitations(strings.TrimSpace(aiSection.BriefMarkdown), map[string]bool{}), map[string]bool{}))
		if strings.TrimSpace(brief) == "" {
			brief = "没有发现新的可靠进展。"
		}
		return r.saveFollowNoUpdate(ctx, run, task, brief, ack)
	}
	section.Kind = model.SectionFollow
	section.Status = model.SectionReady
	if len(section.Items) > 0 && section.ErrorSummary != "" {
		section.Status = model.SectionPartial
	}
	payload, _ := json.Marshal(section)
	sectionKey := "follow:" + task.FollowRunID
	if err := r.store.SaveRunSection(ctx, model.RunSection{RunID: run.ID, SectionKey: sectionKey, Kind: model.SectionFollow, FollowRunID: task.FollowRunID, Status: "completed", Payload: payload, ErrorSummary: section.ErrorSummary}); err != nil {
		return err
	}
	firstKey := section.Items[0].ClientItemKey
	if err := r.store.SetFollowTaskProcessed(ctx, task.FollowRunID, model.FollowCompleted, firstKey, "", ack); err != nil {
		return err
	}
	r.logRun(ctx, run.ID, "info", "关注任务发现新进展", "follow_run_id", task.FollowRunID, "items", len(section.Items))
	return nil
}

func (r *Runner) saveFollowNoUpdate(ctx context.Context, run *model.DailyRun, task model.FollowTask, brief, ack string) error {
	section := model.GeneratedSection{Kind: model.SectionFollow, Status: model.SectionReady, BriefMarkdown: brief, Items: []model.GeneratedItem{}}
	payload, _ := json.Marshal(section)
	sectionKey := "follow:" + task.FollowRunID
	if err := r.store.SaveRunSection(ctx, model.RunSection{RunID: run.ID, SectionKey: sectionKey, Kind: model.SectionFollow, FollowRunID: task.FollowRunID, Status: "completed", Payload: payload}); err != nil {
		return err
	}
	return r.store.SetFollowTaskProcessed(ctx, task.FollowRunID, model.FollowNoUpdate, "", "", ack)
}

func (r *Runner) saveFailedSection(ctx context.Context, runID, sectionKey, kind, followRunID, errMsg string) error {
	section := model.GeneratedSection{Kind: kind, Status: model.SectionFailed, ErrorSummary: errMsg, Items: []model.GeneratedItem{}}
	payload, _ := json.Marshal(section)
	return r.store.SaveRunSection(ctx, model.RunSection{RunID: runID, SectionKey: sectionKey, Kind: kind, FollowRunID: followRunID, Status: "failed", Payload: payload, ErrorSummary: errMsg})
}

func (r *Runner) failFollowTask(ctx context.Context, runID, followRunID, errMsg string) error {
	if err := r.saveFailedSection(ctx, runID, "follow:"+followRunID, model.SectionFollow, followRunID, errMsg); err != nil {
		return err
	}
	return r.store.SetFollowTaskProcessed(ctx, followRunID, model.FollowFailed, "", errMsg, r.ackStatusForCloud())
}

func (r *Runner) reconcileFollowSection(ctx context.Context, task model.FollowTask, existing *model.RunSection) error {
	if task.ProcessedAt != nil {
		return nil
	}
	ack := r.ackStatusForCloud()
	if existing.Status == "failed" {
		return r.store.SetFollowTaskProcessed(ctx, task.FollowRunID, model.FollowFailed, "", firstNonEmptyText(existing.ErrorSummary, "关注任务执行失败"), ack)
	}
	var section model.GeneratedSection
	if err := json.Unmarshal(existing.Payload, &section); err != nil {
		return r.store.SetFollowTaskProcessed(ctx, task.FollowRunID, model.FollowFailed, "", "关注结果载荷无法解析", ack)
	}
	if len(section.Items) > 0 {
		return r.store.SetFollowTaskProcessed(ctx, task.FollowRunID, model.FollowCompleted, section.Items[0].ClientItemKey, "", ack)
	}
	return r.store.SetFollowTaskProcessed(ctx, task.FollowRunID, model.FollowNoUpdate, "", "", ack)
}
