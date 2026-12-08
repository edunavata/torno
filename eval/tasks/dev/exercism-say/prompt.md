# Instructions

Given a number, your task is to express it in English words exactly as your friend should say it out loud.
Yaʻqūb expects to use numbers from 0 up to 999,999,999,999.

Examples:

- 0 → zero
- 1 → one
- 12 → twelve
- 123 → one hundred twenty-three
- 1,234 → one thousand two hundred thirty-four

## API

Implement it in `say.go` in package `say`. The tests call exactly this API:

```go
func Say(n int64) (string, bool)
```

`Say` returns the number in words and `true`, or `"", false` when the number is
outside the range `0` to `999999999999`.
