# SemVer 2.0 versions and npm-style ranges

The package `semver`, split over `version.go`, `compare.go` and `range.go`, is
a stub: `Parse` understands only `MAJOR.MINOR.PATCH`, `Compare` looks at the
three numbers only, and every range is rejected. Complete it.

The exported API keeps its shape and its names; the hidden tests use them as
they are:

```go
type Version struct {
	Major, Minor, Patch uint64
	Pre                 []string // pre-release identifiers, nil when there are none
	Build               []string // build metadata identifiers, nil when there are none
}

func Parse(s string) (Version, error)
func Compare(a, b Version) int
func (v Version) String() string

type Range struct{ /* opaque */ }

func ParseRange(expr string) (Range, error)
func (r Range) Contains(v Version) bool
```

## Versions

The grammar is the one of SemVer 2.0.0:

```
version = major "." minor "." patch [ "-" pre ] [ "+" build ]
```

- `major`, `minor` and `patch` are `0` or a sequence of digits that does not
  start with `0`. A value that does not fit in a `uint64` is an error.
- `pre` and `build` are one or more identifiers separated by `.`.
- An identifier holds one or more characters from `[0-9A-Za-z-]`; an empty
  identifier is an error.
- An identifier that is all digits (a numeric identifier) may not have a
  leading zero: `0` is fine, `01` and `00` are not. This rule applies to
  pre-release identifiers only, so build metadata identifiers may start with
  `0`.
- The pre-release may be missing, the build metadata may be missing, and the
  pre-release may be followed by the build metadata, never the other way
  round.

`Parse` accepts exactly that grammar and nothing more:

- no surrounding or embedded whitespace, no leading `v`, no leading `=`, no
  `_`;
- every one of the three numeric components is required: `1` and `1.2` are
  errors;
- nothing may follow the build metadata, and `-` and `+` may not be repeated
  (`1.2.3-` and `1.2.3+` are errors, `1.2.3-+x` is an error);
- `major`, `minor` and `patch` are not identifiers, so build metadata rules do
  not apply to them: `01.2.3` and `1.2.03` are errors.

`String()` returns the canonical form of the version: the three numbers, then
`-` and the pre-release identifiers joined with `.`, then `+` and the build
metadata identifiers joined with `.`. For a valid `s`, `Parse(s).String() == s`.

Valid: `0.0.0`, `1.2.3`, `10.20.30`, `18446744073709551615.0.0`,
`1.0.0-alpha`, `1.0.0-alpha.1`, `1.0.0-0.3.7`, `1.0.0-x.7.z.92`,
`1.0.0-alpha.beta`, `1.0.0-rc.1`, `1.0.0--`, `1.0.0-alpha-`, `1.0.0-0A`,
`1.0.0-0A.is.legal`, `1.0.0-99999999999999999999`, `1.0.0+20130313144700`,
`1.0.0+001`, `1.0.0+exp.sha.5114f85`, `1.0.0-alpha+001`,
`1.0.0-alpha.1+build.1`, `1.0.0-0+0`, `1.0.0-a-b.c-d`.

Invalid: the empty string, `1`, `1.2`, `1.2.3.4`, `01.2.3`, `1.02.3`,
`1.2.03`, `1.2.3-01`, `1.2.3-00`, `1.2.3-alpha.01`, `1.2.3-`, `1.2.3+`,
`1.2.3-alpha..1`, `1.2.3-alpha.`, `v1.2.3`, `=1.2.3`, ` 1.2.3`, `1.2.3 `,
`1.2.3-alpha `, `1.2.3-a b`, `1.2.3_1`, `1.2.3-α`, `1.2.3-alpha!`,
`1.2.3+build+more`, `1.2.3-alpha+build `, `18446744073709551616.0.0`,
`0.0.18446744073709551616`, `-1.2.3`, `+1.2.3`.

## Precedence

`Compare(a, b)` returns `-1`, `0` or `1`:

1. Compare `Major`, then `Minor`, then `Patch`, as numbers.
2. A version with a pre-release has lower precedence than the same version
   without one: `1.0.0-alpha < 1.0.0`.
3. Compare the pre-release identifiers one by one, in order:
   - two numeric identifiers compare by value;
   - a numeric identifier has lower precedence than an alphanumeric one;
   - two alphanumeric identifiers compare by ASCII byte order;
   - numeric identifiers of any length compare by value, not by length as
     text only: `1.0.0-10 > 1.0.0-9` and
     `1.0.0-18446744073709551616 > 1.0.0-18446744073709551615`.
4. When all the identifiers present in both versions are equal, the version
   with fewer identifiers has lower precedence:
   `1.0.0-alpha < 1.0.0-alpha.1`.
5. Build metadata takes no part in the comparison:
   `Compare(1.0.0+build.1, 1.0.0) == 0` and
   `Compare(1.0.0-alpha+a, 1.0.0-alpha+b) == 0`.

The SemVer chain to satisfy: `1.0.0-alpha < 1.0.0-alpha.1 < 1.0.0-alpha.beta <
1.0.0-beta < 1.0.0-beta.2 < 1.0.0-beta.11 < 1.0.0-rc.1 < 1.0.0`.

## Ranges

`ParseRange` parses a range expression:

```
range       = alternative ( "||" alternative )*
alternative = comparator ( whitespace comparator )*
comparator  = [ operator ] partial [ "-" pre ]
operator    = "=" | "<" | "<=" | ">" | ">=" | "^" | "~"
partial     = component [ "." component [ "." component ] ]
component   = digits | "x" | "X" | "*"
```

