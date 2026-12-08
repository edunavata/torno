package cron

import (
	"strings"
	"time"
)

// maxSearchYears is the number of years Next looks ahead of its argument.
const maxSearchYears = 5

// fieldSpec describes one of the five fields of a cron expression.
type fieldSpec struct {
	name  string         // name of the field in error messages
	min   int            // smallest value of the field
	max   int            // largest value of the field
	size  int            // number of values the field can match
	names map[string]int // names of the values, nil when the field has none
}

// fieldSpecs holds the fields of a cron expression, in order.
var fieldSpecs = [...]fieldSpec{
	{name: "minute", min: 0, max: 59, size: 60},
	{name: "hour", min: 0, max: 23, size: 24},
	{name: "day-of-month", min: 1, max: 31, size: 31},
	{name: "month", min: 1, max: 12, size: 12, names: monthNames},
	{name: "day-of-week", min: 0, max: 7, size: 7, names: weekdayNames},
}

// monthNames maps the name of a month to its number.
var monthNames = map[string]int{
	"JAN": 1,
	"FEB": 2,
	"MAR": 3,
	"APR": 4,
	"MAY": 5,
	"JUN": 6,
	"JUL": 7,
	"AUG": 8,
	"SEP": 9,
	"OCT": 10,
	"NOV": 11,
	"DEC": 12,
}

// weekdayNames maps the name of a weekday to its number.
var weekdayNames = map[string]int{
	"SUN": 0,
	"MON": 1,
	"TUE": 2,
	"WED": 3,
	"THU": 4,
	"FRI": 5,
	"SAT": 6,
}

// splitFields splits an expression into its fields.
func splitFields(expr string) []string {
	return strings.Fields(expr)
}

// every returns a set of size flags, all of them set.
func every(size int) []bool {
	set := make([]bool, size)
	for i := range set {
		set[i] = true
	}
	return set
}

// start returns the first minute Next looks at: the minute that follows t.
func start(t time.Time) time.Time {
	next := time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, t.Location())
	return next.Add(time.Minute)
}
