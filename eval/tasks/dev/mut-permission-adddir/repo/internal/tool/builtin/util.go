// Package builtin implements the built-in tools.
package builtin

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/edunavata/torno/internal/tool"
)

// resolve returns p as a clean absolute path; relative paths are joined to root.
// An empty p means root.
func resolve(root, p string) string {
	if p == "" {
		return filepath.Clean(root)
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	return filepath.Clean(p)
}

// withinRoot reports whether p is inside root by path relation, never by a
// string prefix (so /tmp/a does not cover /tmp/ab).
func withinRoot(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func errResult(format string, a ...any) (tool.Result, error) {
	return tool.Result{Content: fmt.Sprintf(format, a...), IsError: true}, nil
}

func parse(input json.RawMessage, v any) error {
	if err := json.Unmarshal(input, v); err != nil {
		return fmt.Errorf("invalid input: %w", err)
	}
	return nil
}

// isBinary reports whether the file starts with a NUL byte in its first 8000 bytes.
func isBinary(file string) bool {
	f, err := os.Open(file)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 8000)
	n, _ := io.ReadFull(f, buf)
	return bytes.IndexByte(buf[:n], 0) >= 0
}

// validGlob checks every segment of a ** glob pattern.
func validGlob(pattern string) error {
	for _, seg := range strings.Split(pattern, "/") {
		if _, err := path.Match(seg, ""); err != nil {
			return fmt.Errorf("invalid glob %q: %w", pattern, err)
		}
	}
	return nil
}

// matchGlob matches slash-separated rel against pattern; "**" spans zero or more segments.
func matchGlob(pattern, rel string) bool {
	return matchSegs(strings.Split(pattern, "/"), strings.Split(rel, "/"))
}

func matchSegs(p, s []string) bool {
	if len(p) == 0 {
		return len(s) == 0
	}
	if p[0] == "**" {
		for i := 0; i <= len(s); i++ {
			if matchSegs(p[1:], s[i:]) {
				return true
			}
		}
		return false
	}
	if len(s) == 0 {
		return false
	}
	ok, _ := path.Match(p[0], s[0])
	return ok && matchSegs(p[1:], s[1:])
}
