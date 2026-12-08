// Package client is the HTTP client of the module.
package client

import "example.com/rename/internal/config"

// Client calls the backend.
type Client struct {
	opts config.ClientOptions
}

// New returns a Client configured with opts.
func New(opts config.ClientOptions) *Client {
	if opts.Addr == "" {
		opts = config.Default()
	}
	return &Client{opts: opts}
}

// Addr returns the backend address the client was configured with.
func (c *Client) Addr() string {
	return c.opts.Addr
}
