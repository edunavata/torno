# Dedupe a slice without touching the input

`dedupe.go` has two helpers that must return a new slice with repeated values
removed:

```go
func Strings(in []string) []string
func Ints(in []int) []int
```

Rules:

- The first occurrence of a value is kept and the original order is preserved:
  `Strings([]string{"b", "a", "b", "c", "a"})` is `["b", "a", "c"]` and
  `Ints([]int{3, 1, 3, 2})` is `[3, 1, 2]`.
- The result is a new slice, it does not share its backing array with `in`.
- `in` is never modified: after the call its length and its elements are
  exactly what they were before.
- An empty or nil input gives an empty result.
- Both helpers keep working when every element is the same, and when there are
  no duplicates at all.

Keep the module building with `go build ./...` and add no dependencies.
