#!/usr/bin/env bash
# Hidden checks for the cron-next scenario.
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > cron_hidden_test.go <<'EOF'
package cron

import (
	"strings"
	"testing"
	"time"
	_ "time/tzdata"
)

// hcTime parses an RFC 3339 instant and fails the test when it is invalid.
func hcTime(t *testing.T, s string) time.Time {
	t.Helper()
	ts, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatalf("bad test instant %q: %v", s, err)
	}
	return ts
}

// hcParse parses expr and fails the test when it is invalid.
func hcParse(t *testing.T, expr string) Schedule {
	t.Helper()
	s, err := Parse(expr)
	if err != nil {
		t.Fatalf("Parse(%q): %v, want no error", expr, err)
	}
	return s
}

// hcParseError parses expr and fails the test when it is valid or when the
// error does not name the wanted field. An empty field means any error.
func hcParseError(t *testing.T, expr, field string) {
	t.Helper()
	_, err := Parse(expr)
	if err == nil {
		t.Fatalf("Parse(%q), want an error", expr)
	}
	if field != "" && !strings.Contains(err.Error(), field) {
		t.Fatalf("Parse(%q): %v, want an error naming %q", expr, err, field)
	}
}

// hcCheckNext parses expr, computes the first matching minute after from and
// fails the test when it is not want.
func hcCheckNext(t *testing.T, expr string, from, want time.Time) {
	t.Helper()
	got, ok := hcParse(t, expr).Next(from)
	if !ok {
		t.Fatalf("Next(%q, %v) reported no match, want %v", expr, from, want)
	}
	if !got.Equal(want) {
		t.Fatalf("Next(%q, %v) = %v, want %v", expr, from, got, want)
	}
}

// TestHiddenParseValid checks the expressions Parse accepts.
func TestHiddenParseValid(t *testing.T) {
	valid := []string{
		"* * * * *",
		"  * * * * *  ",
		"*\t*\t*\t*\t*",
		"0  0 * * *",
		"5-5 * * * *",
		"*/100 * * * *",
		"05 05 05 05 05",
		"0,30 9,17 * JAN,JUL SUN-SAT",
		"*/15 * * * *",
		"1-30/5 * * * *",
		"0 0 1-31 * *",
		"0 0 30 2 *",
		"0 0 1 jan-mar/2 mon-fri",
		"0 0 * * 0-7",
		"0 0 * * 7-7",
		"0 0 * * */2",
		"0 0 */2 * 1",
		"0 0 29 2 *",
		"0 0 * DEC *",
	}
	for _, expr := range valid {
		t.Run(expr, func(t *testing.T) {
			hcParse(t, expr)
		})
	}
}

// TestHiddenParseInvalid checks the expressions Parse rejects. The wanted
// field is the one the error message must name; an empty one means any error.
func TestHiddenParseInvalid(t *testing.T) {
	tests := []struct {
		expr  string
		field string
	}{
		{"", ""},
		{"   ", ""},
		{"* * * *", ""},
		{"* * * * * *", ""},
		{"*", ""},
		{"60 * * * *", "minute"},
		{"* 24 * * *", "hour"},
		{"* -1 * * *", "hour"},
		{"-1 * * * *", "minute"},
		{"0 0 0 * *", "day-of-month"},
		{"0 0 32 * *", "day-of-month"},
		{"0 0 1-32 * *", "day-of-month"},
		{"0 0 1- * *", "day-of-month"},
		{"0 0 * 0 *", "month"},
		{"0 0 * 13 *", "month"},
		{"0 0 * 1-13 *", "month"},
		{"0 0 * JANUARY *", "month"},
		{"0 0 * JAN- *", "month"},
		{"0 0 * * 8", "day-of-week"},
		{"0 0 * * -1", "day-of-week"},
		{"0 0 * * 1-8", "day-of-week"},
		{"0 0 * * MONDAY", "day-of-week"},
		{"0 0 * * M", "day-of-week"},
		{"0 0 * * SUN-", "day-of-week"},
		{"0 0 * * 1-5-7", "day-of-week"},
		{"MON * * * *", "minute"},
		{"abc * * * *", "minute"},
		{"1.5 * * * *", "minute"},
		{"*1 * * * *", "minute"},
		{"1,,2 * * * *", "minute"},
		{",1 * * * *", "minute"},
		{"1, * * * *", "minute"},
		{"*/0 * * * *", "minute"},
		{"*/ * * * *", "minute"},
		{"*/-2 * * * *", "minute"},
		{"5/2 * * * *", "minute"},
		{"*/2/3 * * * *", "minute"},
		{"1-30/0 * * * *", "minute"},
		{"1-0 * * * *", "minute"},
		{"30-1 * * * *", "minute"},
		{"* * * * 1/2", "day-of-week"},
	}
	for _, tt := range tests {
		t.Run(tt.expr, func(t *testing.T) {
			hcParseError(t, tt.expr, tt.field)
		})
	}
}

