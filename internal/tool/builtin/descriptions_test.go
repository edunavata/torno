package builtin

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/shell"
)

// The descriptions of the reading tools carry the phrases that steer the model
// (D-036): outline before reading a long file, read symbol from a name already
// known, and the reading tools over shell text commands.
func TestToolDescriptions(t *testing.T) {
	root := t.TempDir()
	tests := []struct {
		name  string
		spec  llm.ToolSpec
		parts []string
	}{
		{"outline", NewOutline(root).Spec(), []string{
			"before reading",
			"symbol",
			"outline path=internal/agent/agent.go",
		}},
		{"read", NewRead(root, nil).Spec(), []string{
			"outline, grep or the task",
			"prefer it to reading a whole large file",
		}},
		{"bash", NewBash(root, shell.Local{}).Spec(), []string{
			"prefer the read, grep and glob tools",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, want := range tt.parts {
				if !strings.Contains(tt.spec.Description, want) {
					t.Errorf("description of %s missing %q: %s", tt.spec.Name, want, tt.spec.Description)
				}
			}
		})
	}
}

// The symbol property of the read schema repeats the steer of the description.
func TestReadSchemaSymbolDescription(t *testing.T) {
	var s struct {
		Properties map[string]struct {
			Description string `json:"description"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(NewRead(t.TempDir(), nil).Spec().Schema, &s); err != nil {
		t.Fatal(err)
	}
	got := s.Properties["symbol"].Description
	for _, want := range []string{"outline, grep or the task", "prefer it to reading a whole large file"} {
		if !strings.Contains(got, want) {
			t.Errorf("symbol description missing %q: %s", want, got)
		}
	}
}
