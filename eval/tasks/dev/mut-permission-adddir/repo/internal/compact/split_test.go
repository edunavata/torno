package compact

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/llm"
)

func TestShouldCompact(t *testing.T) {
	tests := []struct {
		name      string
		tokens    int
		window    int
		threshold float64
		want      bool
	}{
		{"below threshold", 79999, 100000, 0.80, false},
		{"at threshold", 80000, 100000, 0.80, true},
		{"above threshold", 80001, 100000, 0.80, true},
		{"zero window", 80000, 0, 0.80, false},
		{"zero threshold", 80000, 100000, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ShouldCompact(tt.tokens, tt.window, tt.threshold); got != tt.want {
				t.Fatalf("ShouldCompact(%d, %d, %v) = %v, want %v",
					tt.tokens, tt.window, tt.threshold, got, tt.want)
			}
		})
	}
}

func TestSplit(t *testing.T) {
	// Each helper builds a message whose estimate is exactly n tokens.
	user := func(n int) llm.Message {
		return llm.Message{Role: llm.RoleUser, Content: strings.Repeat("a", n*runesPerToken)}
	}
	assistant := func(n int) llm.Message {
		return llm.Message{Role: llm.RoleAssistant, Content: strings.Repeat("c", n*runesPerToken)}
	}
	call := func(id string, n int) llm.Message {
		return llm.Message{
			Role: llm.RoleAssistant,
			ToolCalls: []llm.ToolCall{{
				ID:    id,
				Name:  "read",
				Input: json.RawMessage(strings.Repeat("z", n*runesPerToken)),
			}},
		}
	}
	result := func(id string, n int) llm.Message {
		return llm.Message{Role: llm.RoleTool, ToolCallID: id, Content: strings.Repeat("b", n*runesPerToken)}
	}

	allFit := []llm.Message{user(10), assistant(10), user(10)}
	simple := []llm.Message{user(10), user(10), user(10)}
	// 10 tokens each: the cut after the tool result would leave the assistant
	// that asked for it in older.
	group := []llm.Message{user(10), call("c1", 10), result("c1", 10), user(10)}
	// 10 tokens each: the newest group alone is bigger than keep.
	bigGroup := []llm.Message{user(10), call("c1", 10), result("c1", 10)}
	// Two tool groups, so the reconstruction case splits more than one.
	reconstruct := []llm.Message{
		user(10), call("c1", 10), result("c1", 10), assistant(10),
		user(10), call("c2", 10), result("c2", 10),
	}

	tests := []struct {
		name       string
		msgs       []llm.Message
		keep       int
		wantOlder  []llm.Message
		wantRecent []llm.Message
	}{
		{
			name:       "all fit",
			msgs:       allFit,
			keep:       30,
			wantOlder:  nil,
			wantRecent: allFit,
		},
		{
			name:       "simple cut",
			msgs:       simple,
			keep:       20,
			wantOlder:  simple[:1],
			wantRecent: simple[1:],
		},
		{
			name:       "cut inside a tool group moves before the assistant",
			msgs:       group,
			keep:       20,
			wantOlder:  group[:1],
			wantRecent: group[1:],
		},
		{
			name:       "newest group bigger than keep",
			msgs:       bigGroup,
			keep:       5,
			wantOlder:  bigGroup[:1],
			wantRecent: bigGroup[1:],
		},
		{
			name:       "empty input",
			msgs:       nil,
			keep:       1000,
			wantOlder:  nil,
			wantRecent: nil,
		},
		{
			name:       "older and recent rebuild msgs in order",
			msgs:       reconstruct,
			keep:       40,
			wantOlder:  reconstruct[:3],
			wantRecent: reconstruct[3:],
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := append([]llm.Message(nil), tt.msgs...)

			older, recent := Split(tt.msgs, tt.keep)

			if !reflect.DeepEqual(older, tt.wantOlder) {
				t.Errorf("older = %+v, want %+v", older, tt.wantOlder)
			}
			if !reflect.DeepEqual(recent, tt.wantRecent) {
				t.Errorf("recent = %+v, want %+v", recent, tt.wantRecent)
			}

			// Both are views over msgs, never copies.
			if len(older) > 0 && &older[0] != &tt.msgs[0] {
				t.Errorf("older does not share the backing array of msgs")
			}
			if len(recent) > 0 && &recent[0] != &tt.msgs[len(older)] {
				t.Errorf("recent does not start at the end of older")
			}

			if len(recent) > 0 && recent[0].Role == llm.RoleTool {
				t.Errorf("recent starts with a tool result: %+v", recent[0])
			}

			rebuilt := append(append([]llm.Message(nil), older...), recent...)
			if !reflect.DeepEqual(rebuilt, tt.msgs) {
				t.Errorf("older+recent = %+v, want %+v", rebuilt, tt.msgs)
			}

			if !reflect.DeepEqual(tt.msgs, before) {
				t.Errorf("msgs was modified: %+v, want %+v", tt.msgs, before)
			}
		})
	}
}
