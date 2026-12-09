package work

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"
)

func parseCadence(value string) (time.Duration, error) {
	value = strings.TrimSpace(strings.ToLower(value))
	if len(value) < 2 {
		return 0, fmt.Errorf("cadence %q: want a number and a unit, e.g. 7d", value)
	}
	n, err := strconv.Atoi(value[:len(value)-1])
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("cadence %q: want a positive number then a unit (m, h, d, w), e.g. 7d", value)
	}
	switch value[len(value)-1] {
	case 'm':
		return time.Duration(n) * time.Minute, nil
	case 'h':
		return time.Duration(n) * time.Hour, nil
	case 'd':
		return time.Duration(n) * 24 * time.Hour, nil
	case 'w':
		return time.Duration(n) * 7 * 24 * time.Hour, nil
	default:
		return 0, fmt.Errorf("cadence %q: unknown unit %q; use m, h, d, or w", value, value[len(value)-1:])
	}
}

func runClocks(last, attempt sql.NullString) (*time.Time, *time.Time) {
	var lastRun, lastAttempt *time.Time
	if last.Valid && last.String != "" {
		value := parseTime(last.String)
		lastRun = &value
	}
	if attempt.Valid && attempt.String != "" {
		value := parseTime(attempt.String)
		lastAttempt = &value
	} else {
		lastAttempt = lastRun
	}
	return lastRun, lastAttempt
}
