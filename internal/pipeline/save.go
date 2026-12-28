package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/great-magician-01/foundation/internal/model"
)

func (r *Runner) runSaveStage(ctx context.Context, run *model.DailyRun) error {
	done, err := r.stageDone(ctx, run.ID, model.StageSave)
	if err != nil {
		return err
	}
	payload, err := r.buildEditionPayload(ctx, run)
	if err != nil {
		return err
	}
	stages, err := r.store.GetRunStages(ctx, run.ID)
	if err != nil {
		return err
	}
	hasFailure := false
	hasReady := false
	hasItems := false
	errorsList := []string{}
	seenErr := map[string]bool{}
	addErr := func(s string) {
		s = strings.TrimSpace(s)
		if s != "" && !seenErr[s] {
			seenErr[s] = true
			errorsList = append(errorsList, s)
		}
	}
	for _, st := range stages {
		if st.Stage == model.StageSave {
			continue
		}
		if st.Status == "failed" || st.Status == "running" {
			hasFailure = true
			addErr(firstNonEmptyText(st.ErrorSummary, fmt.Sprintf("阶段 %s 未正常完成（当前状态 %s）", st.Stage, st.Status)))
		}
	}
	for _, sec := range payload.Sections {
		if sec.Status == model.SectionReady {
			hasReady = true
		}
		if sec.Status != model.SectionReady {
			hasFailure = true
		}
		if len(sec.Items) > 0 {
			hasItems = true
		}
		if sec.Status != model.SectionReady || sec.ErrorSummary != "" {
			prefix := ""
			if sec.Kind != "" {
				prefix = sectionLabel(sec.Kind) + "："
			}
			if sec.ErrorSummary != "" {
				addErr(prefix + sec.ErrorSummary)
			}
		}
	}
	status := model.RunSucceeded
	failureSummary := ""
	switch {
	case len(payload.Sections) == 0:
		status = model.RunFailed
		failureSummary = "没有生成任何可用新闻内容"
	case !hasFailure:
		status = model.RunSucceeded
	case hasItems || hasReady:
		status = model.RunPartial
	default:
		status = model.RunFailed
	}
	if status != model.RunSucceeded {
		failureSummary = strings.Join(errorsList, "；")
		if strings.TrimSpace(failureSummary) == "" {
			if len(payload.Sections) == 0 {
				failureSummary = "没有生成任何可用新闻内容"
			} else {
				failureSummary = "部分或全部内容生成失败"
			}
		}
		failureSummary = TruncateRunes(failureSummary, 1000)
	}

	if len(payload.Sections) == 0 || status == model.RunFailed {
		if strings.TrimSpace(failureSummary) == "" {
			failureSummary = "没有生成任何可用新闻内容"
		}
		if !done {
			if err := r.beginStage(ctx, run.ID, model.StageSave); err != nil {
				return err
			}
			if err := r.store.FailStage(ctx, run.ID, model.StageSave, failureSummary); err != nil {
				return err
			}
		}
		r.logRun(ctx, run.ID, "warn", "未生成可发布的新闻内容，跳过版本保存", "status", model.RunFailed, "reason", failureSummary)
		if err := r.store.FinishRun(ctx, run.ID, model.RunFailed, failureSummary); err != nil {
			return err
		}
		return nil
	}

	if !done {
		hash := HashString(string(marshalJSON(payload)))
		enqueue := r.cloud.Enabled()
		totalItems, totalSources := 0, 0
		for _, sec := range payload.Sections {
			totalItems += len(sec.Items)
			for _, it := range sec.Items {
				totalSources += len(it.Sources)
			}
		}
		summary := map[string]any{"generation_id": run.GenerationID, "sections": len(payload.Sections), "items": totalItems, "sources": totalSources, "cloud_queued": enqueue}
		if err := r.store.CompleteSaveStageAndRun(ctx, *run, payload, hash, enqueue, summary, status, failureSummary); err != nil {
			return fmt.Errorf("complete save stage and run: %w", err)
		}
		if enqueue {
			r.logRun(ctx, run.ID, "info", "新闻包版本已保存并加入云端上传队列", "generation_id", run.GenerationID, "items", totalItems)
		} else {
			r.logRun(ctx, run.ID, "info", "新闻包版本已保存到本地（云端未配置）", "generation_id", run.GenerationID, "items", totalItems)
		}
		if status != model.RunSucceeded {
			r.logRun(ctx, run.ID, "warn", "每日任务结束，存在未完成项", "status", status, "reason", failureSummary)
		}
		return nil
	}

	if err := r.store.FinishRun(ctx, run.ID, status, failureSummary); err != nil {
		return err
	}
	if status == model.RunSucceeded {
		r.logRun(ctx, run.ID, "info", "每日任务完成", "status", status)
	} else {
		r.logRun(ctx, run.ID, "warn", "每日任务结束，存在未完成项", "status", status, "reason", failureSummary)
	}
	return nil
}

