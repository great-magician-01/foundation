package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/robfig/cron/v3"

	"github.com/great-magician-01/foundation/internal/config"
	"github.com/great-magician-01/foundation/internal/store"
)

type Scheduler struct {
	store          *store.Store
	worker         *RunWorker
	logger         *slog.Logger
	loc            *time.Location
	pollEvery      time.Duration
	catchUpMaxDays int

	mu          sync.Mutex
	cron        *cron.Cron
	entryID     cron.EntryID
	hasEntry    bool
	appliedCron string
	ctx         context.Context
	cancel      context.CancelFunc
}

func NewScheduler(st *store.Store, worker *RunWorker, logger *slog.Logger, loc *time.Location, pollEvery time.Duration, catchUpMaxDays int) *Scheduler {
	if loc == nil {
		loc = time.UTC
	}
	if pollEvery <= 0 {
		pollEvery = 20 * time.Second
	}
	return &Scheduler{store: st, worker: worker, logger: logger, loc: loc, pollEvery: pollEvery, catchUpMaxDays: catchUpMaxDays}
}

var cronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)

func ValidateCron(spec string) error {
	return config.ValidateDailyCron(spec)
}

const fallbackScheduleCron = "0 7 * * *"

func normalizeStoredCron(spec string) (string, bool) {
	if err := ValidateCron(spec); err == nil {
		return spec, false
	}
	return fallbackScheduleCron, true
}

func (s *Scheduler) Start(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	s.ctx = ctx
	s.cancel = cancel
	settings, err := s.store.GetSettings(ctx)
	if err != nil {
		cancel()
		return err
	}
	if safeCron, changed := normalizeStoredCron(settings.ScheduleCron); changed {
		if s.logger != nil {
			s.logger.Error("persisted schedule_cron is invalid under daily cron rules; using safe fallback", "stored", settings.ScheduleCron, "fallback", safeCron)
		}
		settings.ScheduleCron = safeCron
		if updated, uerr := s.store.UpdateSettings(ctx, settings); uerr == nil {
			settings = updated
		} else if s.logger != nil {
			s.logger.Warn("persist fallback schedule_cron failed", "error", uerr.Error())
		}
	}
	c := cron.New(cron.WithLocation(s.loc), cron.WithChain(cron.Recover(cron.DefaultLogger)))
	s.mu.Lock()
	s.cron = c
	s.mu.Unlock()
	if err := s.install(settings.ScheduleCron); err != nil {
		cancel()
		return err
	}
	c.Start()
	go s.reconcileLoop(ctx)
	return nil
}

func (s *Scheduler) Stop() {
	s.mu.Lock()
	c := s.cron
	cancel := s.cancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if c != nil {
		c.Stop()
	}
}

func (s *Scheduler) install(spec string) error {
	if err := ValidateCron(spec); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cron == nil {
		return errors.New("scheduler is not started")
	}
	newID, err := s.cron.AddFunc(spec, func() {
		s.runScheduled()
	})
	if err != nil {
		return fmt.Errorf("schedule cron: %w", err)
	}
	if s.hasEntry {
		s.cron.Remove(s.entryID)
	}
	s.entryID = newID
	s.hasEntry = true
	s.appliedCron = spec
	return nil
}

func (s *Scheduler) Reload(ctx context.Context) error {
	settings, err := s.store.GetSettings(ctx)
	if err != nil {
		return err
	}
	if err := s.install(settings.ScheduleCron); err != nil {
		return err
	}
	s.scheduleReconcile()
	return nil
}

func (s *Scheduler) scheduleReconcile() {
	base := s.ctx
	if base == nil {
		base = context.Background()
	}
	go s.reconcileOnce(base)
}

func (s *Scheduler) runScheduled() {
	base := s.ctx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithTimeout(base, 30*time.Second)
	defer cancel()
	date := time.Now().In(s.loc).Format("2006-01-02")
	if _, err := s.worker.RequestRun(ctx, date, "scheduled"); err != nil {
		var active *RunActiveError
		if !errors.As(err, &active) && s.logger != nil {
			s.logger.Warn("scheduled run was not created", "error", err.Error(), "edition_date", date)
		}
	}
}

func (s *Scheduler) reconcileLoop(ctx context.Context) {
	ticker := time.NewTicker(s.pollEvery)
	defer ticker.Stop()
	s.reconcileOnce(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.reconcileOnce(ctx)
		}
	}
}

