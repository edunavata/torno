// Package catalog describes the models of a provider. This copy holds only what
// cmd/torno/models.go reads.
package catalog

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Model is the metadata of one model. Prices are USD per token.
type Model struct {
	ContextWindow   int
	MaxOutputTokens int // 0 if unknown
	PromptPrice     float64
	CompletionPrice float64
	CacheReadPrice  float64
	SupportsTools   bool
	Free            bool // prompt and completion prices are both explicitly 0
}

// Entry is one model of the catalog: its id and its metadata.
type Entry struct {
	ID string
	Model
}

// Catalog resolves models by id.
type Catalog struct {
	fetch func(ctx context.Context) ([]byte, error)
	path  string
}

// New returns a Catalog that fetches the raw model list with fetch and caches
// it at path.
func New(fetch func(ctx context.Context) ([]byte, error), path string) *Catalog {
	return &Catalog{fetch: fetch, path: path}
}

// DefaultPath is the cache file location under the user cache directory.
func DefaultPath() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("cache dir: %w", err)
	}
	return filepath.Join(dir, "torno", "models.json"), nil
}

// List returns the models of the cache. The real package parses the provider
// list and falls back to a fetch.
func (c *Catalog) List(ctx context.Context) ([]Entry, error) {
	return nil, errors.New("catalog: not available in this copy")
}

// Refresh downloads the list again. The real package parses and caches it.
func (c *Catalog) Refresh(ctx context.Context) ([]Entry, error) {
	return nil, errors.New("catalog: not available in this copy")
}
