#!/usr/bin/env bash
# Hidden checks for the context-length scenario (from the test of torno T41).
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > errors_hidden_test.go <<'EOF'
package provider

import (
	"strconv"
	"testing"
)

func TestHiddenContextLengthClassified(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		message string
		want    ErrorKind
	}{
		{"openrouter maximum context length", 400, "This model's maximum context length is 163840 tokens. However, your messages resulted in 174143 tokens. Please reduce the length of the messages.", KindContextLength},
		{"maximum length", 400, "This model's maximum length is 32768 tokens.", KindContextLength},
		{"context length exceeded", 400, "Input validation error: context length exceeded", KindContextLength},
		{"mixed case", 400, "Maximum Context Length exceeded", KindContextLength},
		{"unrelated 400 stays fatal", 400, "Invalid request: unknown field tools", KindFatal},
		{"no endpoints still unavailable", 400, "No endpoints found that support tool use", KindModelUnavailable},
		{"context length on a 500 is transient", 500, "maximum context length is 163840 tokens", KindTransient},
		{"context length on a 429 is a rate limit", 429, "maximum context length is 163840 tokens", KindRateLimit},
		{"context length on a 404 is unavailable", 404, "maximum context length is 163840 tokens", KindModelUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := []byte(`{"error":{"message":` + strconv.Quote(tt.message) + `}}`)
			pe := Classify(tt.status, body)
			if pe.Kind != tt.want {
				t.Fatalf("kind = %v, want %v (%v)", pe.Kind, tt.want, pe)
			}
		})
	}
}

func TestHiddenKindContextLengthIsNewKind(t *testing.T) {
	for _, k := range []ErrorKind{KindFatal, KindTransient, KindRateLimit, KindNoCredits, KindModelUnavailable} {
		if k == KindContextLength {
			t.Fatalf("KindContextLength equals the existing kind %d", k)
		}
	}
}

func TestHiddenOtherStatusesUnchanged(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   ErrorKind
	}{
		{"429", 429, `{"error":{"message":"slow down"}}`, KindRateLimit},
		{"402", 402, `{"error":{"message":"insufficient credits"}}`, KindNoCredits},
		{"404", 404, `{"error":{"message":"No endpoints found"}}`, KindModelUnavailable},
		{"408", 408, ``, KindTransient},
		{"502", 502, `{"error":{"message":"upstream"}}`, KindTransient},
		{"401", 401, `{"error":{"message":"bad key"}}`, KindFatal},
		{"400 empty body", 400, ``, KindFatal},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Classify(tt.status, []byte(tt.body)).Kind; got != tt.want {
				t.Fatalf("kind = %v, want %v", got, tt.want)
			}
		})
	}
}
EOF

go test -race ./...