// TestHiddenNextUTC checks Next on expressions in UTC.
func TestHiddenNextUTC(t *testing.T) {
	tests := []struct {
		expr string
		from string
		want string
	}{
		{"* * * * *", "2024-01-01T00:00:00Z", "2024-01-01T00:01:00Z"},
		{"* * * * *", "2024-01-01T00:00:30Z", "2024-01-01T00:01:00Z"},
		{"* * * * *", "2024-01-01T00:00:59.999999999Z", "2024-01-01T00:01:00Z"},
		{"0 * * * *", "2024-01-01T00:00:00Z", "2024-01-01T01:00:00Z"},
		{"0 * * * *", "2024-01-01T00:00:30Z", "2024-01-01T01:00:00Z"},
		{"0 * * * *", "2024-01-01T00:59:59Z", "2024-01-01T01:00:00Z"},
		{"*/15 * * * *", "2024-01-01T00:00:00Z", "2024-01-01T00:15:00Z"},
		{"*/15 * * * *", "2024-01-01T00:14:00Z", "2024-01-01T00:15:00Z"},
		{"*/15 * * * *", "2024-01-01T00:15:00Z", "2024-01-01T00:30:00Z"},
		{"*/100 * * * *", "2024-01-01T00:00:00Z", "2024-01-01T01:00:00Z"},
		{"*/100 * * * *", "2024-01-01T00:00:30Z", "2024-01-01T01:00:00Z"},
		{"1-30/5 * * * *", "2024-01-01T00:02:00Z", "2024-01-01T00:06:00Z"},
		{"1-30/5 * * * *", "2024-01-01T00:26:00Z", "2024-01-01T01:01:00Z"},
		{"0,30 * * * *", "2024-01-01T00:31:00Z", "2024-01-01T01:00:00Z"},
		{"0 9,17 * * *", "2024-01-01T10:00:00Z", "2024-01-01T17:00:00Z"},
		{"5-5 * * * *", "2024-01-01T00:04:00Z", "2024-01-01T00:05:00Z"},
		{"0 0 * * *", "2024-01-01T05:00:00Z", "2024-01-02T00:00:00Z"},
		{"30 9 * * *", "2024-01-01T10:00:00Z", "2024-01-02T09:30:00Z"},
		{"0 0 1 * *", "2024-01-15T00:00:00Z", "2024-02-01T00:00:00Z"},
		{"0 0 1-31 * *", "2024-01-01T00:00:00Z", "2024-01-02T00:00:00Z"},
		{"0 0 31 * *", "2024-04-01T00:00:00Z", "2024-05-31T00:00:00Z"},
		{"0 0 1-7 * *", "2024-01-03T05:00:00Z", "2024-01-04T00:00:00Z"},
		{"0 0 * JAN *", "2024-02-01T00:00:00Z", "2025-01-01T00:00:00Z"},
		{"0 0 * jan *", "2024-02-01T00:00:00Z", "2025-01-01T00:00:00Z"},
		{"0 0 * JAN *", "2024-01-15T00:00:00Z", "2024-01-16T00:00:00Z"},
		{"0 0 * */3 *", "2024-02-01T00:00:00Z", "2024-04-01T00:00:00Z"},
		{"0 0 * JAN,JUL *", "2024-02-01T00:00:00Z", "2024-07-01T00:00:00Z"},
		{"0 0 1 jan-mar/2 *", "2024-01-15T00:00:00Z", "2024-03-01T00:00:00Z"},
		{"0 0 * * MON-FRI", "2024-01-06T00:00:00Z", "2024-01-08T00:00:00Z"},
		{"0 0 * * 1", "2024-01-02T00:00:00Z", "2024-01-08T00:00:00Z"},
		{"0 0 * * 7", "2024-01-01T00:00:00Z", "2024-01-07T00:00:00Z"},
		{"0 0 * * 0", "2024-01-01T00:00:00Z", "2024-01-07T00:00:00Z"},
		{"0 0 * * sun", "2024-01-01T00:00:00Z", "2024-01-07T00:00:00Z"},
		{"0 0 * * 5-7", "2024-01-04T00:00:00Z", "2024-01-05T00:00:00Z"},
		{"0 0 * * */2", "2024-01-01T00:00:00Z", "2024-01-02T00:00:00Z"},
		{"0 0 13 * 5", "2024-01-01T00:00:00Z", "2024-01-05T00:00:00Z"},
		{"0 0 13 * 5", "2024-05-11T00:00:00Z", "2024-05-13T00:00:00Z"},
		{"0 0 */2 * 1", "2024-01-02T00:00:00Z", "2024-01-03T00:00:00Z"},
		{"0 0 */2 * 1", "2024-01-03T00:00:00Z", "2024-01-05T00:00:00Z"},
		{"0 0 1 * 1", "2024-01-02T00:00:00Z", "2024-01-08T00:00:00Z"},
		{"0 0 1 * 1", "2024-01-31T00:00:00Z", "2024-02-01T00:00:00Z"},
		{"0 0 29 2 *", "2023-01-01T00:00:00Z", "2024-02-29T00:00:00Z"},
		{"0 0 29 2 *", "2024-03-01T00:00:00Z", "2028-02-29T00:00:00Z"},
		{"0 0 29 2 *", "2092-03-01T00:00:00Z", "2096-02-29T00:00:00Z"},
	}
	for _, tt := range tests {
		t.Run(tt.expr+" from "+tt.from, func(t *testing.T) {
			hcCheckNext(t, tt.expr, hcTime(t, tt.from), hcTime(t, tt.want))
		})
	}
}

