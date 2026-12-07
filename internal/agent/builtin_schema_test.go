package agent

import (
	"encoding/json"
	"testing"

	"github.com/edunavata/torno/internal/shell"
	"github.com/edunavata/torno/internal/tool"
	"github.com/edunavata/torno/internal/tool/builtin"
)

// Every builtin accepts one valid example through checkInput and, when its
// schema has required fields, rejects {}.
func TestBuiltinSchemas(t *testing.T) {
	root, files := t.TempDir(), builtin.NewFileState()
	tools := []tool.Tool{
		builtin.NewRead(root, files), builtin.NewGlob(root), builtin.NewGrep(root),
		builtin.NewOutline(root),
		builtin.NewEdit(root, files, nil), builtin.NewWrite(root, files, nil),
		builtin.NewBash(root, shell.Local{}),
	}
	examples := map[string]string{
		"read":    `{"path":"a.go","offset":1,"limit":10}`,
		"glob":    `{"pattern":"**/*.go","path":"."}`,
		"grep":    `{"pattern":"x","path":".","glob":"*.go"}`,
		"outline": `{"path":"a.go"}`,
		"edit":    `{"path":"a.go","old_string":"a","new_string":"b","replace_all":true}`,
		"write":   `{"path":"a.go","content":"x"}`,
		"bash":    `{"command":"ls","timeout":5}`,
	}
	for _, tl := range tools {
		spec := tl.Spec()
		t.Run(spec.Name, func(t *testing.T) {
			ex, ok := examples[spec.Name]
			if !ok {
				t.Fatalf("no example input for tool %q", spec.Name)
			}
			if err := checkInput(spec.Schema, json.RawMessage(ex)); err != nil {
				t.Errorf("valid example rejected: %v", err)
			}
			var s struct {
				Required []string `json:"required"`
			}
			if err := json.Unmarshal(spec.Schema, &s); err != nil {
				t.Fatal(err)
			}
			if err := checkInput(spec.Schema, json.RawMessage(`{}`)); len(s.Required) > 0 && err == nil {
				t.Error("{} accepted although the schema has required fields")
			}
		})
	}
}
