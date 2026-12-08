# Tell a "conversation too long" error from an ordinary 400

`errors.go` classifies a failed model request: `Classify(status, body)` returns
a `*ProviderError` whose `Kind` tells the caller whether to retry, give up,
stop for credits, and so on.

When a conversation grows past the model's window, the provider answers with
HTTP 400 and a message like:

    This model's maximum context length is 163840 tokens. However, your
    messages resulted in 174143 tokens. Please reduce the length of the messages.

Today that is `KindFatal`, so the agent just gives up. The right reaction is to
compact the history and try again, which needs its own kind. Add
`KindContextLength` (after the existing kinds) and return it for a 400 whose
message says the request is over the model's limit. Providers phrase it in
different ways, for example `context length exceeded` or `maximum length is
32768 tokens`, in any letter case.

Everything else keeps its classification:

- a 400 about something else (`unknown field tools`) stays `KindFatal`;
- a 400 `No endpoints found ...` stays `KindModelUnavailable`;
- the same words in a 5xx response are still `KindTransient`: only a 400 means
  "too long".

Keep the other exported names as they are, use only the standard library, and
keep `go build ./...` working.
