package openai

import (
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/edunavata/torno/internal/llm"
)

func TestClassify(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name         string
		status       int
		fixture      string // "" means a non-JSON body
		header       http.Header
		wantKind     llm.ErrorKind
		wantProvider string
		wantLimit    string
		wantAfter    time.Duration
	}{
		{"429 shared pool keeps metadata", 429, "error_429_pool.json", nil, llm.KindPoolSaturated, "Google AI Studio", "upstream_provider_shared_pool", 0},
		{"429 own limit", 429, "error_429_own.json", nil, llm.KindRateLimit, "", "", 0},
		{"429 Retry-After", 429, "error_429_own.json", http.Header{"Retry-After": {"7"}}, llm.KindRateLimit, "", "", 7 * time.Second},
		{"429 reset in ms epoch", 429, "error_429_own.json",
			http.Header{"X-Ratelimit-Reset": {strconv.FormatInt(now.Add(3*time.Hour).UnixMilli(), 10)}}, llm.KindRateLimit, "", "", 3 * time.Hour},
		{"429 reset in s epoch", 429, "error_429_own.json",
			http.Header{"X-Ratelimit-Reset": {strconv.FormatInt(now.Add(90*time.Second).Unix(), 10)}}, llm.KindRateLimit, "", "", 90 * time.Second},
		{"429 longest header wins", 429, "error_429_own.json",
			http.Header{"Retry-After": {"5"}, "X-Ratelimit-Reset": {"30"}}, llm.KindRateLimit, "", "", 30 * time.Second},
		{"429 reset in the past", 429, "error_429_own.json",
			http.Header{"X-Ratelimit-Reset": {strconv.FormatInt(now.Add(-time.Hour).UnixMilli(), 10)}}, llm.KindRateLimit, "", "", 0},
		{"402", 402, "error_402.json", nil, llm.KindNoCredits, "", "", 0},
		{"404", 404, "error_404_no_endpoints.json", nil, llm.KindModelUnavailable, "", "", 0},
		{"400 no endpoints", 400, "error_404_no_endpoints.json", nil, llm.KindModelUnavailable, "", "", 0},
		{"400 context length", 400, "error_400_context_length.json", nil, llm.KindContextLength, "", "", 0},
		{"400 other", 400, "error_402.json", nil, llm.KindFatal, "", "", 0},
		{"502", 502, "error_502.json", nil, llm.KindTransient, "DeepInfra", "", 0},
		{"500 non-JSON body", 500, "", nil, llm.KindTransient, "", "", 0},
		{"401", 401, "error_402.json", nil, llm.KindFatal, "", "", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := []byte("<html>oops</html>")
			if tt.fixture != "" {
				var err error
				if body, err = os.ReadFile("testdata/" + tt.fixture); err != nil {
					t.Fatal(err)
				}
			}
			pe := classify(tt.status, tt.header, body, now)
			if pe.Kind != tt.wantKind || pe.ProviderName != tt.wantProvider || pe.LimitSource != tt.wantLimit || pe.RetryAfter != tt.wantAfter {
				t.Fatalf("got %+v, want kind %v provider %q limit %q after %v", pe, tt.wantKind, tt.wantProvider, tt.wantLimit, tt.wantAfter)
			}
		})
	}
}

// A 400 that names the maximum or context length is KindContextLength: retrying
// the same request cannot help, compacting it may. Any other status keeps its
// own classification.
func TestContextLengthClassified(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		message string
		want    llm.ErrorKind
	}{
		{"openrouter maximum context length", 400, "This model's maximum context length is 163840 tokens. However, your messages resulted in 174143 tokens. Please reduce the length of the messages.", llm.KindContextLength},
		{"maximum length", 400, "This model's maximum length is 32768 tokens.", llm.KindContextLength},
		{"context length exceeded", 400, "Input validation error: context length exceeded", llm.KindContextLength},
		{"mixed case", 400, "Maximum Context Length exceeded", llm.KindContextLength},
		{"unrelated 400 stays fatal", 400, "Invalid request: unknown field tools", llm.KindFatal},
		{"no endpoints still unavailable", 400, "No endpoints found that support tool use", llm.KindModelUnavailable},
		{"context length on a 500 is transient", 500, "maximum context length is 163840 tokens", llm.KindTransient},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := []byte(`{"error":{"message":` + strconv.Quote(tt.message) + `}}`)
			pe := classify(tt.status, nil, body, time.Now())
			if pe.Kind != tt.want {
				t.Fatalf("kind = %v, want %v (%v)", pe.Kind, tt.want, pe)
			}
		})
	}
}

// The final error must carry the metadata, not just "Provider returned error".
func TestProviderErrorText(t *testing.T) {
	body, err := os.ReadFile("testdata/error_429_pool.json")
	if err != nil {
		t.Fatal(err)
	}
	got := classify(429, nil, body, time.Now()).Error()
	for _, want := range []string{"Provider returned error", "Google AI Studio", "upstream_provider_shared_pool", "temporarily rate-limited upstream"} {
		if !strings.Contains(got, want) {
			t.Errorf("error %q lacks %q", got, want)
		}
	}
}
