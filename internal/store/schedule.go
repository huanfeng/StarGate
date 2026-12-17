package store

import (
	"fmt"
	"time"
)

// parseAt parses "HH:MM".
func parseAt(at string) (h, m int, err error) {
	if _, err = fmt.Sscanf(at, "%d:%d", &h, &m); err != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, fmt.Errorf("时间格式应为 HH:MM")
	}
	return h, m, nil
}

// Validate checks the schedule fields.
func (s Schedule) Validate() error {
	switch s.Kind {
	case "interval":
		if s.Hours < 1 || s.Hours > 24*30 {
			return fmt.Errorf("间隔应为 1~720 小时")
		}
	case "daily", "weekly":
		if _, _, err := parseAt(s.At); err != nil {
			return err
		}
		if s.Kind == "weekly" && (s.Weekday < 0 || s.Weekday > 6) {
			return fmt.Errorf("星期无效")
		}
	default:
		return fmt.Errorf("未知的周期类型")
	}
	return nil
}

// Next returns the next run time after the last run (zero = never ran).
// A task that never ran starts at the first slot after since (interval
// tasks run right away).
func (s Schedule) Next(last, since time.Time) time.Time {
	if !s.Enabled || s.Validate() != nil {
		return time.Time{}
	}
	if s.Kind == "interval" {
		if last.IsZero() {
			return since
		}
		return last.Add(time.Duration(s.Hours) * time.Hour)
	}
	from := last
	if from.IsZero() {
		from = since
	}
	h, m, _ := parseAt(s.At)
	t := time.Date(from.Year(), from.Month(), from.Day(), h, m, 0, 0, from.Location())
	for !t.After(from) || (s.Kind == "weekly" && int(t.Weekday()) != s.Weekday) {
		t = t.AddDate(0, 0, 1)
	}
	return t
}
