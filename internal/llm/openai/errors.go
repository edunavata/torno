package openai

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/edunavata/torno/internal/llm"
)

// limitSourcePool marks a 429 caused by a shared upstream pool.
const limitSourcePool = "upstream_provider_shared_pool"

// errorBody is the "error" object of an API response or stream chunk.
type errorBody struct {
	Message  string          `json:"message"`
	Code     json.RawMessage `json:"code"`
	Metadata struct {
		Raw          json.RawMessage `json:"raw"`
		ProviderName string          `json:"provider_name"`
		LimitSource  string          `json:"limit_source"`
	} `json:"metadata"`
}

// classify turns a failed response (or mid-stream error) into a ProviderError.
// body is the raw JSON; hdr may be nil.
func classify(status int, hdr http.Header, body []byte, now time.Time) *llm.ProviderError {
	var e struct {
		Error *errorBody `json:"error"`
	}
	var pe *llm.ProviderError
	if json.Unmarshal(body, &e) == nil && e.Error != nil {
		pe = classifyBody(status, e.Error)
	} else {
		pe = &llm.ProviderError{Status: status, Message: strings.TrimSpace(string(body))}
		pe.Kind = kindOf(pe)
	}
	if hdr != nil {
		pe.RetryAfter = max(parseRetryAfter(hdr.Get("Retry-After")), resetAfter(hdr.Get("X-RateLimit-Reset"), now))
	}
	return pe
}

// classifyBody builds a ProviderError from a parsed error object, before Kind is set.
func classifyBody(status int, eb *errorBody) *llm.ProviderError {
	pe := &llm.ProviderError{Status: status, Message: eb.Message,
		ProviderName: eb.Metadata.ProviderName, LimitSource: eb.Metadata.LimitSource}
	if raw := eb.Metadata.Raw; len(raw) > 0 && string(raw) != "null" {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			s = string(raw)
		}
		pe.Raw = s
	}
	pe.Kind = kindOf(pe)
	return pe
}

func kindOf(pe *llm.ProviderError) llm.ErrorKind {
	switch s := pe.Status; {
	case s == http.StatusPaymentRequired:
		return llm.KindNoCredits
	case s == http.StatusTooManyRequests && pe.LimitSource == limitSourcePool:
		return llm.KindPoolSaturated
	case s == http.StatusTooManyRequests:
		return llm.KindRateLimit
	case s == http.StatusNotFound,
		s == http.StatusBadRequest && strings.Contains(pe.Message, "No endpoints found"):
		return llm.KindModelUnavailable
	case s == http.StatusBadRequest && isContextLength(pe.Message):
		return llm.KindContextLength
	case s == http.StatusRequestTimeout, s >= 500:
		return llm.KindTransient
	}
	return llm.KindFatal
}

// isContextLength reports whether a 400 message says the request is bigger than
// the model window, which OpenRouter sends as "This model's maximum context
// length is N tokens" or "context length exceeded".
func isContextLength(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "context length") ||
		(strings.Contains(m, "maximum") && strings.Contains(m, "length"))
}

// parseRetryAfter accepts delta-seconds or an HTTP date; anything else is 0.
func parseRetryAfter(v string) time.Duration {
	if s, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && s > 0 {
		return time.Duration(s) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		return max(time.Until(t), 0)
	}
	return 0
}

// resetAfter reads X-RateLimit-Reset: a Unix timestamp in milliseconds (what
// OpenRouter sends) or seconds, or else a number of seconds from now.
func resetAfter(v string, now time.Time) time.Duration {
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil || n <= 0 {
		return 0
	}
	switch {
	case n > 1e11:
		return max(time.UnixMilli(n).Sub(now), 0)
	case n > 1e9:
		return max(time.Unix(n, 0).Sub(now), 0)
	}
	return time.Duration(n) * time.Second
}