- `||` is an OR between alternatives; whitespace between comparators is an AND
  between them.
- An expression that is empty or only whitespace is `*`.
- An alternative may not be empty: `1.2.3 ||`, `|| 1.2.3` and
  `1.2.3 || || 2.0.0` are errors.
- A partial has at most three components, so `1.2.3.4` is an error. Once a
  component is `x`, the components after it are ignored: `1.x.5` is the same
  as `1.x`. A bare `x` (or `X` or `*`) means `*`.
- A numeric component of a partial obeys the rules of a version's numeric
  components: it may not start with `0` and its value must fit in a `uint64`.
  `01.2.3` and `>=18446744073709551616.0.0` are errors.
- A comparator may not carry build metadata: `1.2.3+build` is valid in `Parse`
  but an error in a range. No space is allowed between an operator and its
  version, so `>= 1.2.3` is an error.
- Hyphen ranges are not supported: `1.2.3 - 2.0.0` is an error.
- A comparator with an `x` component may not carry a pre-release:
  `~1.2-alpha` and `^1.x-alpha` are errors.

### Equality and x-ranges

A comparator with `=` or without an operator whose partial is a full version is
an exact match, pre-release included: `=1.2.3` matches `1.2.3` and nothing
else, and `1.2.3-alpha` matches `1.2.3-alpha` only.

Any other `=` (or operator-less) comparator is the range `>=LOWER <UPPER`,
where LOWER is the partial with every `x` and every missing component replaced
by `0`, and UPPER is LOWER with the last component before the first `x`
increased by `1`:

- `1.2` and `=1.2` mean `>=1.2.0 <1.3.0`;
- `1`, `1.x`, `1.*` and `1.x.5` mean `>=1.0.0 <2.0.0`;
- `1.2.x` means `>=1.2.0 <1.3.0`;
- `x.5.2` means `*`.

A version with a pre-release does not satisfy any of these, because no
comparator of the resulting set has a pre-release (see below).

### Caret

`^M.m.p`, with `x` and missing components as above and with everything after
the first `x` ignored:

- the lower bound is the partial with every `x` and missing component as `0`,
  keeping the pre-release when the partial has one;
- if `M` is `x`, the comparator is `*`;
- else if `m` is `x`, the upper bound is `(M+1).0.0`;
- else if `p` is `x`, the upper bound is `0.(m+1).0` when `M` is `0`, and
  `(M+1).0.0` otherwise;
- else the upper bound is `0.0.(p+1)` when `M` and `m` are `0`, `0.(m+1).0`
  when only `M` is `0`, and `(M+1).0.0` otherwise.

Examples: `^1.2.3` is `>=1.2.3 <2.0.0`; `^0.2.3` is `>=0.2.3 <0.3.0`;
`^0.0.3` is `>=0.0.3 <0.0.4`; `^1.2` is `>=1.2.0 <2.0.0`; `^0.0` is
`>=0.0.0 <0.1.0`; `^1` is `>=1.0.0 <2.0.0`; `^0` is `>=0.0.0 <1.0.0`; `^x`
is `*`; `^0.x` is `>=0.0.0 <1.0.0`; `^1.2.3-alpha` is `>=1.2.3-alpha <2.0.0`.

### Tilde

`~M.m.p`:

- the lower bound is the partial with every `x` and missing component as `0`,
  keeping the pre-release when the partial has one;
- if `M` is `x`, the comparator is `*`;
- else if `m` is `x` (or missing), the upper bound is `(M+1).0.0`;
- else the upper bound is `M.(m+1).0`.

Examples: `~1.2.3` is `>=1.2.3 <1.3.0`; `~1.2`, `~1.2.x` and `~1.2.3-beta`
are `>=1.2.0 <1.3.0`, `>=1.2.0 <1.3.0` and `>=1.2.3-beta <1.3.0`; `~1` is
`>=1.0.0 <2.0.0`; `~0.2.3` is `>=0.2.3 <0.3.0`; `~0.0.3` is `>=0.0.3 <0.1.0`;
`~x` is `*`.

### Comparison operators

`<`, `<=`, `>` and `>=` compare with `Compare` and need a full numeric
version: `>=1.x`, `>1.2` and `<1.*` are errors.

### Pre-releases

A version with a pre-release satisfies a range only when both hold:

1. it satisfies every comparator of one alternative, comparing with `Compare`;
2. that alternative holds at least one comparator whose version has a
   pre-release and whose `major`, `minor` and `patch` are the same as the
   version's.

An alternative made of `*` never matches a version with a pre-release:

- `*` does not match `1.2.3-alpha`;
- `>=1.2.3 <2.0.0` does not match `1.2.3-alpha`: no comparator has a
  pre-release;
- `<1.0.0` does not match `1.0.0-alpha`, even though the comparison alone
  would accept it;
- `>=1.2.3-alpha <2.0.0` matches `1.2.3`, `1.2.3-alpha` and `1.2.3-beta`, but
  not `1.2.4-alpha`: the pre-release comparator names `1.2.3`, not `1.2.4`;
- `^1.2.3-alpha` matches `1.2.3-beta` and not `1.3.0-beta`;
- `>=1.2.3 <2.0.0 || >=3.0.0` matches `3.0.0` and not `3.0.0-alpha`, while
  `>=1.2.3 <2.0.0 || >=3.0.0-beta` matches `3.0.0-beta`;
- `1.2.3-alpha || 1.2.4-beta` matches both of them and not `1.2.3-beta`.

Keep the module building with `go build ./...` and add no dependencies.
