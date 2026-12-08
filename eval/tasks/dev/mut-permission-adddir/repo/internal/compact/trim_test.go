package compact

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/llm"
)

func TestTrimOldToolOutputs(t *testing.T) {
	call := func(id, path string) llm.Message {
		return llm.Message{
			Role:      llm.RoleAssistant,
			ToolCalls: []llm.ToolCall{{ID: id, Name: "read", Input: json.RawMessage(`{"path":"` + path + `"}`)}},
		}
	}
	big := strings.Repeat("one line of tool output\n", 50)

	tests := []struct {
		name       string
		history    []llm.Message
		keep       int // first index of the recent window returned by Split (T36)
		wantOlder  []llm.Message
		wantRecent []llm.Message
	}{
		{
			name: "tool result in older becomes the marker",
			history: []llm.Message{
				{Role: llm.RoleUser, Content: "read big.txt"},
				call("c1", "big.txt"),
				{Role: llm.RoleTool, ToolCallID: "c1", Content: big},
				{Role: llm.RoleAssistant, Content: "the file is large"},
				{Role: llm.RoleUser, Content: "now run the tests"},
			},
			keep: 3,
			wantOlder: []llm.Message{
				{Role: llm.RoleUser, Content: "read big.txt"},
				call("c1", "big.txt"),
				{Role: llm.RoleTool, ToolCallID: "c1", Content: TrimmedToolOutput},
			},
			wantRecent: []llm.Message{
				{Role: llm.RoleAssistant, Content: "the file is large"},
				{Role: llm.RoleUser, Content: "now run the tests"},
			},
		},
		{
			name: "assistant text and tool-call arguments are untouched",
			history: []llm.Message{
				{Role: llm.RoleUser, Content: "read big.txt"},
				call("c1", "big.txt"),
				{Role: llm.RoleTool, ToolCallID: "c1", Content: big, IsError: true},
				{Role: llm.RoleAssistant, Content: "the file is large"},
				{Role: llm.RoleUser, Content: "run the tests"},
				call("c2", "main_test.go"),
				{Role: llm.RoleTool, ToolCallID: "c2", Content: "ok"},
			},
			keep: 5,
			wantOlder: []llm.Message{
				{Role: llm.RoleUser, Content: "read big.txt"},
				call("c1", "big.txt"),
				// Only the output is dropped; the error flag stays, since it is
				// what tells the summarizer that the call failed.
				{Role: llm.RoleTool, ToolCallID: "c1", Content: TrimmedToolOutput, IsError: true},
				{Role: llm.RoleAssistant, Content: "the file is large"},
				{Role: llm.RoleUser, Content: "run the tests"},
			},
			wantRecent: []llm.Message{
				call("c2", "main_test.go"),
				{Role: llm.RoleTool, ToolCallID: "c2", Content: "ok"},
			},
		},
		{
			name: "older without tool results is kept whole",
			history: []llm.Message{
				{Role: llm.RoleUser, Content: "hello"},
				{Role: llm.RoleAssistant, Content: "hi"},
				{Role: llm.RoleUser, Content: "and now?"},
			},
			keep: 2,
			wantOlder: []llm.Message{
				{Role: llm.RoleUser, Content: "hello"},
				{Role: llm.RoleAssistant, Content: "hi"},
			},
			wantRecent: []llm.Message{
				{Role: llm.RoleUser, Content: "and now?"},
			},
		},
		{
			name: "empty older",
			history: []llm.Message{
				{Role: llm.RoleUser, Content: "hello"},
			},
			keep:       0,
			wantOlder:  []llm.Message{},
			wantRecent: []llm.Message{{Role: llm.RoleUser, Content: "hello"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := make([]llm.Message, len(tt.history))
			copy(before, tt.history)

			// Split (T36) returns two views over the same backing array, so an
			// in-place trim would corrupt the recent window.
			older, recent := tt.history[:tt.keep], tt.history[tt.keep:]

			got := TrimOldToolOutputs(older)
			if len(got) != len(tt.wantOlder) {
				t.Fatalf("len(got) = %d, want %d", len(got), len(tt.wantOlder))
			}
			if !reflect.DeepEqual(got, tt.wantOlder) {
				t.Errorf("trimmed older = %+v, want %+v", got, tt.wantOlder)
			}
			if !reflect.DeepEqual(recent, tt.wantRecent) {
				t.Errorf("recent = %+v, want %+v", recent, tt.wantRecent)
			}
			if !reflect.DeepEqual(tt.history, before) {
				t.Errorf("history was modified: %+v, want %+v", tt.history, before)
			}

			// The result is a copy the caller can hand to the summarizer without
			// disturbing the history it came from.
			if len(got) > 0 {
				got[0] = llm.Message{Role: llm.RoleUser, Content: "changed"}
				if !reflect.DeepEqual(tt.history, before) {
					t.Errorf("trimmed copy aliases the history")
				}
			}
		})
	}
}
