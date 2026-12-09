package scheduler

import (
	"testing"
	"time"
)

func TestParseCronAndNext(t *testing.T) {
	sched, err := ParseCron("0 2 * * *")
	if err != nil {
		t.Fatalf("ParseCron failed: %v", err)
	}

	loc := time.FixedZone("CST", 8*3600)
	base := time.Date(2026, 12, 9, 1, 30, 0, 0, loc)
	next := sched.Next(base)
	want := time.Date(2026, 12, 9, 2, 0, 0, 0, loc)
	if !next.Equal(want) {
		t.Fatalf("expected %v, got %v", want, next)
	}

	after := time.Date(2026, 12, 9, 2, 0, 10, 0, loc)
	nextDay := sched.Next(after)
	wantNextDay := time.Date(2026, 12, 10, 2, 0, 0, 0, loc)
	if !nextDay.Equal(wantNextDay) {
		t.Fatalf("expected %v, got %v", wantNextDay, nextDay)
	}

	// Step syntax
	stepSched, err := ParseCron("*/15 * * * *")
	if err != nil {
		t.Fatalf("ParseCron step failed: %v", err)
	}
	nextStep := stepSched.Next(time.Date(2026, 12, 9, 10, 16, 0, 0, loc))
	wantStep := time.Date(2026, 12, 9, 10, 30, 0, 0, loc)
	if !nextStep.Equal(wantStep) {
		t.Fatalf("expected %v, got %v", wantStep, nextStep)
	}

	if _, err := ParseCron("invalid cron"); err == nil {
		t.Fatalf("expected error for invalid cron expression")
	}
}

