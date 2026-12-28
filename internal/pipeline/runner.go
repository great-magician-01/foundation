package pipeline

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/great-magician-01/foundation/internal/ai"
	"github.com/great-magician-01/foundation/internal/cloud"
	"github.com/great-magician-01/foundation/internal/model"
	"github.com/great-magician-01/foundation/internal/provider"
	"github.com/great-magician-01/foundation/internal/store"
)

type Runner struct {
	store  *store.Store
	router *provider.Router
	ai     *ai.Client
	cloud  *cloud.Client
	logger *slog.Logger
	loc    *time.Location
}

func NewRunner(st *store.Store, router *provider.Router, aiClient *ai.Client, cloudClient *cloud.Client, logger *slog.Logger, loc *time.Location) *Runner {
	if loc == nil {
		loc = time.UTC
	}
	return &Runner{store: st, router: router, ai: aiClient, cloud: cloudClient, logger: logger, loc: loc}
}

func (r *Runner) ackStatusForCloud() string {
	if r.cloud.Enabled() {
		return "pending"
	}
	return "local"
}

func (r *Runner) logRun(ctx context.Context, runID, level, message string, kv ...any) {
	fields := map[string]any{}
	for i := 0; i+1 < len(kv); i += 2 {
		fields[fmt.Sprint(kv[i])] = kv[i+1]
	}
	if r.logger != nil {
		args := append([]any{"run_id", runID}, kv...)
		switch strings.ToLower(level) {
		case "error":
			r.logger.Error(message, args...)
		case "warn", "warning":
			r.logger.Warn(message, args...)
		case "debug":
			r.logger.Debug(message, args...)
		default:
			r.logger.Info(message, args...)
		}
	}
	if r.store != nil && runID != "" {
		_ = r.store.LogRun(ctx, runID, strings.ToLower(level), message, fields)
	}
}

func (r *Runner) stageDone(ctx context.Context, runID, stage string) (bool, error) {
	status, exists, err := r.store.GetStageStatus(ctx, runID, stage)
	if err != nil {
		return false, err
	}
	return exists && status == "completed", nil
}

func (r *Runner) beginStage(ctx context.Context, runID, stage string) error {
	if err := r.store.SetRunCurrentStage(ctx, runID, stage); err != nil {
		return err
	}
	return r.store.StartStage(ctx, runID, stage)
}

func (r *Runner) Execute(ctx context.Context, run model.DailyRun) error {
	if err := r.store.MarkRunRunning(ctx, run.ID); err != nil {
		return err
	}
	r.logRun(ctx, run.ID, "info", "开始执行每日任务", "edition_date", run.EditionDate, "trigger", run.Trigger, "generation_id", run.GenerationID)
	if r.router != nil {
		r.router.PrepareRun(ctx, run.ID)
	}
	if err := r.runPullStage(ctx, &run); err != nil {
		return err
	}
	if err := r.runPlanStage(ctx, &run); err != nil {
		return err
	}
	if err := r.runSearchStage(ctx, &run); err != nil {
		return err
	}
	if err := r.runFetchStage(ctx, &run); err != nil {
		return err
	}
	if err := r.runGenerateStage(ctx, &run); err != nil {
		return err
	}
	return r.runSaveStage(ctx, &run)
}
