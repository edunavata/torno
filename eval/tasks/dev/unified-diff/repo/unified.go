package diff

// Unified returns the unified diff of original and updated, with
// DefaultContext lines of context around each change. It returns the empty
// string when the two texts are equal.
//
// TODO(T219): not written yet, it always returns the empty string.
func Unified(original, updated string) string {
	return UnifiedContext(original, updated, DefaultContext)
}

// UnifiedContext is Unified with an explicit number of context lines. It
// returns the empty string when the two texts are equal.
//
// TODO(T219): not written yet, it always returns the empty string.
func UnifiedContext(original, updated string, context int) string {
	return ""
}
