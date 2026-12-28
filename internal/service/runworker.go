package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/great-magician-01/foundation/internal/model"
	"github.com/great-magician-01/foundation/internal/store"
)

type RunExecutor interface {
	Execute(ctx context.Context, run model.DailyRun) error
}

type ValidationError struct {
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

type RunActiveError struct {
	Run model.DailyRun
}

func (e *RunActiveError) Error() string {
	return fmt.Sprintf("a daily run is already active (%s, edition %s)", e.Run.ID, e.Run.EditionDate)
}

type RunWorker struct {
	store      *store.Store
	exec       RunExecutor
	logger     *slog.Logger
	loc        *time.Location
	runTimeout time.Duration
	pollEvery  time.Duration
	wake       chan struct{}
}

func NewRunWorker(st *store.Store, exec RunExecutor, logger *slog.Logger, loc *time.Location, runTimeout, pollEvery time.Duration) *RunWorker {
	if loc == nil {
		loc = time.UTC
	}
	if runTimeout <= 0 {
		runTimeout = 25 * time.Minute
	}
	if pollEvery <= 0 {
		pollEvery = 10 * time.Second
	}
	return &RunWorker{store: st, exec: exec, logger: logger, loc: loc, runTimeout: runTimeout, pollEvery: pollEvery, wake: make(chan struct{}, 1)}
}

func (w *RunWorker) Wake() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *RunWorker) RequestRun(ctx context.Context, editionDate, trigger string) (model.DailyRun, error) {
	now := time.Now().In(w.loc)
	if strings.TrimSpace(editionDate) == "" {
		editionDate = now.Format("2006-01-02")
	}
	d, err := time.ParseInLocation("2006-01-02", editionDate, w.loc)
	if err != nil {
		return model.DailyRun{}, &ValidationError{Message: "edition_date 必须使用 YYYY-MM-DD 格式"}
	}
	today, _ := time.ParseInLocation("2006-01-02", now.Format("2006-01-02"), w.loc)
	if d.After(today) {
		return model.DailyRun{}, &ValidationError{Message: "edition_date 不能晚于今天"}
	}
	editionDate = d.Format("2006-01-02")
	switch trigger {
	case model.TriggerScheduled, model.TriggerManual, model.TriggerCatchUp:
	case "":
		trigger = model.TriggerManual
	default:
		return model.DailyRun{}, &ValidationError{Message: "无效的任务触发方式"}
	}
	active, err := w.store.GetActiveRun(ctx)
	if err != nil {
		return model.DailyRun{}, err
	}
	if active != nil {
		return model.DailyRun{}, &RunActiveError{Run: *active}
	}
	if trigger == model.TriggerManual && !d.After(today) {
		requeued, err := w.store.RequeueFailedRun(ctx, editionDate)
		if err != nil {
			if again, getErr := w.store.GetActiveRun(ctx); getErr == nil && again != nil {
				return model.DailyRun{}, &RunActiveError{Run: *again}
			}
			return model.DailyRun{}, fmt.Errorf("requeue failed run: %w", err)
		}
		if requeued != nil {
			w.Wake()
			return *requeued, nil
		}
	}
	run, err := w.store.CreateRun(ctx, model.DailyRun{ID: uuid.NewString(), EditionDate: editionDate, Trigger: trigger, GenerationID: uuid.NewString()})
	if err != nil {
		if again, getErr := w.store.GetActiveRun(ctx); getErr == nil && again != nil {
			return model.DailyRun{}, &RunActiveError{Run: *again}
		}
		return model.DailyRun{}, fmt.Errorf("create daily run: %w", err)
	}
	w.Wake()
	return run, nil
}

func (w *RunWorker) Run(ctx context.Context) {
	ticker := time.NewTicker(w.pollEvery)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		worked, err := w.processNext(ctx)
		if err != nil && ctx.Err() == nil && w.logger != nil {
			w.logger.Error("run worker iteration failed", "error", err.Error())
		}
		if worked && ctx.Err() == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-w.wake:
		case <-ticker.C:
		}
	}
}

func (w *RunWorker) processNext(ctx context.Context) (bool, error) {
	runs, err := w.store.ListRunsToResume(ctx)
	if err != nil {
		return false, err
	}
	if len(runs) == 0 {
		return false, nil
	}
	lock, err := w.store.TryAcquireRunLock(ctx)
	if errors.Is(err, store.ErrLockBusy) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() {
		relCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		lock.Release(relCtx)
	}()
	fresh, err := w.store.GetRun(ctx, runs[0].ID)
	if errors.Is(err, store.ErrNotFound) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if fresh.Status != model.RunPending && fresh.Status != model.RunRunning {
		return true, nil
	}
	runCtx, cancel := context.WithTimeout(ctx, w.runTimeout)
	err = w.exec.Execute(runCtx, *fresh)
	timedOut := runCtx.Err() == context.DeadlineExceeded
	cancel()
	if err == nil {
		return true, nil
	}
	if ctx.Err() != nil {
		if w.logger != nil {
			w.logger.Info("run interrupted by shutdown; it will resume on next start", "run_id", fresh.ID)
		}
		return false, nil
	}
	msg := "运行异常：" + err.Error()
	if timedOut {
		msg = "运行超时，任务未完成"
	}
	if msg != "" {
		msg = strings.TrimSpace(msg)
	}
	finishCtx, finishCancel := context.WithTimeout(context.Background(), 5*time.Second)
	finishErr := w.store.FinishRun(finishCtx, fresh.ID, model.RunFailed, msg)
	finishCancel()
	if finishErr != nil && w.logger != nil {
		w.logger.Error("mark failed run", "run_id", fresh.ID, "error", finishErr.Error())
	}
	if w.logger != nil {
		w.logger.Error("daily run execution failed", "run_id", fresh.ID, "error", err.Error())
	}
	return true, nil
}
