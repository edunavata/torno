package eval

import (
	"encoding/json"
	"strings"

	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/session"
)

// bashTool is the name of the tool that runs shell commands.
const bashTool = "bash"

// greenCommands are the substrings of a bash command whose green result means
// the work in the repository is already verified.
var greenCommands = []string{"make check", "go test"}

// turnsAfterGreen returns how many assistant messages the session at path holds
// after the work was already verified: the first bash call running "make check"
// or "go test" whose result is not an error, and the assistant messages after
// that result. It is -1 when the session holds no such green call, and when
// path is empty or the session cannot be read (D-046). A measurement that
// cannot be made never fails the run.
func turnsAfterGreen(path string) int {
	if path == "" {
		return -1
	}
	lines, err := session.Read(path)
	if err != nil {
		return -1
	}
	var msgs []llm.Message
	for _, l := range lines {
		// The message lines are decoded directly: the compaction lines are not
		// applied, because a green call before the last compaction still counts.
		if l.Type != session.TypeMessage {
			continue
		}
		var m llm.Message
		if err := json.Unmarshal(l.Data, &m); err != nil {
			return -1
		}
		msgs = append(msgs, m)
	}
	green := greenResult(msgs)
	if green < 0 {
		return -1
	}
	n := 0
	for _, m := range msgs[green+1:] {
		if m.Role == llm.RoleAssistant {
			n++
		}
	}
	return n
}

// greenResult returns the index of the tool message that answers the first
// green check, or -1. A bash call whose command matches greenCommands is
// pending until its result arrives; the first such result that is not an error
// is the green one, so a red run before it is skipped. A call with no result,
// or one the session cut off, is not green.
func greenResult(msgs []llm.Message) int {
	pending := make(map[string]bool)
	for i, m := range msgs {
		if m.Role == llm.RoleAssistant {
			for _, c := range m.ToolCalls {
				if c.Name == bashTool && greenCommand(c.Input) {
					pending[c.ID] = true
				}
			}
			continue
		}
		if m.Role != llm.RoleTool || !pending[m.ToolCallID] {
			continue
		}
		delete(pending, m.ToolCallID)
		if !m.IsError {
			return i
		}
	}
	return -1
}

// greenCommand reports whether a bash call runs one of the commands whose
// success means the work is verified. The match is a substring of the command
// argument, so "gofmt -l . && make check" counts.
func greenCommand(input json.RawMessage) bool {
	var in struct {
		Command string `json:"command"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return false
	}
	for _, c := range greenCommands {
		if strings.Contains(in.Command, c) {
			return true
		}
	}
	return false
}
