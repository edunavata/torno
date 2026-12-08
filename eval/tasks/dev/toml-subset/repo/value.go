package conf

import (
	"fmt"
	"strconv"
	"strings"
)

// parseValue reads one value: a quoted string, a boolean, an integer or a
// float.
func parseValue(text string) (any, error) {
	switch {
	case text == "true":
		return true, nil
	case text == "false":
		return false, nil
	case strings.HasPrefix(text, `"`):
		return unquote(text)
	}
	if n, err := strconv.ParseInt(text, 10, 64); err == nil {
		return n, nil
	}
	if f, err := strconv.ParseFloat(text, 64); err == nil {
		return f, nil
	}
	return nil, fmt.Errorf("cannot parse the value %q", text)
}

// unquote removes the quotes of a basic string and the escapes "\n" and "\t".
func unquote(text string) (string, error) {
	if len(text) < 2 || !strings.HasSuffix(text, `"`) {
		return "", fmt.Errorf("unterminated string %s", text)
	}
	body := text[1 : len(text)-1]
	body = strings.ReplaceAll(body, `\n`, "\n")
	body = strings.ReplaceAll(body, `\t`, "\t")
	return body, nil
}