// TestHiddenNextShape checks the minute, the location and the strictness of
// the result of Next.
func TestHiddenNextShape(t *testing.T) {
	t.Run("a whole minute in the location of t", func(t *testing.T) {
		loc := time.FixedZone("UTC+2", 2*3600)
		from := time.Date(2024, 1, 1, 5, 0, 30, 500, loc)

		got, ok := hcParse(t, "0 0 * * *").Next(from)
		if !ok {
			t.Fatalf("Next(0 0 * * *, %v) reported no match", from)
		}
		want := time.Date(2024, 1, 2, 0, 0, 0, 0, loc)
		if !got.Equal(want) {
			t.Fatalf("Next = %v, want %v", got, want)
		}
		if got.Location() != loc {
			t.Fatalf("the result is in %v, want the location of t", got.Location())
		}
		if got.Second() != 0 || got.Nanosecond() != 0 {
			t.Fatalf("the result %v holds a second or a nanosecond, want a whole minute", got)
		}
		if !got.After(from) {
			t.Fatalf("the result %v is not after %v", got, from)
		}
	})

	t.Run("a minute equal to t is not a match", func(t *testing.T) {
		from := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)

		got, ok := hcParse(t, "0 * * * *").Next(from)
		if !ok {
			t.Fatalf("Next(0 * * * *, %v) reported no match", from)
		}
		want := time.Date(2024, 1, 1, 1, 0, 0, 0, time.UTC)
		if !got.Equal(want) {
			t.Fatalf("Next = %v, want %v", got, want)
		}
	})
}

