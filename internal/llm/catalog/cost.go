package catalog

import "github.com/edunavata/torno/internal/llm"

// Cost estimates the USD cost of u from the model prices. Cached tokens use
// the cache-read price, or the prompt price if the catalog has none. Cache
// writes are not priced.
func (m Model) Cost(u llm.Usage) float64 {
	cachePrice := m.CacheReadPrice
	if cachePrice == 0 {
		cachePrice = m.PromptPrice
	}
	fresh := max(u.InputTokens-u.CachedTokens, 0)
	return float64(fresh)*m.PromptPrice + float64(u.CachedTokens)*cachePrice + float64(u.OutputTokens)*m.CompletionPrice
}
