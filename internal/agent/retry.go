package agent

import (
	"errors"
	"fmt"
	"time"

	"github.com/edunavata/torno/internal/llm"
)

// Retry policy knobs.
const (
	poolRetryWait = 2 * time.Second  // the one short retry on a saturated shared pool
	longLimit     = 60 * time.Second // a rate limit that resets later than this is fatal
)

// MaxFallbackCompletionPrice is the ceiling for a fallback model, in dollars per
// completion token ($0.50 per 1M tokens, the unit of catalog.Model.CompletionPrice).
const MaxFallbackCompletionPrice = 0.50e-6

type action int

const (
	actFail action = iota
	actRetry
	actFallback
	actCompact // compact the history once, then send the same call again
)

type decision struct {
	action action
	wait   time.Duration // actRetry
	err    error         // actFail: the error to report
}

// decide is the single owner of retry and fallback policy. attempt counts the
// failed attempts so far on the current model, starting at 0.
func (a *Agent) decide(err error, attempt int) decision {
	var pe *llm.ProviderError
	if !errors.As(err, &pe) {
		var se *llm.StreamError
		if !errors.As(err, &se) || !se.Retryable {
			return decision{action: actFail, err: err}
		}
		pe = &llm.ProviderError{Kind: llm.KindTransient} // stream broke mid-response
	}
	next, ok := a.nextModel()
	fallback := decision{action: actFallback}
	if !ok {
		fallback = decision{action: actFail, err: fmt.Errorf("model %s: %w", a.model().ID, err)}
	}
	switch pe.Kind {
	case llm.KindTransient:
		if attempt < a.cfg.MaxRetries {
			return decision{action: actRetry, wait: a.backoff(attempt)}
		}
		return fallback
	case llm.KindPoolSaturated:
		if attempt < 1 {
			return decision{action: actRetry, wait: a.poolWait}
		}
		return fallback
	case llm.KindRateLimit:
		if pe.RetryAfter > longLimit {
			if ok {
				return fallback
			}
			return decision{action: actFail, err: fmt.Errorf("rate limit resets in %s: %w", pe.RetryAfter.Round(time.Second), err)}
		}
		if attempt < a.cfg.MaxRetries {
			return decision{action: actRetry, wait: max(a.backoff(attempt), pe.RetryAfter)}
		}
		return fallback
	case llm.KindNoCredits:
		if ok && next.Info.Free { // only a free model can work without credits
			return fallback
		}
	case llm.KindModelUnavailable:
		return fallback
	case llm.KindContextLength:
		// The request is bigger than the window, not the model broken: compact
		// once and send the same call again. call sets overflowed when it acts
		// on this, so a second rejection of the same Run is fatal.
		if !a.overflowed {
			return decision{action: actCompact, err: err}
		}
	}
	return decision{action: actFail, err: err}
}

// nextModel returns the next model of the chain, if switching to it is allowed:
// from a free model to a paid one only with AllowPaidFallback and under the price ceiling.
func (a *Agent) nextModel() (ModelRef, bool) {
	if a.cur+1 >= len(a.chain) {
		return ModelRef{}, false
	}
	next := a.chain[a.cur+1]
	if a.model().Info.Free && !next.Info.Free &&
		!(a.cfg.AllowPaidFallback && next.Info.CompletionPrice <= MaxFallbackCompletionPrice) {
		return ModelRef{}, false
	}
	return next, true
}
