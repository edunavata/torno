package route

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// parsePattern checks the syntax of a pattern. Only exact paths are supported
// for now: the pattern "/users/42" matches the path "/users/42" and nothing
// else.
func parsePattern(pattern string) error {
	if pattern == "" {
		return errors.New("route: empty pattern")
	}
	if !strings.HasPrefix(pattern, "/") {
		return fmt.Errorf("route: pattern %q does not start with /", pattern)
	}
	// TODO(T224): :name and *name segments, the priority between a literal, a
	// param and a wildcard, the conflicting-name check and the trailing-slash
	// redirect are missing.
	return nil
}

// allowHeader lists the methods registered for one path, sorted by name. The
// fixed order of the Allow header is not implemented yet.
func allowHeader(handlers map[string]Handler) string {
	methods := make([]string, 0, len(handlers))
	for method := range handlers {
		methods = append(methods, method)
	}
	sort.Strings(methods)
	return strings.Join(methods, ", ")
}