func (r *Runner) buildEditionPayload(ctx context.Context, run *model.DailyRun) (model.EditionPayload, error) {
	payload := model.EditionPayload{SchemaVersion: 1, GenerationID: run.GenerationID, EditionDate: run.EditionDate, Sections: []model.GeneratedSection{}}
	cats, err := r.store.ListCategories(ctx)
	if err != nil {
		return payload, err
	}
	runSections, err := r.store.GetRunSections(ctx, run.ID)
	if err != nil {
		return payload, err
	}
	sectionByKey := map[string]model.RunSection{}
	for _, rs := range runSections {
		sectionByKey[rs.SectionKey] = rs
	}
	for _, cat := range cats {
		if !cat.Enabled {
			continue
		}
		rs, ok := sectionByKey[cat.ID]
		if !ok {
			payload.Sections = append(payload.Sections, model.GeneratedSection{Kind: cat.ID, Status: model.SectionFailed, ErrorSummary: "未生成该分类内容", Items: []model.GeneratedItem{}})
			continue
		}
		var sec model.GeneratedSection
		if err := json.Unmarshal(rs.Payload, &sec); err != nil {
			payload.Sections = append(payload.Sections, model.GeneratedSection{Kind: cat.ID, Status: model.SectionFailed, ErrorSummary: "分类结果载荷无法解析", Items: []model.GeneratedItem{}})
			continue
		}
		if sec.Kind == "" {
			sec.Kind = cat.ID
		}
		if sec.Items == nil {
			sec.Items = []model.GeneratedItem{}
		}
		payload.Sections = append(payload.Sections, sec)
	}
	tasks, err := r.store.ListFollowTasksForEdition(ctx, run.ID)
	if err != nil {
		return payload, err
	}
	if len(tasks) == 0 {
		stages, err := r.store.GetRunStages(ctx, run.ID)
		if err != nil {
			return payload, err
		}
		for _, st := range stages {
			if st.Stage == model.StagePull && st.Status == "failed" {
				payload.Sections = append(payload.Sections, model.GeneratedSection{Kind: model.SectionFollow, Status: model.SectionFailed, ErrorSummary: firstNonEmptyText(st.ErrorSummary, "无法从云端拉取关注任务"), Items: []model.GeneratedItem{}})
			}
		}
		return payload, nil
	}
	followIDs := make([]string, 0, len(tasks))
	for _, task := range tasks {
		followIDs = append(followIDs, task.FollowRunID)
	}
	followSections, err := r.store.GetFollowRunSections(ctx, followIDs)
	if err != nil {
		return payload, err
	}
	followItems := []model.GeneratedItem{}
	briefs := []string{}
	failedCount := 0
	noUpdateCount := 0
	failedErrs := []string{}
	for _, task := range tasks {
		rs, ok := followSections[task.FollowRunID]
		if !ok {
			failedCount++
			failedErrs = append(failedErrs, firstNonEmptyText(task.ErrorSummary, "关注任务缺少结果内容"))
			continue
		}
		if rs.Status == "failed" {
			failedCount++
			failedErrs = append(failedErrs, firstNonEmptyText(rs.ErrorSummary, task.ErrorSummary, "关注任务执行失败"))
			continue
		}
		var sec model.GeneratedSection
		if err := json.Unmarshal(rs.Payload, &sec); err != nil {
			failedCount++
			failedErrs = append(failedErrs, "关注结果载荷无法解析")
			continue
		}
		if len(sec.Items) == 0 {
			noUpdateCount++
		} else {
			for _, item := range sec.Items {
				id := task.FollowRunID
				item.FollowRunID = &id
				followItems = append(followItems, item)
			}
		}
		if strings.TrimSpace(sec.BriefMarkdown) != "" {
			briefs = append(briefs, strings.TrimSpace(sec.BriefMarkdown))
		}
	}
	section := model.GeneratedSection{Kind: model.SectionFollow, Status: model.SectionReady, Items: followItems}
	if failedCount > 0 && failedCount == len(tasks) {
		section.Status = model.SectionFailed
	} else if failedCount > 0 {
		section.Status = model.SectionPartial
	}
	if len(failedErrs) > 0 {
		section.ErrorSummary = TruncateRunes("部分关注任务失败："+strings.Join(failedErrs, "；"), 800)
		if failedCount == len(tasks) {
			section.ErrorSummary = TruncateRunes(strings.Join(failedErrs, "；"), 800)
		}
	}
	section.BriefMarkdown = strings.Join(briefs, "\n\n")
	if strings.TrimSpace(section.BriefMarkdown) == "" {
		if len(followItems) > 0 {
			section.BriefMarkdown = "以下内容来自你此前划词的关注任务。"
		} else if failedCount == 0 {
			section.BriefMarkdown = "今日关注的主题没有发现可靠的新进展。"
		}
	}
	payload.Sections = append(payload.Sections, section)
	return payload, nil
}

func sectionLabel(kind string) string {
	switch kind {
	case model.SectionAI:
		return "AI 新闻"
	case model.SectionACG:
		return "ACG 动态"
	case model.SectionFollow:
		return "关注追踪"
	default:
		return kind
	}
}

func marshalJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte("{}")
	}
	return b
}
