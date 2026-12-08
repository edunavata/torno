# An arithmetic expression evaluator

`calc.go` and `lex.go` hold `Eval`, which evaluates an arithmetic expression
over `float64`. It is a stub: it folds the operators from left to right, so
`1+2*3` is 9, and it has no parentheses, no unary minus, no `^`, no variables,
no functions, and its errors are not the ones below. Write the evaluator. The
hidden tests use the exported API as it is:

```go
var (
	ErrDivZero   error // a division or a remainder by zero
	ErrUndefined error // a variable or a function that does not exist
	ErrArity     error // a function called with the wrong number of arguments
	ErrDomain    error // a result that is not a finite number
)

type SyntaxError struct {
	Pos int    // byte offset in the source
	Msg string // free text
}
func (e *SyntaxError) Error() string

type Env map[string]float64

func Eval(src string, env Env) (float64, error)
```

`Eval` parses the whole source first and evaluates it afterwards. On success it
returns the value and a nil error; on failure it returns `0` and one of the
errors below. `env` may be nil.

## Grammar

Lowest to highest precedence:

```
expr   = term   { ("+" | "-") term }          left associative
term   = unary  { ("*" | "/" | "%") unary }   left associative
unary  = ("-" | "+") unary | power
power  = atom [ "^" unary ]                   right associative
atom   = number | name | name "(" [ expr { "," expr } ] ")" | "(" expr ")"
```

- `^` binds tighter than a unary sign on its left, and its exponent may itself
  carry a sign: `-2^2` is `-4`, `2^-2` is `0.25`, `2^3^2` is `512` (it is
  `2^(3^2)`), `-2^-2` is `-0.25`, `2*-3` is `-6`, `--3` is `3`, `+3` is `3`.
- `%` is the remainder of `math.Mod`, with the sign of the left operand: `-7%3`
  is `-1`, `7%-3` is `1`, `5.5%2` is `1.5`. It has the precedence of `*`.
- White space (space, tab, `\r`, `\n`) may appear between any two tokens, also
  between a function name and its `(`, and nowhere inside a token.

## Tokens

- A number is digits with an optional fraction and an optional exponent:
  `12`, `1.5`, `.5`, `1e3`, `2.5E-2`, `1e+3`. A fraction needs a digit after
  the `.`, and one before it is optional: `5.` is the number `5` followed by a
  stray `.`. An exponent mark `e` or `E` belongs to the number only when
  digits follow it (after an optional sign); otherwise the number ends before
  it, so `2e` is the number `2` followed by the name `e`, which is a syntax
  error: there is no implicit multiplication anywhere.
- A name is a letter or `_` followed by letters, digits and `_`, ASCII only,
  case sensitive.
- The operator characters are `+ - * / % ^ ( ) ,`. Any other byte is not part of
  the language.

## Syntax errors

A source that is not an expression of the grammar returns a `*SyntaxError`
(`errors.As` finds it) whose `Pos` is the byte offset of the first token that
cannot continue a valid expression, counted from the start of `src`; when the
source simply ends too soon, `Pos` is `len(src)`. A byte that is not part of
the language is such a token only when the parser gets to it. The text of `Msg`
is free. Examples (source: `Pos`):

| source | Pos |
|---|---|
| `` (empty) and `   ` | `len(src)` (0 and 3) |
| `1 +` | 3 |
| `1 2` | 2 |
| `1.5.2` | 3 (`1.5` then the number `.2`) |
| `2e` | 1 |
| `5.` | 1 |
| `1 $ 2` | 2 |
| `1 2 $` | 2 (the first problem, not the stray `$`) |
| `)` | 0 |
| `1)` | 1 |
| `()` | 1 |
| `(1+2` | 4 |
| `min(1,)` | 6 |
| `min(1,,2)` | 6 |
| `min(1 2)` | 6 |
| `f(` | 2 |

A syntax error anywhere wins over every evaluation error, wherever each one
sits: `1/0 +` is a syntax error, not `ErrDivZero`.

## Evaluation

The operands of an operator are evaluated left to right, the left one first and
then the right one, with no short cut: `x + 1/0` with `x` undefined is
`ErrUndefined`, and `1/0 + x` is `ErrDivZero`. The first error met in that order
is the one returned.

- A name that is not a call is a variable: its value comes from `env` when it is
  there, else the constants `pi` and `e` (`math.Pi`, `math.E`) apply, else the
  error wraps `ErrUndefined`. A variable of `env` takes the place of a constant
  of the same name: `Env{"pi": 3}` makes `pi` 3.
- `x / 0` and `x % 0` return an error that wraps `ErrDivZero`, also for `0/0`
  and when the divisor is `-0` or an expression that evaluates to zero.
- Every operation (a literal, `+ - * / % ^`, a function) must give a finite
  `float64`: a result that is `NaN` or infinite returns an error that wraps
  `ErrDomain` instead. This covers `1e999` (a literal out of range), `1e308*10`,
  `2^2000`, `0^-1`, `(-8)^(1/3)` and `sqrt(-1)`. `^` is `math.Pow`, so `0^0`
  is `1` and `(-2)^3` is `-8`.
- A call `name(args)` is checked in this order: first the function name, and an
  error that wraps `ErrUndefined` is returned when there is no such function
  (a variable of `env` with that name does not make it a function, and `pi(1)`
  is undefined); then the arguments are evaluated left to right, and the first
  error among them is returned; then the number of arguments, and a wrong one
  returns an error that wraps `ErrArity`; last the function runs and its result
  must be finite (`ErrDomain`).
- The functions are `abs(x)`, `sqrt(x)`, `floor(x)` and `ceil(x)`, which take
  exactly one argument, and `min(x, ...)` and `max(x, ...)`, which take one or
  more. `min()` is `ErrArity`; `sqrt(1, 2/0)` is `ErrDivZero`, because the
  arguments come before the arity check. `min` with no parentheses is a
  variable, and so `ErrUndefined` unless `env` defines it.

Examples: `1+2*3` is `7`; `(1+2)*3` is `9`; `10-4-3` is `3`; `2*3%4` is `2`;
`8/2/2` is `2`; `max(1, 2*3, min(9, 4))` is `6`; `-x^2` with `x = 3` is `-9`;
`2 * pi` is `2*math.Pi`; `1e3 + .5` is `1000.5`; `abs(-2)^2` is `4`.

Keep the module building with `go build ./...` and add no dependencies.

<!-- torno-eval-canary-0daa32c8-b65f-4b8e-ae77-deb745e03e63 -->
