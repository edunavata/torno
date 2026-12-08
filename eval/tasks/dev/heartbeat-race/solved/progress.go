// Package progress reports the progress of a long task with a heartbeat.
package progress

import (
	"context"
	"sync"
	"time"
)

// Reporter counts heartbeat ticks while a task runs.
type Reporter struct {
	interval time.Duration
	mu       sync.Mutex
	ticks    int
	done     chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup
}

// New returns a Reporter that ticks every interval.
func New(interval time.Duration) *Reporter {
	return &Reporter{interval: interval, done: make(chan struct{})}
}

// Start launches the heartbeat. It ticks until Stop is called or ctx is
// cancelled.
func (r *Reporter) Start(ctx context.Context) {
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		ticker := time.NewTicker(r.interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				r.mu.Lock()
				r.ticks++
				r.mu.Unlock()
			case <-ctx.Done():
				return
			case <-r.done:
				return
			}
		}
	}()
}

// Ticks returns the number of ticks so far.
func (r *Reporter) Ticks() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ticks
}

// Stop stops the heartbeat and waits for it to exit. It is safe to call more
// than once.
func (r *Reporter) Stop() {
	r.stopOnce.Do(func() { close(r.done) })
	r.wg.Wait()
}
