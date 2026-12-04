// Package openai is an llm.Provider for OpenAI-compatible Chat Completions APIs
// (OpenRouter first). It is the only package that speaks HTTP with the model.
package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/edunavata/torno/internal/llm"
)

const (
	backoffBase = time.Second
	backoffMax  = 30 * time.Second
)

// APIError is a non-2xx HTTP response.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	if e.Status == http.StatusPaymentRequired {
		return fmt.Sprintf("insufficient credits (HTTP 402): %s", e.Message)
	}
	return fmt.Sprintf("HTTP %d: %s", e.Status, e.Message)
}

// Client implements llm.Provider.
type Client struct {
	baseURL    string
	apiKey     string
	maxRetries int
	http       *http.Client
	sleep      func(ctx context.Context, d time.Duration) error // replaced in tests
}

var _ llm.Provider = (*Client)(nil)

// New returns a Client. maxRetries is the number of retries after the first
// attempt; it applies only before the first response byte.
func New(baseURL, apiKey string, maxRetries int) *Client {
	return &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		apiKey:     apiKey,
		maxRetries: max(maxRetries, 0),
		http:       &http.Client{}, // no overall timeout: streams are long-lived
		sleep:      sleep,
	}
}

// Stream sends req and returns the response stream. It retries 408, 429, 5xx and
// network errors with exponential backoff and jitter, honoring Retry-After.
// 400, 401, 402 and 403 are never retried.
func (c *Client) Stream(ctx context.Context, req llm.Request) (llm.Stream, error) {
	body, err := buildRequest(req)
	if err != nil {
		return nil, err
	}
	for attempt := 0; ; attempt++ {
		resp, err := c.post(ctx, body)
		var retryAfter time.Duration
		switch {
		case err != nil:
			if ctx.Err() != nil {
				return nil, fmt.Errorf("request: %w", ctx.Err())
			}
			err = fmt.Errorf("request: %w", err)
		case resp.StatusCode == http.StatusOK:
			return newStream(ctx, resp.Body), nil
		default:
			retryAfter = parseRetryAfter(resp.Header.Get("Retry-After"))
			err = readAPIError(resp)
			if !retryableStatus(err.(*APIError).Status) {
				return nil, err
			}
		}
		if attempt >= c.maxRetries {
			return nil, fmt.Errorf("giving up after %d attempts: %w", attempt+1, err)
		}
		wait := max(backoff(attempt), retryAfter)
		slog.Warn("llm request failed, retrying", "attempt", attempt+1, "wait", wait, "err", err)
		if req.OnRetry != nil {
			req.OnRetry(attempt+1, wait, err)
		}
		if serr := c.sleep(ctx, wait); serr != nil {
			return nil, fmt.Errorf("waiting to retry: %w", serr)
		}
	}
}

func (c *Client) post(ctx context.Context, body []byte) (*http.Response, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	r.Header.Set("Authorization", "Bearer "+c.apiKey)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "text/event-stream")
	return c.http.Do(r)
}

func retryableStatus(s int) bool {
	return s == http.StatusRequestTimeout || s == http.StatusTooManyRequests || s >= 500
}

// neverRetry reports codes that cannot succeed by repeating the request.
func neverRetry(code int) bool {
	return code == 400 || code == 401 || code == 402 || code == 403
}

// backoff is exponential from backoffBase, capped at backoffMax, with equal jitter.
func backoff(attempt int) time.Duration {
	d := backoffMax
	if attempt < 6 {
		d = min(backoffBase<<attempt, backoffMax)
	}
	return d/2 + rand.N(d/2+1)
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

func readAPIError(resp *http.Response) error {
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	msg := strings.TrimSpace(string(b))
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(b, &e) == nil && e.Error.Message != "" {
		msg = e.Error.Message
	}
	return &APIError{Status: resp.StatusCode, Message: msg}
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return errors.Join(ctx.Err())
	}
}

// ListModels returns the raw body of GET /models. It does not retry: the
// catalog falls back to its cache on failure.
func (c *Client) ListModels(ctx context.Context) ([]byte, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/models", nil)
	if err != nil {
		return nil, fmt.Errorf("list models: %w", err)
	}
	r.Header.Set("Authorization", "Bearer "+c.apiKey)
	resp, err := c.http.Do(r)
	if err != nil {
		return nil, fmt.Errorf("list models: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, readAPIError(resp)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("list models: reading body: %w", err)
	}
	return b, nil
}
