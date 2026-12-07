# A stalled model API hangs the program forever

`stream.go` opens a streaming (server-sent events) response from a model API
and hands the `data:` lines to the caller one by one with `Stream.Next`. The
client has no overall timeout on purpose: a long answer can take minutes.

The problem: when the provider stalls, nothing ever gives up. Two cases:

- The server accepts the connection but never sends the response headers:
  `Client.Stream` blocks forever.
- The server sends some data and then goes silent without closing the
  connection: `Stream.Next` blocks forever.

Make both fail, as retryable errors, using the two fields that `Client`
already has but nothing reads yet:

- `HeaderTimeout` (zero means 60 seconds): if the headers do not arrive in
  time, `Stream` returns a `*Error` with `Retryable` true.
- `IdleTimeout` (zero means 90 seconds): if no data arrives for that long
  while a stream is open, the blocked `Next` returns a `*Error` with
  `Retryable` true and a message that contains the word `idle`. Every read that
  returns data restarts the wait: a stream that keeps sending, however long it
  lasts in total, must never be cut.

Two things must stay as they are:

- If the caller's context is cancelled, `Stream` and `Next` report that
  cancellation (an error for which `errors.Is(err, context.Canceled)` is true,
  not a `*Error`, and not "idle").
- No goroutine is left running once the stream is closed and the server is gone.

Keep the exported API as it is, use only the standard library, and keep
`go build ./...` working.
