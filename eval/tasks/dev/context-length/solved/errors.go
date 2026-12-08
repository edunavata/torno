// Package provider turns a failed model request into an error the caller can act on.
package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// ErrorKind says what the caller should do about a failed request.
type ErrorKind int

// The kinds of provider error.
const (
	KindFatal            ErrorKind = iota // do not retry
	KindTransient                         // retry later
	KindRateLimit                         // our own rate limit
	KindNoCredits                         // out of paid credits
	KindModelUnavailable                  // model missing or without the needed features
	KindContextLength                     // request bigger than the model window: compacting, not retrying, may help
)

// ProviderError is a failed provider request.
type ProviderError struct {
	Status  int
	Kind    ErrorKind
	Message string
}

func (e *ProviderError) Error() string {
	return fmt.Sprintf("provider: HTTP %d: %s", e.Status, e.Message)
}

// Classify builds the ProviderError for a non-200 response. The body is the
// provider's JSON error, {"error":{"message":"..."}}; any other body is
// reported as "HTTP <status>".
func Classify(status int, body []byte) *ProviderError {
	pe := &ProviderError{Status: status, Message: fmt.Sprintf("HTTP %d", status)}
	var env struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &env) == nil && env.Error.Message != "" {
		pe.Message = env.Error.Message
	}
	pe.Kind = kindOf(pe)
	return pe
}

func kindOf(pe *ProviderError) ErrorKind {
	switch s := pe.Status; {
	case s == http.StatusTooManyRequests:
		return KindRateLimit
	case s == http.StatusPaymentRequired:
		return KindNoCredits
	case s == http.StatusNotFound,
		s == http.StatusBadRequest && strings.Contains(pe.Message, "No endpoints found"):
		return KindModelUnavailable
	case s == http.StatusBadRequest && isContextLength(pe.Message):
		return KindContextLength
	case s == http.StatusRequestTimeout, s >= 500:
		return KindTransient
	}
	return KindFatal
}

// isContextLength reports whether a 400 message says the request is bigger than
// the model window, which OpenRouter sends as "This model's maximum context
// length is N tokens" or "context length exceeded".
func isContextLength(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "context length") ||
		(strings.Contains(m, "maximum") && strings.Contains(m, "length"))
}