func (s *Scheduler) reconcileOnce(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	settings, err := s.store.GetSettings(ctx)
	if err != nil {
		return
	}
	if safeCron, changed := normalizeStoredCron(settings.ScheduleCron); changed {
		settings.ScheduleCron = safeCron
		if updated, uerr := s.store.UpdateSettings(ctx, settings); uerr == nil {
			settings = updated
		} else if s.logger != nil {
			s.logger.Warn("persist normalized fallback cron failed", "error", uerr.Error())
		}
	}
	s.mu.Lock()
	appliedCron := s.appliedCron
	s.mu.Unlock()
	if settings.ScheduleCron != appliedCron {
		if err := s.install(settings.ScheduleCron); err != nil && s.logger != nil {
			s.logger.Warn("reconcile scheduler cron failed", "schedule_cron", settings.ScheduleCron, "error", err.Error())
		}
	}
	if s.catchUpMaxDays <= 0 {
		return
	}
	active, err := s.store.GetActiveRun(ctx)
	if err != nil || active != nil {
		return
	}
	lastCompleted, err := s.store.LastCompletedEditionDate(ctx)
	if err != nil {
		return
	}
	fromDate, dueDate, ok, err := CatchUpWindow(time.Now().In(s.loc), settings.ScheduleCron, s.loc, s.catchUpMaxDays, lastCompleted)
	if err != nil || !ok {
		return
	}
	existing, err := s.store.EditionDatesWithRuns(ctx, fromDate, dueDate)
	if err != nil {
		return
	}
	from, err := time.ParseInLocation("2006-01-02", fromDate, s.loc)
	if err != nil {
		return
	}
	due, err := time.ParseInLocation("2006-01-02", dueDate, s.loc)
	if err != nil {
		return
	}
	for d := from; !d.After(due); d = d.AddDate(0, 0, 1) {
		ds := d.Format("2006-01-02")
		if existing[ds] {
			continue
		}
		if _, err := s.worker.RequestRun(ctx, ds, "catch_up"); err != nil {
			return
		}
		if s.logger != nil {
			s.logger.Info("created catch-up edition run", "edition_date", ds)
		}
		return
	}
}

// CatchUpWindow returns the inclusive date range that should be inspected for missed editions.
// On a fresh database it only fills today's edition after today's scheduled time has passed,
// never an older date that was not previously tracked. Existing run dates are checked by the caller.
func CatchUpWindow(now time.Time, spec string, loc *time.Location, catchUpMaxDays int, lastCompleted *string) (string, string, bool, error) {
	if catchUpMaxDays <= 0 {
		return "", "", false, nil
	}
	if loc == nil {
		loc = now.Location()
	}
	now = now.In(loc)
	dueTime, ok, err := LatestDueTime(now, spec, loc)
	if err != nil || !ok {
		return "", "", false, err
	}
	dueDate := dueTime.In(loc).Format("2006-01-02")
	today := now.Format("2006-01-02")
	startOfDue := time.Date(dueTime.In(loc).Year(), dueTime.In(loc).Month(), dueTime.In(loc).Day(), 0, 0, 0, 0, loc)
	windowStart := startOfDue.AddDate(0, 0, -(catchUpMaxDays - 1))
	var from time.Time
	if lastCompleted == nil {
		if dueDate != today {
			return "", "", false, nil
		}
		from = startOfDue
	} else {
		lastDate, err := time.ParseInLocation("2006-01-02", *lastCompleted, loc)
		if err != nil {
			return "", "", false, err
		}
		if !lastDate.Before(startOfDue) {
			return "", "", false, nil
		}
		from = lastDate.AddDate(0, 0, 1)
		if from.Before(windowStart) {
			from = windowStart
		}
	}
	if from.After(startOfDue) {
		return "", "", false, nil
	}
	return from.Format("2006-01-02"), dueDate, true, nil
}

func NextRunTime(spec string, after time.Time, loc *time.Location) (time.Time, error) {
	sched, err := cronParser.Parse(spec)
	if err != nil {
		return time.Time{}, err
	}
	if loc == nil {
		loc = time.UTC
	}
	return sched.Next(after.In(loc)), nil
}

func LatestDueTime(now time.Time, spec string, loc *time.Location) (time.Time, bool, error) {
	sched, err := cronParser.Parse(spec)
	if err != nil {
		return time.Time{}, false, err
	}
	if loc == nil {
		loc = now.Location()
	}
	now = now.In(loc)
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	for offset := 0; offset <= 370*5; offset++ {
		dayStart := todayStart.AddDate(0, 0, -offset)
		dayEnd := dayStart.AddDate(0, 0, 1)
		t := sched.Next(dayStart.Add(-time.Second))
		var last time.Time
		for !t.IsZero() && t.Before(dayEnd) && !t.After(now) {
			last = t
			t = sched.Next(t)
		}
		if !last.IsZero() {
			return last, true, nil
		}
	}
	return time.Time{}, false, nil
}
