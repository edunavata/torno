package llm

import (
	"fmt"
	"strings"
	"time"
)

// ErrorKind classifies a provider failure so the caller can pick a policy.
type ErrorKind int

// Error kinds.
const (
	KindFatal            ErrorKind = iota // repeating or switching model cannot help
	KindTransient                         // 5xx, timeouts, network: retry with backoff
	KindPoolSaturated                     // shared upstream pool is full, not our limit
	KindRateLimit                         // our own rate limit
	KindNoCredits                         // out of paid credits
	KindModelUnavailable                  // model missing or without the needed features
	KindContextLength                     // request bigger than the model window: compacting, not retrying, may help
)

// ProviderError is a failed provider request. Classification is the provider's
// job; retry and fallback decisions belong to the caller.
type ProviderError struct {
	Kind    ErrorKind
	Status  int // HTTP status; 0 for network errors
	Message string
	// Details from the error metadata, when the provider sends them.
	ProviderName string
	LimitSource  string
	Raw          string
	// RetryAfter is how long the provider says to wait (Retry-After and
	// X-RateLimit-Reset headers, whichever is longer); 0 if unknown.
	RetryAfter time.Duration
}

func (e *ProviderError) Error() string {
	var b strings.Builder
	switch {
	case e.Kind == KindNoCredits:
		b.WriteString("insufficient credits (HTTP 402)")
	case e.Status == 0:
		b.WriteString("request failed")
	default:
		fmt.Fprintf(&b, "HTTP %d", e.Status)
	}
	b.WriteString(": " + e.Message)
	if e.ProviderName != "" || e.LimitSource != "" {
		fmt.Fprintf(&b, " [provider=%s limit_source=%s]", e.ProviderName, e.LimitSource)
	}
	if e.Raw != "" {
		b.WriteString(": " + e.Raw)
	}
	return b.String()
}
