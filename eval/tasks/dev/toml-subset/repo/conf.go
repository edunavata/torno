// Package conf reads configuration files: a flat list of "key = value" pairs.
package conf

import (
	"bufio"
	"bytes"
	"fmt"
	"strings"
)

// Parse reads the configuration text and returns the values it holds. One line
// holds one "key = value" pair; a line whose first non-space character is '#'
// is a comment and a blank line is ignored.
func Parse(data []byte) (map[string]any, error) {
	values := make(map[string]any)
	sc := bufio.NewScanner(bytes.NewReader(data))
	for line := 1; sc.Scan(); line++ {
		text := strings.TrimSpace(sc.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		key, rest, found := strings.Cut(text, "=")
		if !found {
			return nil, fmt.Errorf("conf: line %d: missing '='", line)
		}
		key = strings.TrimSpace(key)
		if key == "" {
			return nil, fmt.Errorf("conf: line %d: empty key", line)
		}
		if _, dup := values[key]; dup {
			return nil, fmt.Errorf("conf: line %d: key %q is defined twice", line, key)
		}
		value, err := parseValue(strings.TrimSpace(rest))
		if err != nil {
			return nil, fmt.Errorf("conf: line %d: %w", line, err)
		}
		values[key] = value
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("conf: %w", err)
	}
	return values, nil
}
