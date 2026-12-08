package cron

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// maxSearchYears is the number of years Next looks ahead of its argument.
const maxSearchYears = 5

// fieldSpec describes one of the five fields of a cron expression.
type fieldSpec struct {
	name   string         // name of the field in error messages
	min    int            // smallest value of the field
	max    int            // largest value of the field
	size   int            // number of values the field can match
	names  map[string]int // names of the values, nil when the field has none
	sunday bool           // whether 7 is another name for the value 0
}

// index returns the position in the set of the field of the value v.
func (f fieldSpec) index(v int) int {
	if f.sunday && v == 7 {
		return 0
	}
	return v - f.min
}

// fieldSpecs holds the fields of a cron expression, in order.
var fieldSpecs = [...]fieldSpec{
	{name: "minute", min: 0, max: 59, size: 60},
	{name: "hour", min: 0, max: 23, size: 24},
	{name: "day-of-month", min: 1, max: 31, size: 31},
	{name: "month", min: 1, max: 12, size: 12, names: monthNames},
	{name: "day-of-week", min: 0, max: 7, size: 7, names: weekdayNames, sunday: true},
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

// parseField parses one field of an expression and returns the values it
// matches, as flags indexed by fieldSpec.index.
func parseField(spec fieldSpec, text string) ([]bool, error) {
	set := make([]bool, spec.size)
	for _, item := range strings.Split(text, ",") {
		if err := parseItem(spec, set, item); err != nil {
			return nil, err
		}
	}
	return set, nil
}

// parseItem parses one comma-separated item of a field and sets every value it
// matches.
func parseItem(spec fieldSpec, set []bool, item string) error {
	body, step, err := splitStep(spec, item)
	if err != nil {
		return err
	}
	low, high, err := parseBounds(spec, body)
	if err != nil {
		return err
	}
	for v := low; v <= high; v += step {
		set[spec.index(v)] = true
	}
	return nil
}

// splitStep splits an item into the body of the item and its step. An item
// without a step has a step of 1, and a step may follow only "*" or a range.
func splitStep(spec fieldSpec, item string) (string, int, error) {
	i := strings.IndexByte(item, '/')
	if i < 0 {
		return item, 1, nil
	}
	body := item[:i]
	if body != "*" && !strings.Contains(body, "-") {
		return "", 0, fmt.Errorf("cron: %s: a step may follow only \"*\" or a range, not %q", spec.name, item)
	}
	step, ok := number(item[i+1:])
	if !ok {
		return "", 0, fmt.Errorf("cron: %s: bad step in %q", spec.name, item)
	}
	if step < 1 {
		return "", 0, fmt.Errorf("cron: %s: step %d is not positive", spec.name, step)
	}
	return body, step, nil
}

// parseBounds parses the body of an item, "*", a value or a range, and returns
// its first and its last value.
func parseBounds(spec fieldSpec, body string) (int, int, error) {
	if body == "*" {
		return spec.min, spec.max, nil
	}
	if i := strings.IndexByte(body, '-'); i >= 0 {
		low, err := parseValue(spec, body[:i])
		if err != nil {
			return 0, 0, err
		}
		high, err := parseValue(spec, body[i+1:])
		if err != nil {
			return 0, 0, err
		}
		if low > high {
			return 0, 0, fmt.Errorf("cron: %s: range %q is reversed", spec.name, body)
		}
		return low, high, nil
	}
	v, err := parseValue(spec, body)
	if err != nil {
		return 0, 0, err
	}
	return v, v, nil
}

// parseValue parses one value of a field: a number in the range of the field
// or, in the month and day-of-week fields, a three-letter name.
func parseValue(spec fieldSpec, text string) (int, error) {
	if v, ok := spec.names[strings.ToUpper(text)]; ok {
		return v, nil
	}
	v, ok := number(text)
	if !ok {
		return 0, fmt.Errorf("cron: %s: bad value %q", spec.name, text)
	}
	if v < spec.min || v > spec.max {
		return 0, fmt.Errorf("cron: %s: value %d is outside %d-%d", spec.name, v, spec.min, spec.max)
	}
	return v, nil
}

// number parses a decimal number of one or more digits.
func number(text string) (int, bool) {
	if text == "" {
		return 0, false
	}
	for i := 0; i < len(text); i++ {
		if text[i] < '0' || text[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(text)
	if err != nil {
		return 0, false
	}
	return n, true
}
