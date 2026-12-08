# A dependency resolver with exact cycle reports

`deps.go` holds a `Graph` of named items and a `Plan` that walks the
dependencies depth first. It is a first draft: the order depends on how the
items were added, a cycle is not reported, an unknown name is not an error,
optional dependencies are dropped and `Levels` is empty. Make the package
behave as described below. The hidden tests use the exported API as it is:

```go
var (
	ErrCycle   error
	ErrMissing error
)

type CycleError struct{ Path []string }
func (e *CycleError) Error() string
func (e *CycleError) Unwrap() error // ErrCycle

type MissingError struct{ Name, Required string }
func (e *MissingError) Error() string
func (e *MissingError) Unwrap() error // ErrMissing

type Graph struct{ /* opaque */ }

func New() *Graph
func (g *Graph) Add(name string, requires ...string)
func (g *Graph) Want(name string, wants ...string)
func (g *Graph) Plan(targets ...string) ([]string, error)
func (g *Graph) Levels(targets ...string) ([][]string, error)
```

Names are compared as plain strings, byte by byte (`"B" < "a"`, `"a" < "a1"`).

## Building the graph

- `Add(name, requires...)` defines `name` and says it requires every name of
  `requires`. It may be called again for the same name: the requirements add
  up, and a name given twice counts once. `Add("a")` defines `a` with nothing
  required. The order of the calls and of the arguments never changes any
  result.
- A name that is only ever mentioned as a requirement is **not** defined: it is
  missing until an `Add` defines it.
- `Want(name, wants...)` records optional dependencies: `name` would like each
  of `wants` to be installed before it, if they are going to be installed
  anyway. `Want` does not define `name` or any of `wants`.

## Plan

`Plan(targets...)` returns the names to install so that the targets are
installed: every target and, recursively, everything each of them requires
(the hard dependencies, the ones of `Add`). Optional dependencies never add a
name to the plan. Duplicate targets count once; no targets give an empty plan
(`len` 0) and a nil error. A plan lists each name once.

### Order

The order is not a depth-first order. It is built step by step: at each step,
among the names of the plan not yet listed whose dependencies are all listed,
the **smallest name** comes next. A dependency here is a hard one or an optional
one that is honoured (below). Example: `a` requires `d`, `b` requires nothing,
`c` requires nothing, `d` requires nothing; `Plan("a", "b", "c")` is
`b, c, d, a` and not `d, a, b, c`.

### Optional dependencies

An optional dependency `a wants b` takes part only when both `a` and `b` are in
the plan (by the rules above) and `a != b`. Then it orders them like a
requirement, unless honouring it would create a cycle. Optional dependencies
are looked at in ascending order of `(a, b)`, comparing `a` first and `b` after,
and each one is kept only when `b` cannot already reach `a` through the hard
dependencies and the optional ones kept so far; otherwise it is dropped,
silently. So `a wants b` together with `b requires a` is dropped (`b` needs `a`
first), and `a wants b` together with `b wants a` keeps the first one only:
`a` goes after `b`, and `b wants a` is dropped.

### Errors

Checks come in this order, over the names the plan reaches only:

1. A target that is not defined returns a `*MissingError` with `Name` `""` and
   `Required` the target; a defined name that requires an undefined one returns
   a `*MissingError` with `Name` the item and `Required` the undefined name.
   When several are missing, the one with the smallest `Name`, and then the
   smallest `Required`, is returned (`Name` `""` first). `errors.Is(err,
   ErrMissing)` is true and so is `errors.As` for `*MissingError`. A missing
   requirement of a name that the plan does not reach is not an error.
2. A cycle of hard dependencies among the names of the plan returns a
   `*CycleError`, with `errors.Is(err, ErrCycle)` true. A cycle among names the
   plan does not reach is not an error, and neither is one made only of
   optional dependencies (they are dropped).

   `Path` lists the cycle as `[n0, n1, ..., n0]`: it starts and ends with the
   same name, and each name requires the next. It is chosen so that the
   report never depends on the order of the calls: `n0` is the smallest name of
   the plan that lies on any cycle; the cycle is the shortest one that goes
   through `n0`, and among the shortest ones the smallest when the lists of
   names are compared element by element. A name that requires itself is the
   cycle `[a, a]`. Examples: `a -> b -> c -> a` is `[a b c a]`; with `x`
   requiring `b` and `b -> c -> b`, the path is `[b c b]`, not one that starts
   at `x`; with `a -> b -> a` and `a -> c -> d -> a` it is `[a b a]`; with
   `a -> c -> a` and `a -> b -> a` it is `[a b a]`.

On an error the plan is `nil`.

## Levels

`Levels(targets...)` is the same plan grouped in steps, with the same errors
and the same dependencies (hard ones and honoured optional ones). A name is in
step 0 when it has no dependency; otherwise it is one step after the latest
step of its dependencies. Every step is sorted ascending. For the example
above `Levels("a", "b", "c")` is `[[b c d] [a]]`. No targets give `nil` and a
nil error.

## Concurrency

A `Graph` is used by one goroutine at a time. `Plan` and `Levels` do not change
the graph: calling them again, or after a further `Add` or `Want`, gives the
answer for the graph as it is at that moment.

Keep the module building with `go build ./...` and add no dependencies.

<!-- torno-eval-canary-a072ba68-5236-4776-a9d7-76197e5615b5 -->
