# Only cache the models that support it

`request.go` builds the JSON body of a chat completion request:

```go
func Build(model string, msgs []Message) ([]byte, error)
```

`Build` currently adds a `cache_control` marker to every message of every
model. Only one provider supports prompt caching, and its model ids start with
`anthropic/`; every other model must be sent exactly as before, without the
marker.

Fix `Build` so that:

- The body is an object with exactly the keys `model` and then `messages`,
  where `messages` is an array in the same order as `msgs`. This is what
  `encoding/json` gives for `payload` today; keep it.
- Every message is encoded as an object with the keys `role` then `content`.
- `messages` is `[]` (never `null`) when `msgs` is empty.
- For a model whose id starts with `anthropic/`, each message whose role is
  `system` also gets the key `cache_control` with the value
  `{"type":"ephemeral"}`, placed after `content`. No other message of that
  model gets it.
- For every other model id no message gets `cache_control` at all — not
  `null`, not an empty object — and the rest of the encoding (key order,
  spacing, the empty `messages` array) stays exactly as it is today.

The exported API (`Message`, `Build`) and the JSON key order above must not
change. Keep the module building with `go build ./...` and add no
dependencies.
