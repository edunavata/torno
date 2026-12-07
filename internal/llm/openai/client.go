// Package openai is an llm.Provider for OpenAI-compatible Chat Completions APIs
// (OpenRouter first). It is the only package that speaks HTTP with the model.
package openai

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/edunavata/torno/internal/llm"
)

// Client implements llm.Provider. It makes one attempt per call: retry and
// fallback policy belong to the caller, which gets classified errors.
type Client struct {
	baseURL string
	apiKey  string
	http    *http.Client
	now     func() time.Time // replaced in tests

	transport   *http.Transport // its ResponseHeaderTimeout bounds the wait for headers
	idleTimeout time.Duration   // max silence on an open stream
}

const (
	defaultHeaderTimeout = 60 * time.Second
	defaultIdleTimeout   = 90 * time.Second
)

var _ llm.Provider = (*Client)(nil)

// New returns a Client.
func New(baseURL, apiKey string) *Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = defaultHeaderTimeout
	return &Client{
		baseURL:     strings.TrimRight(baseURL, "/"),
		apiKey:      apiKey,
		http:        &http.Client{Transport: tr}, // no overall timeout: streams are long-lived
		now:         time.Now,
		transport:   tr,
		idleTimeout: defaultIdleTimeout,
	}
}

// Stream sends req and returns the response stream. A failed request returns
// an *llm.ProviderError.
func (c *Client) Stream(ctx context.Context, req llm.Request) (llm.Stream, error) {
	body, err := buildRequest(req)
	if err != nil {
		return nil, err
	}
	resp, err := c.post(ctx, body)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("request: %w", ctx.Err())
		}
		return nil, &llm.ProviderError{Kind: llm.KindTransient, Message: err.Error()}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, c.readAPIError(resp)
	}
	return newStream(ctx, newIdleBody(resp.Body, c.idleTimeout), resp.Header.Get("Content-Type")), nil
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

func (c *Client) readAPIError(resp *http.Response) error {
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return classify(resp.StatusCode, resp.Header, b, c.now())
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
		return nil, c.readAPIError(resp)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("list models: reading body: %w", err)
	}
	return b, nil
}
