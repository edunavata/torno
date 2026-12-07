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
// or "go test" whose result is green (not an error and not a vacuous result,
// see greenResult), and the assistant messages after that result. It is -1 when
// the session holds no such green call, and when path is empty or the session
// cannot be read (D-046). A measurement that cannot be made never fails the
// run.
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
// pending until its result arrives; the first such result that is green is the
// green one, so a red run, and a vacuous one that proves nothing, are skipped.
// A call with no result, or one the session cut off, is not green.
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
		if !m.IsError && greenOutput(m.Content) {
			return i
		}
	}
	return -1
}

// notGreenOutput are the substrings that mark a result as proving nothing even
// when the tool reported no error: a test failure whose exit status a pipe or
// "; true" masked, and the build or setup errors the harness prints instead of
// a non-zero status.
var notGreenOutput = []string{"--- FAIL", "[build failed]", "[setup failed]"}

// greenOutput reports whether the content of a bash result proves the work was
// verified. The result is not green when it holds one of notGreenOutput, or a
// line starting with "FAIL" (a package failure) or "# " (a go build error
// header). "no test files" is vacuous only when no line reports a package as ok:
// "go test ./..." prints that line for every package without tests next to the
// "ok" lines of the packages that did run them, so the presence of an "ok" line
// settles it.
func greenOutput(content string) bool {
	ranTests := false
	for _, line := range strings.Split(content, "\n") {
		if strings.HasPrefix(line, "ok ") || strings.HasPrefix(line, "ok\t") {
			ranTests = true
			continue
		}
		if strings.HasPrefix(line, "# ") {
			return false
		}
		if line == "FAIL" || strings.HasPrefix(line, "FAIL\t") || strings.HasPrefix(line, "FAIL ") {
			return false
		}
	}
	for _, f := range notGreenOutput {
		if strings.Contains(content, f) {
			return false
		}
	}
	if !ranTests && strings.Contains(content, "no test files") {
		return false
	}
	return true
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
