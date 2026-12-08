#!/usr/bin/env bash
# Hidden checks for the heartbeat-race scenario.
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > progress_hidden_test.go <<'EOF'
package progress

import (
	"context"
	"runtime"
	"sync"
	"testing"
	"time"
)

func TestHiddenStopStopsTicking(t *testing.T) {
	r := New(time.Millisecond)
	r.Start(context.Background())
	defer r.Stop()

	time.Sleep(20 * time.Millisecond)
	r.Stop()
	base := r.Ticks()
	time.Sleep(20 * time.Millisecond)
	if got := r.Ticks(); got != base {
		t.Fatalf("heartbeat kept ticking after Stop: %d -> %d", base, got)
	}
}

func TestHiddenTicksIsSafeForConcurrentReaders(t *testing.T) {
	r := New(time.Millisecond)
	r.Start(context.Background())
	defer r.Stop()

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				_ = r.Ticks()
			}
		}()
	}
	wg.Wait()
}

func TestHiddenStopLeavesNoGoroutine(t *testing.T) {
	runtime.GC()
	time.Sleep(10 * time.Millisecond)
	before := runtime.NumGoroutine()

	r := New(time.Millisecond)
	r.Start(context.Background())
	time.Sleep(20 * time.Millisecond)
	r.Stop()

	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > before {
		t.Fatalf("goroutines before=%d after=%d: the heartbeat leaked", before, n)
	}
}

func TestHiddenContextCancelStopsTicking(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	r := New(time.Millisecond)
	r.Start(ctx)
	defer r.Stop()

	time.Sleep(10 * time.Millisecond)
	cancel()
	time.Sleep(20 * time.Millisecond)

	base := r.Ticks()
	time.Sleep(20 * time.Millisecond)
	if got := r.Ticks(); got != base {
		t.Fatalf("heartbeat kept ticking after cancel: %d -> %d", base, got)
	}
}
EOF

go test -race ./...
