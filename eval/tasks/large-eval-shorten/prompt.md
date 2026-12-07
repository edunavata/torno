# Cut the failure reason on a rune boundary

`cmd/torno-eval/main.go` prints one line per finished run. When a run fails,
the line carries a shortened failure reason: at most 100 runes, followed by an
ellipsis when something was cut.

Today the shortened reason keeps one rune too many: the progress line of a
failed run can carry 101 runes, and a reason that is exactly at the limit is
cut when it did not have to be.

Fix the shortening so that:

- a string that is not longer than the limit is returned unchanged;
- a string longer than the limit is cut to at most the limit in runes, the last
  of them the ellipsis `…`;
- counting is by rune, not by byte, so a name with accented letters or an emoji
  is not split.

Everything else stays as it is. Keep the module building with
`go build ./...` and add no dependencies.
