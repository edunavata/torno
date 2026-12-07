// Package stream reads a streaming (server-sent events) response from a model API.
package stream

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultHeaderTimeout = 60 * time.Second
	defaultIdleTimeout   = 90 * time.Second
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

func orDefault(d, def time.Duration) time.Duration {
	if d <= 0 {
		return def
	}
	return d
}

// Stream sends the request and returns the open response stream. The caller
// must Close it.
func (c *Client) Stream(ctx context.Context) (*Stream, error) {
	// rctx lives as long as the stream; the timer cancels it if no headers come.
	rctx, cancel := context.WithCancel(ctx)
	req, err := http.NewRequestWithContext(rctx, http.MethodPost, c.BaseURL, strings.NewReader("{}"))
	if err != nil {
		cancel()
		return nil, fmt.Errorf("build request: %w", err)
	}
	headerTimer := time.AfterFunc(orDefault(c.HeaderTimeout, defaultHeaderTimeout), cancel)
	resp, err := c.http.Do(req)
	headerTimer.Stop()
	if err != nil {
		cancel()
		if ctx.Err() != nil {
			return nil, fmt.Errorf("request: %w", ctx.Err())
		}
		return nil, &Error{Retryable: true, Err: fmt.Errorf("request: %w", err)}
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		cancel()
		return nil, &Error{Err: fmt.Errorf("HTTP %d", resp.StatusCode)}
	}
	body := newIdleBody(resp.Body, orDefault(c.IdleTimeout, defaultIdleTimeout))
	return &Stream{ctx: ctx, cancel: cancel, body: body, sc: bufio.NewScanner(body)}, nil
}

// idleBody closes the body when no data arrives within d, so a blocked Read
// returns and reports errIdle. A read that returns data re-arms the timer.
type idleBody struct {
	io.ReadCloser
	d    time.Duration
	idle atomic.Bool

	mu     sync.Mutex
	timer  *time.Timer
	closed bool
}

var errIdle = errors.New("stream idle: no data received")

func newIdleBody(body io.ReadCloser, d time.Duration) *idleBody {
	b := &idleBody{ReadCloser: body, d: d}
	b.timer = time.AfterFunc(d, func() {
		b.idle.Store(true) // before Close, so the failed Read sees it
		body.Close()
	})
	return b
}

func (b *idleBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil && b.idle.Load() {
		return n, fmt.Errorf("%w for %s", errIdle, b.d)
	}
	if n > 0 {
		b.mu.Lock()
		if !b.closed {
			b.timer.Reset(b.d)
		}
		b.mu.Unlock()
	}
	return n, err
}

func (b *idleBody) Close() error {
	b.mu.Lock()
	b.closed = true
	b.timer.Stop()
	b.mu.Unlock()
	return b.ReadCloser.Close()
}

// Stream is an open response. It yields the payload of each "data:" line.
type Stream struct {
	ctx    context.Context
	cancel context.CancelFunc
	body   io.ReadCloser
	sc     *bufio.Scanner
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

// Close releases the connection and the idle timer.
func (s *Stream) Close() error {
	err := s.body.Close()
	s.cancel()
	return err
}
