package config

import "strings"

// parse reads the contents of the INI file name and returns its sections. A
// malformed line is reported as a *SyntaxError that names the file and the
// 1-based line number.
func parse(name string, data []byte) (map[string]map[string]string, error) {
	sections := make(map[string]map[string]string)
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
				return nil, &SyntaxError{File: name, Line: number, Msg: "section header is missing ']'"}
			}
			if strings.TrimSpace(line[end+1:]) != "" {
				return nil, &SyntaxError{File: name, Line: number, Msg: "text after ']' in section header"}
			}
			current = strings.TrimSpace(line[1:end])
			if current == "" {
				return nil, &SyntaxError{File: name, Line: number, Msg: "empty section name"}
			}
			if sections[current] == nil {
				sections[current] = make(map[string]string)
			}
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return nil, &SyntaxError{File: name, Line: number, Msg: "key without '='"}
		}
		key = strings.TrimSpace(key)
		if key == "" {
			return nil, &SyntaxError{File: name, Line: number, Msg: "empty key"}
		}
		if sections[current] == nil {
			sections[current] = make(map[string]string)
		}
		sections[current][key] = strings.TrimSpace(value)
	}
	return sections, nil
}
