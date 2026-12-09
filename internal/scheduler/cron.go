package scheduler

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// CronSchedule represents a parsed 5-field standard Cron expression (minute hour dom month dow).
type CronSchedule struct {
	minutes     [60]bool
	hours       [24]bool
	daysOfMonth [32]bool
	months      [13]bool
	daysOfWeek  [7]bool
	domWildcard bool
	dowWildcard bool
}

// ParseCron parses a 5-field Cron expression such as "0 2 * * *" or "*/30 * * * *".
func ParseCron(expr string) (*CronSchedule, error) {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != 5 {
		return nil, fmt.Errorf("expected 5 cron fields, got %d (%q)", len(fields), expr)
	}

	s := &CronSchedule{
		domWildcard: fields[2] == "*",
		dowWildcard: fields[4] == "*",
	}

	if err := parseField(fields[0], 0, 59, s.minutes[:], false); err != nil {
		return nil, fmt.Errorf("invalid minute field %q: %w", fields[0], err)
	}
	if err := parseField(fields[1], 0, 23, s.hours[:], false); err != nil {
		return nil, fmt.Errorf("invalid hour field %q: %w", fields[1], err)
	}
	if err := parseField(fields[2], 1, 31, s.daysOfMonth[:], false); err != nil {
		return nil, fmt.Errorf("invalid day-of-month field %q: %w", fields[2], err)
	}
	if err := parseField(fields[3], 1, 12, s.months[:], false); err != nil {
		return nil, fmt.Errorf("invalid month field %q: %w", fields[3], err)
	}
	if err := parseField(fields[4], 0, 7, s.daysOfWeek[:], true); err != nil {
		return nil, fmt.Errorf("invalid day-of-week field %q: %w", fields[4], err)
	}

	return s, nil
}

func parseField(expr string, minVal, maxVal int, target []bool, isDOW bool) error {
	parts := strings.Split(expr, ",")
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return fmt.Errorf("empty sub-expression")
		}

		step := 1
		rangeExpr := part
		if strings.Contains(part, "/") {
			slashParts := strings.Split(part, "/")
			if len(slashParts) != 2 {
				return fmt.Errorf("invalid step syntax %q", part)
			}
			rangeExpr = slashParts[0]
			parsedStep, err := strconv.Atoi(slashParts[1])
			if err != nil || parsedStep <= 0 {
				return fmt.Errorf("invalid step value %q", slashParts[1])
			}
			step = parsedStep
		}

		var start, end int
		if rangeExpr == "*" {
			start = minVal
			end = maxVal
			if isDOW {
				end = 6
			}
		} else if strings.Contains(rangeExpr, "-") {
			dashParts := strings.Split(rangeExpr, "-")
			if len(dashParts) != 2 {
				return fmt.Errorf("invalid range syntax %q", rangeExpr)
			}
			var err1, err2 error
			start, err1 = strconv.Atoi(dashParts[0])
			end, err2 = strconv.Atoi(dashParts[1])
			if err1 != nil || err2 != nil || start > end || start < minVal || end > maxVal {
				return fmt.Errorf("range out of bounds %q", rangeExpr)
			}
		} else {
			val, err := strconv.Atoi(rangeExpr)
			if err != nil || val < minVal || val > maxVal {
				return fmt.Errorf("value out of bounds %q", rangeExpr)
			}
			start = val
			end = val
		}

		for v := start; v <= end; v += step {
			idx := v
			if isDOW && idx == 7 {
				idx = 0
			}
			if idx >= 0 && idx < len(target) {
				target[idx] = true
			}
		}
	}
	return nil
}

func (s *CronSchedule) dayMatches(t time.Time) bool {
	domMatch := s.daysOfMonth[t.Day()]
	dowMatch := s.daysOfWeek[int(t.Weekday())]
	if !s.domWildcard && !s.dowWildcard {
		return domMatch || dowMatch
	}
	return domMatch && dowMatch
}

// Next returns the next trigger time strictly after `after`. Returns zero time if unreachable within 4 years.
func (s *CronSchedule) Next(after time.Time) time.Time {
	t := after.Truncate(time.Minute).Add(time.Minute)
	limit := after.Add(4 * 366 * 24 * time.Hour)

	for t.Before(limit) {
		if !s.months[int(t.Month())] {
			// Advance to 1st of next month at 00:00
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, t.Location())
			continue
		}
		if !s.dayMatches(t) {
			// Advance to next day at 00:00
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, t.Location())
			continue
		}
		if !s.hours[t.Hour()] {
			// Advance to next hour at :00
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, t.Location())
			continue
		}
		if !s.minutes[t.Minute()] {
			t = t.Add(time.Minute)
			continue
		}
		return t
	}

	return time.Time{}
}

