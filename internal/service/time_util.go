package service

import (
	"strings"
	"time"
)

// ParseDBTime flexibly parses datetime strings stored in SQLite (RFC3339, standard YYYY-MM-DD HH:MM:SS, etc.)
func ParseDBTime(str string) time.Time {
	str = strings.TrimSpace(str)
	if str == "" {
		return time.Now()
	}

	layouts := []string{
		"2006-01-02 15:04:05",
		time.RFC3339,
		"2006-01-02T15:04:05Z07:00",
		"2006-01-02T15:04:05",
		"2006-01-02 15:04",
		"2006-01-02",
	}

	for _, layout := range layouts {
		if t, err := time.Parse(layout, str); err == nil {
			return t
		}
	}

	return time.Now()
}
