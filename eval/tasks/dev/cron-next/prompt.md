# Five-field cron expressions

`cron.go` and `field.go` hold a package `cron` whose `Parse` understands only
`* * * * *` and whose `Next` returns the next minute. Complete it: parse the
whole five-field syntax and compute the next matching minute.

The exported API keeps its shape and its names; the hidden tests use them as
they are:

```go
type Schedule struct{ /* opaque */ }

func Parse(expr string) (Schedule, error)
func (s Schedule) Next(t time.Time) (time.Time, bool)
```

## The five fields

`Parse` takes an expression of five fields separated by spaces or tabs:

```
minute hour day-of-month month day-of-week
```

- minute: 0-59
- hour: 0-23
- day of month: 1-31
- month: 1-12, or the names `JAN` `FEB` `MAR` `APR` `MAY` `JUN` `JUL` `AUG`
  `SEP` `OCT` `NOV` `DEC`
- day of week: 0-7, or the names `SUN` `MON` `TUE` `WED` `THU` `FRI` `SAT`

Leading and trailing whitespace is ignored, and the fields may be separated by
more than one space or tab, so `" 0  0 * * * "` is valid. Any other number of
fields is an error.

Names are the three-letter abbreviations only and are case-insensitive: `mon`,
`Mon` and `MON` are Monday, while `MONDAY` and `M` are errors.

In the day-of-week field 0 and 7 are both Sunday.

## The syntax of a field

A field is a comma-separated list of one or more items. An item is:

- `*`, every value of the field;
- a value, such as `5` or `MON`;
- a range `low-high`, both ends included, such as `1-5` or `MON-FRI`. Both ends
  are values of the field, numbers or names, and a range whose first value is
  greater than its second one is an error. `5-5` is valid;
- any of the three above followed by `/step`, such as `*/15` or `1-30/5`. A
  step is a decimal number of one or more digits and must be at least 1; a step
  may follow only `*` or a range, so `5/2` is an error.

`*/step` is the whole range of the field, from its smallest to its largest
value, with that step: `*/15` in the minute field is 0, 15, 30, 45, and `*/2`
in the day-of-week field is 0, 2, 4, 6. A range with a step is the values
`low, low+step, ...` up to `high` included: `1-30/5` in the minute field is 1,
6, 11, 16, 21, 26. A step larger than the range is allowed and selects only the
first value, so `*/100` in the minute field matches minute 0 only.

A value outside the range of its field, an empty item (`1,,2`, `,1`, `1,`), a
missing end (`1-`, `-5`), an unknown name and a step that is not a positive
decimal number (`*/0`, `*/`, `*/-2`) are all errors. Leading zeros are allowed:
`05` is 5.

## Errors

`Parse` returns an error for an invalid expression. The message of an error
about the content of a field names that field, exactly one of `minute`, `hour`,
`day-of-month`, `month`, `day-of-week`; the rest of the message is free. An
expression with the wrong number of fields is an error too; its message is
free.

## Next

`Next` returns the first minute that matches the schedule and is strictly after
`t`, expressed in the location of `t`. Only whole minutes match, so the result
has a zero second and a zero nanosecond and is in the same location as `t`.

- A matching minute equal to `t` is not a match: `Next` returns the next one.
  `t` may hold seconds and nanoseconds.
- When no minute of the five years that follow `t` matches, `Next` returns the
  zero time and false.

## Days: the day-of-month and the day-of-week fields

A field is restricted when it is not exactly `*`, so `*/2` and `1-5` are
restricted and `*` is not.

- When both fields are restricted, a minute matches when either of them
  matches: `0 0 13 * 5` runs on every 13th of the month and on every Friday.
- When only one of them is restricted, that one decides: `0 0 1 * *` runs on
  the first of the month and `0 0 * * 1` on every Monday.
- When neither is restricted, every day matches.

From 2024-05-11 00:00, `0 0 13 * 5` gives 2024-05-13 00:00, a Monday, because
the next Friday is the 17th. From 2024-01-02 00:00, `0 0 */2 * 1` gives
2024-01-03 00:00: the day-of-month field is restricted and the 3rd is one of
its days, even though it is not a Monday.

## Daylight saving time

`Next` works on real instants, in the location of `t`:

- A local time that does not exist because the clock moved forward is skipped.
  In `America/New_York`, `30 2 * * *` gives 2024-03-11 02:30 after 2024-03-09
  12:00, because 2024-03-10 02:30 never happens, and `* * * * *` gives
  2024-03-10 03:00 after 2024-03-10 01:59.
- A local time that happens twice because the clock moved back is matched at
  both of its instants, in the order in which they occur: the earlier one is
  returned first. In `America/New_York`, `30 1 * * *` gives the instant
  2024-11-03 05:30 UTC, the first 01:30, after 2024-11-03 00:00, and the
  instant 2024-11-03 06:30 UTC, the second 01:30, after 2024-11-03 05:30 UTC.

## Impossible expressions

Some valid expressions never match a minute, such as `0 0 30 2 *`: February has
no 30th. `Next` returns the zero time and false for them, after searching the
five years that follow `t`.

Keep the module building with `go build ./...` and add no dependencies.
