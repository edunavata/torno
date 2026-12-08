# A set of integers kept as intervals

`ivset.go` holds a `Set` of integers stored as half-open intervals. It is
half-written: `Add` does not merge intervals that touch, `Remove` cannot cut an
interval in two, `Complement` and `Parse` are empty, `Len` overflows and a few
operations share memory with their operands. Make the package behave as
described below. The hidden tests use the exported API as it is:

```go
var ErrSyntax error

type Interval struct{ Lo, Hi int } // the integers x with Lo <= x < Hi
func (iv Interval) Empty() bool    // Lo >= Hi

type Set struct{ /* opaque */ }

func New(ivs ...Interval) *Set
func (s *Set) Add(iv Interval)
func (s *Set) Remove(iv Interval)
func (s *Set) Contains(x int) bool
func (s *Set) ContainsInterval(iv Interval) bool
func (s *Set) Overlaps(iv Interval) bool
func (s *Set) Intervals() []Interval
func (s *Set) Len() int
func (s *Set) Equal(o *Set) bool
func (s *Set) Union(o *Set) *Set
func (s *Set) Intersect(o *Set) *Set
func (s *Set) Subtract(o *Set) *Set
func (s *Set) Complement(lo, hi int) *Set
func (s *Set) String() string
func Parse(text string) (*Set, error)
```

## The canonical form

An `Interval{Lo, Hi}` holds the integers `Lo <= x < Hi` and is empty when
`Lo >= Hi`; `Lo` and `Hi` are never swapped. The zero `Set` is the empty set and
is ready to use. `Set` always keeps its integers in canonical form:

- no interval is empty;
- intervals are in ascending order and do not overlap;
- intervals that touch are one interval: `[1,3)` and `[3,5)` are `[1,5)`,
  because no integer lies between them. `[1,3)` and `[4,6)` stay apart.

`Intervals()` returns the canonical intervals in ascending order, as a copy: a
caller that changes the slice does not change the set. An empty set returns a
slice of length 0. Every method that builds a new set (`New`, `Union`,
`Intersect`, `Subtract`, `Complement`, `Parse`) returns a set that shares no
memory with its operands: later calls to `Add` or `Remove` on any of them never
change another.

The bounds go from `math.MinInt` to `math.MaxInt`, and a method never overflows
or panics for any of them: `[math.MinInt, math.MaxInt)` is a valid interval
(it lacks `math.MaxInt` itself, like every half-open interval lacks its `Hi`).

## Add, Remove

- `Add(iv)` puts the integers of `iv` in the set. An empty `iv` changes
  nothing. The result is canonical: the new interval merges with every interval
  it overlaps or touches, and with nothing else.
- `Remove(iv)` takes the integers of `iv` out of the set. An empty `iv`
  changes nothing. An interval that `iv` cuts in the middle becomes two:
  removing `[3,5)` from `{[1,9)}` leaves `{[1,3) [5,9)}`; removing `[1,3)`
  from `{[1,9)}` leaves `{[3,9)}`; removing `[0,100)` leaves the empty set;
  removing `[3,4)` from `{[1,3) [4,6)}` changes nothing.

## Queries

- `Contains(x)` is true when `x` is in the set.
- `ContainsInterval(iv)` is true when every integer of `iv` is in the set. An
  empty `iv` is always contained, even by the empty set. `[2,4)` is contained
  by `{[1,5)}` and by `{[1,3) [3,5)}` too (they are one interval), but not by
  `{[1,3) [4,6)}`: 3 is missing.
- `Overlaps(iv)` is true when the set and `iv` share at least one integer. An
  empty `iv` overlaps nothing. `[3,4)` does not overlap `{[1,3)}`: the
  intervals touch but share no integer.
- `Len()` is the number of integers in the set. When that number is greater
  than `math.MaxInt` it returns `math.MaxInt`; it never wraps around. For
  example `New(Interval{math.MinInt, math.MaxInt}).Len()` is `math.MaxInt`.
- `Equal(o)` is true when both sets hold the same integers. A `nil` argument is
  never passed.

## Set algebra

`Union`, `Intersect` and `Subtract` return new sets, in canonical form, and
leave both operands as they were: `s.Subtract(o)` holds the integers of `s`
that are not in `o`. `Complement(lo, hi)` returns the integers of `[lo, hi)`
that are not in the set - the gaps of the set inside that window - and is empty
when `lo >= hi`.

Examples, with `s = {[1,4) [6,9)}`:

- `s.Complement(0, 10)` is `{[0,1) [4,6) [9,10)}`;
- `s.Complement(2, 7)` is `{[4,6)}`;
- `s.Complement(2, 3)` is the empty set;
- `s.Intersect({[3,7) [8,20)})` is `{[3,4) [6,7) [8,9)}`;
- `s.Union({[4,6)})` is `{[1,9)}`: the three intervals chain into one.

## String and Parse

`String()` writes the canonical intervals in ascending order, each as
`[lo,hi)` with decimal numbers (a minus sign for a negative one), separated by
one space: `[1,3) [5,9)`. The empty set is `{}`.

`Parse(text)` reads that text back:

- surrounding white space is ignored; the intervals are separated by one or
  more white-space characters (spaces, tabs, newlines) and none is allowed
  inside an interval, so `[1, 3)` and `[1,3)[5,9)` are errors;
- `{}` alone is the empty set;
- the intervals need not be in order, may overlap or touch, and the result is
  canonical: `Parse("[5,9) [1,3) [3,4)")` is `{[1,4) [5,9)}`;
- a bound is an optional `-` and decimal digits, nothing else (no `+`, no
  spaces, no `0x`), and it must fit in an `int`;
- `[3,3)` is valid and adds nothing; `[5,3)` (`lo > hi`) is an error;
- the empty text (or only white space) is an error, and so is any text that is
  not `{}` or a list of intervals, such as `{[1,3)}`, `1,3` or `[1,3]`;
- every error wraps `ErrSyntax`, so `errors.Is(err, ErrSyntax)` is true, and
  the returned set is `nil`.

`Parse(s.String())` is always equal to `s`.

Keep the module building with `go build ./...` and add no dependencies.

<!-- torno-eval-canary-f5cff1ad-7254-44d8-bf47-25a67154e586 -->
