package search

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// UpdateSchedule restricts automatic background indexing updates to a daily
// local time window. Windows where StartMinute > EndMinute cross midnight.
type UpdateSchedule struct {
	Enabled     bool
	StartMinute int // 0..1439
	EndMinute   int // 0..1439
}

// DefaultUpdateSchedule returns a disabled schedule with an overnight preset.
func DefaultUpdateSchedule() UpdateSchedule {
	return UpdateSchedule{
		Enabled:     false,
		StartMinute: 22 * 60,
		EndMinute:   6 * 60,
	}
}

// ParseClockTime parses a 24-hour clock string such as "22:00" or "06:30".
func ParseClockTime(raw string) (int, error) {
	s := strings.TrimSpace(raw)
	s = strings.ReplaceAll(s, "：", ":")
	hourStr, minStr, ok := strings.Cut(s, ":")
	if !ok || strings.Contains(minStr, ":") {
		return 0, errors.New("时间格式无效，请填写如 22:00 或 06:30")
	}
	hourStr = strings.TrimSpace(hourStr)
	minStr = strings.TrimSpace(minStr)
	if hourStr == "" || minStr == "" {
		return 0, errors.New("时间格式无效，请填写如 22:00 或 06:30")
	}
	if !isAllDigits(hourStr) || !isAllDigits(minStr) {
		return 0, errors.New("时间格式无效，请填写如 22:00 或 06:30")
	}
	hour, err := strconv.Atoi(hourStr)
	if err != nil || hour < 0 || hour > 23 {
		return 0, errors.New("小时范围应在 00 至 23 之间")
	}
	minute, err := strconv.Atoi(minStr)
	if err != nil || minute < 0 || minute > 59 {
		return 0, errors.New("分钟范围应在 00 至 59 之间")
	}
	return hour*60 + minute, nil
}

func isAllDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// FormatClockTime formats minutes since midnight into "HH:MM".
func FormatClockTime(minute int) string {
	m := minute % 1440
	if m < 0 {
		m += 1440
	}
	return fmt.Sprintf("%02d:%02d", m/60, m%60)
}

func (s UpdateSchedule) Validate() error {
	if s.StartMinute < 0 || s.StartMinute >= 1440 || s.EndMinute < 0 || s.EndMinute >= 1440 {
		return errors.New("时间范围无效")
	}
	if s.Enabled && s.StartMinute == s.EndMinute {
		return errors.New("计划开始时间与结束时间不能相同")
	}
	return nil
}

func (s UpdateSchedule) Normalized() UpdateSchedule {
	def := DefaultUpdateSchedule()
	if s.StartMinute < 0 || s.StartMinute >= 1440 {
		s.StartMinute = def.StartMinute
	}
	if s.EndMinute < 0 || s.EndMinute >= 1440 {
		s.EndMinute = def.EndMinute
	}
	if s.StartMinute == s.EndMinute {
		s.StartMinute = def.StartMinute
		s.EndMinute = def.EndMinute
	}
	return s
}

func (s UpdateSchedule) Contains(t time.Time) bool {
	if !s.Enabled {
		return true
	}
	m := t.Hour()*60 + t.Minute()
	if s.StartMinute < s.EndMinute {
		return m >= s.StartMinute && m < s.EndMinute
	}
	if s.StartMinute > s.EndMinute {
		return m >= s.StartMinute || m < s.EndMinute
	}
	return true
}

func (s UpdateSchedule) NextTransition(now time.Time) time.Time {
	targetMin := s.StartMinute
	if s.Contains(now) {
		targetMin = s.EndMinute
	}
	target := time.Date(now.Year(), now.Month(), now.Day(), targetMin/60, targetMin%60, 0, 0, now.Location())
	if !target.After(now) {
		target = target.AddDate(0, 0, 1)
	}
	return target
}

func (s UpdateSchedule) WindowLabel() string {
	s = s.Normalized()
	if s.StartMinute > s.EndMinute {
		return fmt.Sprintf("%s - 次日 %s", FormatClockTime(s.StartMinute), FormatClockTime(s.EndMinute))
	}
	return fmt.Sprintf("%s - %s", FormatClockTime(s.StartMinute), FormatClockTime(s.EndMinute))
}

func (x *Index) loadUpdateSchedule(ctx context.Context) (UpdateSchedule, error) {
	if err := x.ensureSettings(ctx); err != nil {
		return DefaultUpdateSchedule(), err
	}
	def := DefaultUpdateSchedule()
	var rawEnabled, rawStart, rawEnd string
	err := x.db.QueryRowContext(ctx, `SELECT
		coalesce((SELECT value FROM settings WHERE key='index_schedule_enabled'),'0'),
		coalesce((SELECT value FROM settings WHERE key='index_schedule_start'),''),
		coalesce((SELECT value FROM settings WHERE key='index_schedule_end'),'')`).Scan(&rawEnabled, &rawStart, &rawEnd)
	if err != nil {
		return def, err
	}
	sched := def
	sched.Enabled = rawEnabled == "1"
	if v, err := strconv.Atoi(strings.TrimSpace(rawStart)); err == nil && v >= 0 && v < 1440 {
		sched.StartMinute = v
	}
	if v, err := strconv.Atoi(strings.TrimSpace(rawEnd)); err == nil && v >= 0 && v < 1440 {
		sched.EndMinute = v
	}
	return sched.Normalized(), nil
}

// UpdateSchedule returns the active scheduled indexing update configuration.
func (x *Index) UpdateSchedule() UpdateSchedule {
	if p := x.updateSchedule.Load(); p != nil {
		return *p
	}
	return DefaultUpdateSchedule()
}

// SetUpdateSchedule validates and persists the scheduled indexing update configuration.
func (x *Index) SetUpdateSchedule(ctx context.Context, sched UpdateSchedule) error {
	if err := sched.Validate(); err != nil {
		return err
	}
	sched = sched.Normalized()
	if err := x.ensureSettings(ctx); err != nil {
		return err
	}
	rawEnabled := "0"
	if sched.Enabled {
		rawEnabled = "1"
	}
	err := x.write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO settings(key,value) VALUES('index_schedule_enabled',?)`, rawEnabled); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO settings(key,value) VALUES('index_schedule_start',?)`, strconv.Itoa(sched.StartMinute)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO settings(key,value) VALUES('index_schedule_end',?)`, strconv.Itoa(sched.EndMinute)); err != nil {
			return err
		}
		return nil
	})
	if err == nil {
		cloned := sched
		x.updateSchedule.Store(&cloned)
	}
	return err
}
