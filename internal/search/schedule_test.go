package search

import (
	"testing"
	"time"
)

func TestUpdateScheduleParseAndWindow(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want int
	}{
		{"00:00", 0},
		{"6:05", 6*60 + 5},
		{"22：30", 22*60 + 30},
		{"23:59", 23*60 + 59},
	} {
		got, err := ParseClockTime(tc.raw)
		if err != nil || got != tc.want {
			t.Fatalf("ParseClockTime(%q) = (%d, %v), want %d", tc.raw, got, err, tc.want)
		}
	}
	for _, bad := range []string{"", "24:00", "12:60", "12", "12:30:00", "-1:00", "ab:cd", "12:"} {
		if _, err := ParseClockTime(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}

	if got := FormatClockTime(22*60 + 5); got != "22:05" {
		t.Fatalf("FormatClockTime got %q", got)
	}

	if err := (UpdateSchedule{Enabled: true, StartMinute: 600, EndMinute: 600}).Validate(); err == nil {
		t.Fatal("expected error for equal start and end")
	}

	loc := time.Local
	day := func(h, m int) time.Time {
		return time.Date(2026, 12, 31, h, m, 0, 0, loc)
	}

	sameDay := UpdateSchedule{Enabled: true, StartMinute: 12 * 60, EndMinute: 14 * 60}
	if sameDay.WindowLabel() != "12:00 - 14:00" {
		t.Fatalf("unexpected WindowLabel: %q", sameDay.WindowLabel())
	}
	if sameDay.Contains(day(11, 59)) || !sameDay.Contains(day(12, 0)) || !sameDay.Contains(day(13, 59)) || sameDay.Contains(day(14, 0)) {
		t.Fatal("same-day window boundary mismatch")
	}
	if got := sameDay.NextTransition(day(10, 0)); !got.Equal(day(12, 0)) {
		t.Fatalf("NextTransition(10:00) = %v, want 12:00", got)
	}
	if got := sameDay.NextTransition(day(12, 30)); !got.Equal(day(14, 0)) {
		t.Fatalf("NextTransition(12:30) = %v, want 14:00", got)
	}
	if got := sameDay.NextTransition(day(15, 0)); !got.Equal(day(12, 0).AddDate(0, 0, 1)) {
		t.Fatalf("NextTransition(15:00) = %v, want tomorrow 12:00", got)
	}

	overnight := UpdateSchedule{Enabled: true, StartMinute: 22 * 60, EndMinute: 6 * 60}
	if overnight.WindowLabel() != "22:00 - 次日 06:00" {
		t.Fatalf("unexpected overnight WindowLabel: %q", overnight.WindowLabel())
	}
	if overnight.Contains(day(21, 59)) || !overnight.Contains(day(22, 0)) || !overnight.Contains(day(2, 30)) || overnight.Contains(day(6, 0)) {
		t.Fatal("overnight window boundary mismatch")
	}
	if got := overnight.NextTransition(day(23, 0)); !got.Equal(day(6, 0).AddDate(0, 0, 1)) {
		t.Fatalf("NextTransition(23:00) = %v, want tomorrow 06:00", got)
	}
	if got := overnight.NextTransition(day(2, 0)); !got.Equal(day(6, 0)) {
		t.Fatalf("NextTransition(02:00) = %v, want 06:00", got)
	}

	disabled := UpdateSchedule{Enabled: false, StartMinute: 22 * 60, EndMinute: 6 * 60}
	if !disabled.Contains(day(14, 0)) {
		t.Fatal("disabled schedule must always allow updates")
	}
}

func TestUpdateSchedulePersistence(t *testing.T) {
	ctx := t.Context()
	x, _ := tempIndex(t)
	if def := x.UpdateSchedule(); def != DefaultUpdateSchedule() {
		t.Fatalf("unexpected default schedule: %+v", def)
	}
	sched := UpdateSchedule{Enabled: true, StartMinute: 23 * 60, EndMinute: 7*60 + 30}
	check(t, x.SetUpdateSchedule(ctx, sched))
	if got := x.UpdateSchedule(); got != sched {
		t.Fatalf("got %+v want %+v", got, sched)
	}
	check(t, x.Close())
	y, err := Open(x.private)
	check(t, err)
	defer y.Close()
	if got := y.UpdateSchedule(); got != sched {
		t.Fatalf("schedule lost on restart: got %+v want %+v", got, sched)
	}
}
