package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/edunavata/torno/internal/llm/catalog"
)

// ResolveModels looks every id up with get (the catalog) and keeps the ones
// that exist, support tools and support the reasoning effort asked for, in
// order. Invalid ids, and fallbacks (not the first id) priced above
// MaxFallbackCompletionPrice, are skipped with a warning; it is an error only
// if none is left, the catalog is unavailable, or a model cannot run with the
// effort configured for it.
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
			if err := checkEffort(id, efforts[i], m); err != nil {
				return nil, err
			}
			out = append(out, ModelRef{ID: id, Info: m, Effort: efforts[i]})
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no usable model in %v: each is missing from the catalog or does not support tools", ids)
	}
	return out, nil
}

// checkEffort refuses a model that cannot carry effort. A model the catalog
// does not mark as reasoning rejects every effort; one that lists its efforts
// accepts only those. No list means the provider did not say: every effort the
// config accepted is used.
func checkEffort(id, effort string, m catalog.Model) error {
	if effort == "" {
		return nil
	}
	if !m.SupportsReasoning {
		return fmt.Errorf("model %s does not support reasoning; remove its reasoning_effort %q", id, effort)
	}
	if len(m.ReasoningEfforts) > 0 && !slices.Contains(m.ReasoningEfforts, effort) {
		return fmt.Errorf("model %s does not support reasoning_effort %q (supported: %s)",
			id, effort, strings.Join(m.ReasoningEfforts, ", "))
	}
	return nil
}
