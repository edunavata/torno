package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/edunavata/torno/internal/llm/catalog"
)

// ResolveModels looks every id up with get (the catalog) and keeps the ones
// that exist and support tools, in order. Invalid ids, and fallbacks (not the
// first id) priced above MaxFallbackCompletionPrice, are skipped with a warning; it is an error only if none is left or the catalog is unavailable.
// efforts[i] is the reasoning effort of ids[i] and travels with the model.
func ResolveModels(ctx context.Context, ids, efforts []string, get func(context.Context, string) (catalog.Model, error)) ([]ModelRef, error) {
	var out []ModelRef
	for i, id := range ids {
		m, err := get(ctx, id)
		switch {
		case errors.Is(err, catalog.ErrNotFound):
			slog.Warn("skipping model: not in catalog", "model", id)
		case err != nil:
			return nil, fmt.Errorf("model catalog: %w", err)
		case !m.SupportsTools:
			slog.Warn("skipping model: does not support tools", "model", id)
		case i > 0 && m.CompletionPrice > MaxFallbackCompletionPrice:
			slog.Warn("skipping fallback: completion price above the ceiling", "model", id,
				"price_per_1m", m.CompletionPrice*1e6, "ceiling_per_1m", MaxFallbackCompletionPrice*1e6)
		default:
			out = append(out, ModelRef{ID: id, Info: m, Effort: efforts[i]})
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no usable model in %v: each is missing from the catalog or does not support tools", ids)
	}
	return out, nil
}
