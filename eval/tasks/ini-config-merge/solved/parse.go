package config

import (
	"errors"
	"strings"
)

// parse reads the contents of the INI file name and returns its sections and
// the paths of its include directives, in the order they appear. A malformed
// line is reported as a *SyntaxError that names the file and the 1-based line
// number.
func parse(name string, data []byte) (map[string]map[string]string, []string, error) {
	sections := make(map[string]map[string]string)
	canon := make(map[string]map[string]string)
	var includes []string
	current := ""
	for i, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "#") {
			continue
		}
		number := i + 1
		if strings.HasPrefix(line, "[") {
			end := strings.IndexByte(line, ']')
			if end < 0 {
				return nil, nil, &SyntaxError{File: name, Line: number, Msg: "section header is missing ']'"}
			}
			if strings.TrimSpace(line[end+1:]) != "" {
				return nil, nil, &SyntaxError{File: name, Line: number, Msg: "text after ']' in section header"}
			}
			current = strings.TrimSpace(line[1:end])
			if current == "" {
				return nil, nil, &SyntaxError{File: name, Line: number, Msg: "empty section name"}
			}
			if sections[current] == nil {
				sections[current] = make(map[string]string)
				canon[current] = make(map[string]string)
			}
			continue
		}
		key, rest, ok := strings.Cut(line, "=")
		if !ok {
			return nil, nil, &SyntaxError{File: name, Line: number, Msg: "key without '='"}
		}
		key = strings.TrimSpace(key)
		if key == "" {
			return nil, nil, &SyntaxError{File: name, Line: number, Msg: "empty key"}
		}
		value, err := parseValue(rest)
		if err != nil {
			return nil, nil, &SyntaxError{File: name, Line: number, Msg: err.Error()}
		}
		if current == "" && strings.EqualFold(key, "include") {
			includes = append(includes, value)
			continue
		}
		if sections[current] == nil {
			sections[current] = make(map[string]string)
			canon[current] = make(map[string]string)
		}
		lower := strings.ToLower(key)
		if kept, ok := canon[current][lower]; ok {
			key = kept
		} else {
			canon[current][lower] = key
		}
		sections[current][key] = value
	}
	return sections, includes, nil
}

// parseValue returns the value of a line, given everything that follows its
// first "=". It removes the quotes of a quoted value and the comment that
// follows the value.
func parseValue(rest string) (string, error) {
	value := strings.TrimSpace(rest)
	if value == "" {
		return "", nil
	}
	if value[0] == '"' || value[0] == '\'' {
		return parseQuoted(value)
	}
	for i := 0; i < len(value); i++ {
		if (value[i] == ';' || value[i] == '#') && (i == 0 || value[i-1] == ' ' || value[i-1] == '\t') {
			return strings.TrimSpace(value[:i]), nil
		}
	}
	return value, nil
}

// parseQuoted returns the contents of value, a value that starts with its
// quote. Only spaces, tabs and an optional comment may follow the closing
// quote.
func parseQuoted(value string) (string, error) {
	quote := value[0]
	var b strings.Builder
	for i := 1; i < len(value); {
		switch ch := value[i]; {
		case ch == '\\' && i+1 < len(value) && (value[i+1] == quote || value[i+1] == '\\'):
			b.WriteByte(value[i+1])
			i += 2
		case ch == '\\':
			b.WriteByte(ch)
			i++
		case ch == quote:
			tail := strings.TrimSpace(value[i+1:])
			if tail != "" && tail[0] != ';' && tail[0] != '#' {
				return "", errors.New("text after the closing quote")
			}
			return b.String(), nil
		default:
			b.WriteByte(ch)
			i++
		}
	}
	return "", errors.New("unterminated quoted value")
}