// TestHiddenNextImpossible checks that an expression that never matches gives
// the zero time and false.
func TestHiddenNextImpossible(t *testing.T) {
	tests := []struct {
		expr string
		from string
	}{
		{"0 0 30 2 *", "2024-01-01T00:00:00Z"},
		{"0 0 30 2 *", "2024-02-29T23:59:00Z"},
		{"0 0 31 2 *", "2024-01-01T00:00:00Z"},
		{"0 0 31 4 *", "2024-01-01T00:00:00Z"},
		{"0 0 31 6 *", "2024-01-01T00:00:00Z"},
		{"0 0 29 2 *", "2096-03-01T00:00:00Z"},
	}
	for _, tt := range tests {
		t.Run(tt.expr+" from "+tt.from, func(t *testing.T) {
			got, ok := hcParse(t, tt.expr).Next(hcTime(t, tt.from))
			if ok {
				t.Fatalf("Next(%q, %v) = %v, true, want no match", tt.expr, tt.from, got)
			}
			if !got.IsZero() {
				t.Fatalf("Next(%q, %v) = %v, false, want the zero time", tt.expr, tt.from, got)
			}
		})
	}
}

// TestHiddenDST checks Next across the transitions of America/New_York.
func TestHiddenDST(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("LoadLocation: %v", err)
	}

	check := func(t *testing.T, expr string, from, want time.Time) {
		t.Helper()
		got, ok := hcParse(t, expr).Next(from)
		if !ok {
			t.Fatalf("Next(%q, %v) reported no match, want %v", expr, from, want)
		}
		if !got.Equal(want) {
			t.Fatalf("Next(%q, %v) = %v (%v), want %v", expr, from, got, got.UTC(), want)
		}
		if got.Location() != ny {
			t.Fatalf("the result is in %v, want %v", got.Location(), ny)
		}
	}

	t.Run("the clock moves forward", func(t *testing.T) {
		tests := []struct {
			expr string
			from time.Time
			want time.Time
		}{
			{"30 2 * * *", time.Date(2024, 3, 9, 12, 0, 0, 0, ny), time.Date(2024, 3, 11, 2, 30, 0, 0, ny)},
			{"30 2 * * *", time.Date(2024, 3, 10, 1, 0, 0, 0, ny), time.Date(2024, 3, 11, 2, 30, 0, 0, ny)},
			{"0 * * * *", time.Date(2024, 3, 10, 1, 30, 0, 0, ny), time.Date(2024, 3, 10, 3, 0, 0, 0, ny)},
			{"* * * * *", time.Date(2024, 3, 10, 1, 59, 0, 0, ny), time.Date(2024, 3, 10, 3, 0, 0, 0, ny)},
		}
		for _, tt := range tests {
			t.Run(tt.expr+" from "+tt.from.String(), func(t *testing.T) {
				check(t, tt.expr, tt.from, tt.want)
			})
		}
	})

	t.Run("the clock moves back", func(t *testing.T) {
		tests := []struct {
			expr string
			from time.Time
			want time.Time
		}{
			{"30 1 * * *", time.Date(2024, 11, 3, 0, 0, 0, 0, ny), time.Date(2024, 11, 3, 5, 30, 0, 0, time.UTC)},
			{"30 1 * * *", time.Date(2024, 11, 3, 5, 30, 0, 0, time.UTC).In(ny), time.Date(2024, 11, 3, 6, 30, 0, 0, time.UTC)},
			{"* * * * *", time.Date(2024, 11, 3, 5, 59, 0, 0, time.UTC).In(ny), time.Date(2024, 11, 3, 6, 0, 0, 0, time.UTC)},
		}
		for _, tt := range tests {
			t.Run(tt.expr+" from "+tt.from.String(), func(t *testing.T) {
				check(t, tt.expr, tt.from, tt.want)
			})
		}
	})
}
EOF

go test ./...
