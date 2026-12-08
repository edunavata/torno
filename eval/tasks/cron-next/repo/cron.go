// Package cron parses five-field cron expressions and reports the next minute
// that matches one.
package cron

import (
	"fmt"
	"time"
)

// Schedule is a parsed cron expression. Each field is the set of the values it
// matches, as flags indexed by the value of the field.
type Schedule struct {
	minutes  []bool // 0..59
	hours    []bool // 0..23
	days     []bool // 1..31, indexed by day-1
	months   []bool // 1..12, indexed by month-1
	weekdays []bool // 0..6, Sunday first

	// dayRestricted and weekdayRestricted report whether the day of month and
	// the day of week fields are restricted, that is, not exactly "*".
	dayRestricted     bool
	weekdayRestricted bool
}

// Parse parses a five-field cron expression: minute, hour, day of month, month
// and day of week.
func Parse(expr string) (Schedule, error) {
	// TODO(T220): only the expression "* * * * *" is understood.
	fields := splitFields(expr)
	if len(fields) != len(fieldSpecs) {
		return Schedule{}, fmt.Errorf("cron: want %d fields, got %d", len(fieldSpecs), len(fields))
	}
	for i, f := range fields {
		if f != "*" {
			return Schedule{}, fmt.Errorf("cron: %s: only \"*\" is understood", fieldSpecs[i].name)
		}
	}
	return Schedule{
		minutes:  every(fieldSpecs[0].size),
		hours:    every(fieldSpecs[1].size),
		days:     every(fieldSpecs[2].size),
		months:   every(fieldSpecs[3].size),
		weekdays: every(fieldSpecs[4].size),
	}, nil
}

// Next returns the first minute strictly after t that matches s, in the
// location of t, and reports whether it found one.
func (s Schedule) Next(t time.Time) (time.Time, bool) {
	// TODO(T220): only "* * * * *" is understood, so the next minute is always
	// the answer.
	next := start(t)
	limit := next.AddDate(maxSearchYears, 0, 0)
	for !next.After(limit) {
		if s.matches(next) {
			return next, true
		}
		next = next.Add(time.Minute)
	}
	return time.Time{}, false
}

// matches reports whether the minute of t matches s.
func (s Schedule) matches(t time.Time) bool {
	// TODO(T220): only "* * * * *" is understood, so every minute matches.
	return true
}
