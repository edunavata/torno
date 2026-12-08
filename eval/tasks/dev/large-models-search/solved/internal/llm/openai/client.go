// Package openai speaks to an OpenAI-compatible provider. This copy holds only
// what cmd/torno/models.go reads.
package openai

import (
	"context"
	"errors"
)

// Client is an HTTP client of one provider.
type Client struct {
	baseURL string
	apiKey  string
}

// New returns a Client.
func New(baseURL, apiKey string) *Client {
	return &Client{baseURL: baseURL, apiKey: apiKey}
}

// ListModels returns the raw model list of the provider. The real package
// performs the HTTP request.
func (c *Client) ListModels(ctx context.Context) ([]byte, error) {
	return nil, errors.New("openai: not available in this copy")
}
