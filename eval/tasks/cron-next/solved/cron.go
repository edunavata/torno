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
	fields := splitFields(expr)
	if len(fields) != len(fieldSpecs) {
		return Schedule{}, fmt.Errorf("cron: want %d fields, got %d", len(fieldSpecs), len(fields))
	}
	sets := make([][]bool, len(fieldSpecs))
	for i, spec := range fieldSpecs {
		set, err := parseField(spec, fields[i])
		if err != nil {
			return Schedule{}, err
		}
		sets[i] = set
	}
	return Schedule{
		minutes:           sets[0],
		hours:             sets[1],
		days:              sets[2],
		months:            sets[3],
		weekdays:          sets[4],
		dayRestricted:     fields[2] != "*",
		weekdayRestricted: fields[4] != "*",
	}, nil
}

// Next returns the first minute strictly after t that matches s, in the
// location of t, and reports whether it found one.
func (s Schedule) Next(t time.Time) (time.Time, bool) {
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
	if !s.minutes[t.Minute()] || !s.hours[t.Hour()] || !s.months[int(t.Month())-1] {
		return false
	}

	day := s.days[t.Day()-1]
	weekday := s.weekdays[int(t.Weekday())]

	switch {
	case s.dayRestricted && s.weekdayRestricted:
		return day || weekday
	case s.dayRestricted:
		return day
	case s.weekdayRestricted:
		return weekday
	}
	return true
}
