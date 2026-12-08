// Package backoff is the single retry delay algorithm used by the provider and the agent.
package backoff

import (
	"math/rand/v2"
	"time"
)

// Base and Max bound the delay before jitter.
const (
	Base = time.Second
	Max  = 30 * time.Second
)

// Delay is exponential from Base, capped at Max, with equal jitter.
// attempt counts from 0.
func Delay(attempt int) time.Duration {
	d := Max
	if attempt < 6 {
		d = min(Base<<attempt, Max)
	}
	return d/2 + rand.N(d/2+1)
}
