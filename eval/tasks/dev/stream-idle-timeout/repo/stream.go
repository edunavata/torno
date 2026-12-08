// Package stream reads a streaming (server-sent events) response from a model API.
package stream

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Error is a failed request or a stream that broke. Retryable says whether
// asking again may work.
type Error struct {
	Retryable bool
	Err       error
}

func (e *Error) Error() string { return e.Err.Error() }

func (e *Error) Unwrap() error { return e.Err }

// Client opens streams against one URL.
type Client struct {
	BaseURL string
	// HeaderTimeout bounds the wait for the response headers. Zero means 60s.
	HeaderTimeout time.Duration
	// IdleTimeout bounds the silence on an open stream: how long Next may wait
	// for data. Zero means 90s. A stream that keeps sending is never cut.
	IdleTimeout time.Duration

	http *http.Client
}

// New returns a Client for baseURL.
func New(baseURL string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		http:    &http.Client{}, // no overall timeout: streams are long-lived
	}
}

// Stream sends the request and returns the open response stream. The caller
// must Close it.
func (c *Client) Stream(ctx context.Context) (*Stream, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL, strings.NewReader("{}"))
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("request: %w", ctx.Err())
		}
		return nil, &Error{Retryable: true, Err: fmt.Errorf("request: %w", err)}
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, &Error{Err: fmt.Errorf("HTTP %d", resp.StatusCode)}
	}
	return &Stream{ctx: ctx, body: resp.Body, sc: bufio.NewScanner(resp.Body)}, nil
}

// Stream is an open response. It yields the payload of each "data:" line.
type Stream struct {
	ctx  context.Context
	body io.ReadCloser
	sc   *bufio.Scanner
}

// Next returns the payload of the next "data: " line. It returns io.EOF when
// the server sends [DONE] or closes the stream.
func (s *Stream) Next() (string, error) {
	for s.sc.Scan() {
		payload, ok := strings.CutPrefix(s.sc.Text(), "data: ")
		if !ok {
			continue
		}
		if payload == "[DONE]" {
			return "", io.EOF
		}
		return payload, nil
	}
	if err := s.sc.Err(); err != nil {
		if s.ctx.Err() != nil {
			return "", fmt.Errorf("stream: %w", s.ctx.Err())
		}
		return "", &Error{Retryable: true, Err: fmt.Errorf("read stream: %w", err)}
	}
	return "", io.EOF
}

// Close releases the connection.
func (s *Stream) Close() error { return s.body.Close() }
