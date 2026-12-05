# Fix the paging helper

`paging.go` implements `Page`, a helper that returns one page of a slice:

```go
func Page(items []int, page, size int) []int
```

The current implementation returns the wrong items: its boundaries are off by
one. Fix it in place, without changing the signature.

Rules:

- `page` is 1-based: `page == 1` is the first page, `page == 2` the second.
- `size` is the number of items per page; a `size` below 1 gives an empty
  result.
- The result holds the items of that page in the original order. The last page
  may be shorter than `size`.
- The result is empty (length 0) when `page < 1`, when `size < 1`, or when the
  requested page starts after the last item (`page == 4` with 7 items and
  `size == 3`).
- `Page` never modifies `items` and never panics, whatever the arguments.

Keep the module building with `go build ./...` and add no dependencies.
