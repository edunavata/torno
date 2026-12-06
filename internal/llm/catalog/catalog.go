// Package catalog provides per-model metadata (context window, prices, tool
// support) from the provider's model list, cached on disk for 24 hours.
package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const ttl = 24 * time.Hour

// ErrNotFound means the model id is not in the catalog.
var ErrNotFound = errors.New("model not found in catalog")

// Model is the metadata of one model. Prices are USD per token.
type Model struct {
	ContextWindow   int
	MaxOutputTokens int // 0 if unknown
	PromptPrice     float64
	CompletionPrice float64
	CacheReadPrice  float64
	SupportsTools   bool
	Free            bool // prompt and completion prices are both explicitly 0
	// SupportsReasoning is true when the provider accepts the reasoning
	// parameter for this model.
	SupportsReasoning bool
	// ReasoningEfforts are the efforts the model accepts, in the provider's
	// order. Empty means the provider does not list them.
	ReasoningEfforts []string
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
	now   func() time.Time // replaced in tests
}

// New returns a Catalog that fetches the raw model list with fetch and caches
// it at path.
func New(fetch func(ctx context.Context) ([]byte, error), path string) *Catalog {
	return &Catalog{fetch: fetch, path: path, now: time.Now}
}

// DefaultPath is the cache file location under the user cache directory.
func DefaultPath() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("cache dir: %w", err)
	}
	return filepath.Join(dir, "torno", "models.json"), nil
}

// Get returns the metadata for id, or ErrNotFound. A fresh cache is used
// as is; otherwise the list is fetched. If the fetch fails, a stale cache is
// used with a warning; with no cache the fetch error is returned.
func (c *Catalog) Get(ctx context.Context, id string) (Model, error) {
	raw, err := c.load(ctx)
	if err != nil {
		return Model{}, err
	}
	models, err := parse(raw)
	if err != nil {
		return Model{}, err
	}
	m, ok := models[id]
	if !ok {
		return Model{}, fmt.Errorf("%q: %w", id, ErrNotFound)
	}
	return m, nil
}

// List returns every model of the catalog, sorted by id. The cache rules are
// the ones of Get: a fresh cache is used as is, otherwise the list is fetched.
func (c *Catalog) List(ctx context.Context) ([]Entry, error) {
	raw, err := c.load(ctx)
	if err != nil {
		return nil, err
	}
	return entries(raw)
}

// Refresh fetches the model list ignoring the age of the cached copy, replaces
// the cache with it and returns it. The fetched list is still returned when the
// cache cannot be written: the download is what the caller asked for.
func (c *Catalog) Refresh(ctx context.Context) ([]Entry, error) {
	raw, err := c.fetch(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetching model catalog: %w", err)
	}
	out, err := entries(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid model list: %w", err)
	}
	if err := writeAtomic(c.path, raw); err != nil {
		slog.Warn("catalog: cannot write cache", "err", err)
	}
	return out, nil
}

// entries parses raw into all its models, sorted by id.
func entries(raw []byte) ([]Entry, error) {
	models, err := parse(raw)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(models))
	for id, m := range models {
		out = append(out, Entry{ID: id, Model: m})
	}
	slices.SortFunc(out, func(a, b Entry) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

func (c *Catalog) load(ctx context.Context) ([]byte, error) {
	cached, readErr := os.ReadFile(c.path)
	if readErr == nil {
		if fi, err := os.Stat(c.path); err == nil && c.now().Sub(fi.ModTime()) < ttl {
			if _, perr := parse(cached); perr == nil {
				return cached, nil
			}
		}
	}
	raw, err := c.fetch(ctx)
	if err == nil {
		if _, err = parse(raw); err == nil {
			if werr := writeAtomic(c.path, raw); werr != nil {
				slog.Warn("catalog: cannot write cache", "err", werr)
			}
			return raw, nil
		}
		err = fmt.Errorf("invalid model list: %w", err)
	}
	if readErr != nil {
		return nil, fmt.Errorf("fetching model catalog: %w", err)
	}
	slog.Warn("catalog: using stale cache", "err", err)
	return cached, nil
}

func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".models-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // no-op after a successful rename
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

type wireList struct {
	Data []struct {
		ID            string `json:"id"`
		ContextLength int    `json:"context_length"`
		Pricing       struct {
			Prompt         string `json:"prompt"`
			Completion     string `json:"completion"`
			InputCacheRead string `json:"input_cache_read"`
		} `json:"pricing"`
		TopProvider struct {
			MaxCompletionTokens *int `json:"max_completion_tokens"`
		} `json:"top_provider"`
		Reasoning struct {
			SupportedEfforts []string `json:"supported_efforts"`
		} `json:"reasoning"`
		SupportedParameters []string `json:"supported_parameters"`
	} `json:"data"`
}

func parse(raw []byte) (map[string]Model, error) {
	var l wireList
	if err := json.Unmarshal(raw, &l); err != nil {
		return nil, fmt.Errorf("parsing model list: %w", err)
	}
	out := make(map[string]Model, len(l.Data))
	for _, d := range l.Data {
		m := Model{
			ContextWindow: d.ContextLength,
			// Unparseable or empty prices are 0 (free or unknown).
			PromptPrice:       price(d.Pricing.Prompt),
			CompletionPrice:   price(d.Pricing.Completion),
			CacheReadPrice:    price(d.Pricing.InputCacheRead),
			SupportsTools:     slices.Contains(d.SupportedParameters, "tools"),
			Free:              isZero(d.Pricing.Prompt) && isZero(d.Pricing.Completion),
			SupportsReasoning: slices.Contains(d.SupportedParameters, "reasoning"),
			ReasoningEfforts:  d.Reasoning.SupportedEfforts,
		}
		if d.TopProvider.MaxCompletionTokens != nil {
			m.MaxOutputTokens = *d.TopProvider.MaxCompletionTokens
		}
		out[d.ID] = m
	}
	return out, nil
}

// isZero is true only for a price that parses to exactly 0: an empty or
// variable ("-1") price is unknown, not free.
func isZero(s string) bool {
	f, err := strconv.ParseFloat(s, 64)
	return err == nil && f == 0
}

func price(s string) float64 {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f < 0 { // OpenRouter uses "-1" for variable-priced routers
		return 0
	}
	return f
}
