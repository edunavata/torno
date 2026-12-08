// Package progress reports the progress of a long task with a heartbeat.
package progress

import (
	"context"
	"time"
)

// Reporter counts heartbeat ticks while a task runs.
type Reporter struct {
	interval time.Duration
	ticks    int
	stopped  bool
}

// New returns a Reporter that ticks every interval.
func New(interval time.Duration) *Reporter {
	return &Reporter{interval: interval}
}

// Start launches the heartbeat. It ticks until Stop is called or ctx is
// cancelled.
func (r *Reporter) Start(ctx context.Context) {
	go func() {
		for {
			select {
			case <-time.After(r.interval):
				r.ticks++
			case <-ctx.Done():
				return
			}
		}
	}()
}

// Ticks returns the number of ticks so far.
func (r *Reporter) Ticks() int {
	return r.ticks
}

// Stop stops the heartbeat.
func (r *Reporter) Stop() {
	r.stopped = true
}
