package service

import (
	"errors"
	"testing"
	"time"

	"github.com/great-magician-01/foundation/internal/model"
)

func TestLatestDueTime(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	before := time.Date(2026, 12, 26, 6, 30, 0, 0, loc)
	due, ok, err := LatestDueTime(before, "0 7 * * *", loc)
	if err != nil || !ok {
		t.Fatalf("LatestDueTime before: ok=%v err=%v", ok, err)
	}
	if want := time.Date(2026, 12, 25, 7, 0, 0, 0, loc); !due.Equal(want) {
		t.Fatalf("before schedule due = %s, want %s", due, want)
	}
	after := time.Date(2026, 12, 26, 22, 51, 0, 0, loc)
	due, ok, err = LatestDueTime(after, "0 7 * * *", loc)
	if err != nil || !ok {
		t.Fatalf("LatestDueTime after: ok=%v err=%v", ok, err)
	}
	if want := time.Date(2026, 12, 26, 7, 0, 0, 0, loc); !due.Equal(want) {
		t.Fatalf("after schedule due = %s, want %s", due, want)
	}
	next, err := NextRunTime("0 7 * * *", after, loc)
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 12, 27, 7, 0, 0, 0, loc); !next.Equal(want) {
		t.Fatalf("next = %s, want %s", next, want)
	}
	if err := ValidateCron("not a cron"); err == nil {
		t.Fatalf("expected invalid cron error")
	}
	if err := ValidateCron("0 7 * * *"); err != nil {
		t.Fatalf("valid cron rejected: %v", err)
	}
}

func TestCatchUpWindow(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	sptr := func(s string) *string { return &s }
	nowAfter := time.Date(2026, 12, 26, 22, 51, 0, 0, loc)
	from, due, ok, err := CatchUpWindow(nowAfter, "0 7 * * *", loc, 2, nil)
	if err != nil || !ok || from != "2026-12-26" || due != "2026-12-26" {
		t.Fatalf("fresh after schedule: from=%s due=%s ok=%v err=%v", from, due, ok, err)
	}
	before := time.Date(2026, 12, 26, 6, 30, 0, 0, loc)
	_, _, ok, err = CatchUpWindow(before, "0 7 * * *", loc, 2, nil)
	if err != nil || ok {
		t.Fatalf("fresh before schedule should not catch up: ok=%v err=%v", ok, err)
	}
	from, due, ok, err = CatchUpWindow(nowAfter, "0 7 * * *", loc, 2, sptr("2026-12-24"))
	if err != nil || !ok || from != "2026-12-25" || due != "2026-12-26" {
		t.Fatalf("gap window: from=%s due=%s ok=%v err=%v", from, due, ok, err)
	}
	from, due, ok, err = CatchUpWindow(nowAfter, "0 7 * * *", loc, 2, sptr("2026-12-20"))
	if err != nil || !ok || from != "2026-12-25" || due != "2026-12-26" {
		t.Fatalf("capped window: from=%s due=%s ok=%v err=%v", from, due, ok, err)
	}
	_, _, ok, err = CatchUpWindow(nowAfter, "0 7 * * *", loc, 2, sptr("2026-12-26"))
	if err != nil || ok {
		t.Fatalf("already completed today should not catch up: ok=%v err=%v", ok, err)
	}
	_, _, ok, err = CatchUpWindow(nowAfter, "0 7 * * *", loc, 0, sptr("2026-12-24"))
	if err != nil || ok {
		t.Fatalf("disabled catch-up should return ok=false: ok=%v err=%v", ok, err)
	}
}

func TestOutboxBackoff(t *testing.T) {
	if got := outboxBackoff(1); got != 5*time.Second {
		t.Fatalf("attempt 1 = %s", got)
	}
	if got := outboxBackoff(3); got != 20*time.Second {
		t.Fatalf("attempt 3 = %s", got)
	}
	if got := outboxBackoff(100); got != 10*time.Minute {
		t.Fatalf("attempt 100 = %s, want cap", got)
	}
}

func TestNormalizeStoredCron(t *testing.T) {
	for _, bad := range []string{"@every 1s", "*/5 * * * *", "CRON_TZ=UTC 0 7 * * *", ""} {
		got, changed := normalizeStoredCron(bad)
		if !changed || got != fallbackScheduleCron {
			t.Fatalf("normalizeStoredCron(%q) = %q,%v", bad, got, changed)
		}
	}
	if got, changed := normalizeStoredCron("0 8 * * *"); changed || got != "0 8 * * *" {
		t.Fatalf("valid daily cron must pass through unchanged, got %q,%v", got, changed)
	}
}

func TestRequestRunValidation(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	w := NewRunWorker(nil, nil, nil, loc, time.Minute, time.Minute)
	if _, err := w.RequestRun(t.Context(), "2026/12/26", model.TriggerManual); err == nil {
		t.Fatalf("expected invalid date error")
	}
	future := time.Now().In(loc).AddDate(0, 0, 1).Format("2006-01-02")
	_, err := w.RequestRun(t.Context(), future, model.TriggerManual)
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("future date error = %#v, want ValidationError", err)
	}
	today := time.Now().In(loc).Format("2006-01-02")
	_, err = w.RequestRun(t.Context(), today, "unknown")
	if !errors.As(err, &ve) {
		t.Fatalf("invalid trigger error = %#v, want ValidationError", err)
	}
}

func TestValidateCronStrict(t *testing.T) {
	bad := []string{"@daily", "@every 1h", "*/5 * * * *", "0 * * * *", "TZ=UTC 0 7 * * *", "0 7 * * * *"}
	for _, spec := range bad {
		if err := ValidateCron(spec); err == nil {
			t.Fatalf("ValidateCron(%q) should fail", spec)
		}
	}
	if err := ValidateCron("30 7 * * *"); err != nil {
		t.Fatalf("ValidateCron valid failed: %v", err)
	}
}

func TestLatestDueTimeLeapDay(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, loc)
	due, ok, err := LatestDueTime(now, "0 7 29 2 *", loc)
	if err != nil || !ok {
		t.Fatalf("leap day LatestDueTime: ok=%v err=%v", ok, err)
	}
	want := time.Date(2024, 2, 29, 7, 0, 0, 0, loc)
	if !due.Equal(want) {
		t.Fatalf("leap day due = %s, want %s", due, want)
	}
}

func TestNewOutboxWorkerLeaseTimeout(t *testing.T) {
	cases := []struct {
		name        string
		sendTimeout []time.Duration
		want        time.Duration
	}{
		{"default", nil, 3 * time.Minute},
		{"zero", []time.Duration{0}, 3 * time.Minute},
		{"derived", []time.Duration{90 * time.Second}, 210 * time.Second},
		{"min floor", []time.Duration{5 * time.Second}, time.Minute},
	}
	for _, tc := range cases {
		w := NewOutboxWorker(nil, nil, nil, time.Second, tc.sendTimeout...)
		if w.leaseTimeout != tc.want {
			t.Fatalf("%s: leaseTimeout = %s, want %s", tc.name, w.leaseTimeout, tc.want)
		}
	}
	// Four-argument compatibility call.
	w4 := NewOutboxWorker(nil, nil, nil, time.Second)
	if w4.leaseTimeout != 3*time.Minute {
		t.Fatalf("4-arg leaseTimeout = %s", w4.leaseTimeout)
	}
}
