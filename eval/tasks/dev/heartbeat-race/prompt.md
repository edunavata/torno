# Stop the heartbeat goroutine

`progress.go` has a `Reporter` that counts heartbeat ticks while a long task
runs. The implementation is broken in two ways:

- The heartbeat goroutine never stops. `Stop` only sets a field nothing reads,
  so the goroutine keeps running after the task is done: a goroutine leak.
- `Ticks` reads the counter while the goroutine writes it, with no
  synchronization: a data race the race detector reports.

Fix `progress.go` so that:

- The exported API stays exactly the same:

  ```go
  func New(interval time.Duration) *Reporter
  func (r *Reporter) Start(ctx context.Context)
  func (r *Reporter) Ticks() int
  func (r *Reporter) Stop()
  ```

- The heartbeat ticks every `interval`, until `Stop` is called or `ctx` is
  cancelled.
- `Stop` is safe to call more than once and returns only after the heartbeat
  goroutine has exited.
- `Ticks` is safe for concurrent use, and `go test -race ./...` is clean.
- A cancelled `ctx` stops the tick counter as well.

Keep the module building with `go build ./...` and add no dependencies.
