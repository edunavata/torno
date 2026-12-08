# Implement Clamp and ClampFloat

The package documents two helpers but does not implement them yet:

```go
// Clamp returns v limited to the inclusive range [lo, hi].
func Clamp(v, lo, hi int) int

// ClampFloat is Clamp for float64 values.
func ClampFloat(v, lo, hi float64) float64
```

Implement both in `clamp.go`, keeping the package name and the signature above.

Behavior:

- `v` inside the inclusive range `[lo, hi]` is returned unchanged.
- `v` below the range returns `lo`; `v` above the range returns `hi`.
- If `lo > hi` the bounds are swapped first, so the effective range is
  `[hi, lo]`: `Clamp(5, 10, 0)` is `5`, `Clamp(-1, 10, 0)` is `0` and
  `Clamp(11, 10, 0)` is `10`.
- `lo == hi` is allowed and the result is that value.
- `ClampFloat` behaves the same for finite float64 values.
- Both functions are pure: they print nothing, panic never and do not touch
  anything outside their arguments.

Keep the module building with `go build ./...` and add no dependencies.
