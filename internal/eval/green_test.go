package eval

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/session"
)

// writeSession writes the records of a session file in a temp dir and returns
// its path. A record is an llm.Message or a session.Compaction.
func writeSession(t *testing.T, records ...any) string {
	t.Helper()
	dir := t.TempDir()
	w, err := session.Create(dir, "s", session.Meta{Torno: "test", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	for i, rec := range records {
		switch v := rec.(type) {
		case llm.Message:
			if _, err := w.Append(session.TypeMessage, v); err != nil {
				t.Fatal(err)
			}
		case session.Compaction:
			if _, err := w.AppendCompaction(v); err != nil {
				t.Fatal(err)
			}
		default:
			t.Fatalf("record %d has type %T, want llm.Message or session.Compaction", i, rec)
		}
	}
	return filepath.Join(dir, "s.jsonl")
}

// bashCall is an assistant message asking for one bash command.
func bashCall(id, command string) llm.Message {
	input, err := json.Marshal(map[string]string{"command": command})
	if err != nil {
		panic(err)
	}
	return llm.Message{
		Role:      llm.RoleAssistant,
		ToolCalls: []llm.ToolCall{{ID: id, Name: "bash", Input: input}},
	}
}

// bashResult is the tool message that answers a bash call.
func bashResult(id string, isError bool) llm.Message {
	return bashResultOutput(id, "output", isError)
}

// bashResultOutput is a bash result with explicit content, for the cases where
// the output decides whether the result is green.
func bashResultOutput(id, content string, isError bool) llm.Message {
	return llm.Message{Role: llm.RoleTool, ToolCallID: id, Content: content, IsError: isError}
}

// answer is an assistant message with no tool call.
func answer(text string) llm.Message {
	return llm.Message{Role: llm.RoleAssistant, Content: text}
}

// TestTurnsAfterGreen checks the turns spent after the first green check over
// small session fixtures (D-046).
func TestTurnsAfterGreen(t *testing.T) {
	tests := []struct {
		name    string
		records []any
		want    int
	}{
		{
			name: "green then three assistant messages",
			records: []any{
				bashCall("c1", "make check"),
				bashResult("c1", false),
				answer("done"), answer("nothing to add"), answer("still nothing"),
			},
			want: 3,
		},
		{
			name: "green on the last call",
			records: []any{
				bashCall("c1", "gofmt -l . && make check"),
				bashResult("c1", false),
			},
			want: 0,
		},
		{
			name: "failing go test then a green one",
			records: []any{
				bashCall("c1", "go test ./..."),
				bashResult("c1", true),
				answer("fixing the test"),
				bashCall("c2", "go test ./... && make check"),
				bashResult("c2", false),
				answer("done"), answer("done for real"),
			},
			want: 2,
		},
		{
			name: "a failing check is not green",
			records: []any{
				bashCall("c1", "go test ./..."),
				bashResult("c1", true),
				answer("looking at it"),
			},
			want: -1,
		},
		{
			name: "no go test or make check",
			records: []any{
				bashCall("c1", "go build ./... && gofmt -l ."),
				bashResult("c1", false),
				answer("done"),
			},
			want: -1,
		},
		{
			name: "a green call with no result",
			records: []any{
				bashCall("c1", "make check"),
			},
			want: -1,
		},
		{
			name: "another tool running go test is not a bash check",
			records: []any{
				llm.Message{
					Role: llm.RoleAssistant,
					ToolCalls: []llm.ToolCall{{
						ID: "c1", Name: "echo", Input: json.RawMessage(`{"command":"go test ./..."}`),
					}},
				},
				bashResult("c1", false),
				answer("done"),
			},
			want: -1,
		},
		{
			name: "a real green after a vacuous one wins",
			records: []any{
				bashCall("c1", "go test ./..."),
				bashResultOutput("c1", "?   \tpkg\t[no test files]", false),
				answer("nothing to verify"),
				bashCall("c2", "go test ./..."),
				bashResultOutput("c2", "ok  \tpkg\t0.1s", false),
				answer("done"), answer("done for real"),
			},
			want: 2,
		},
		{
			name: "only vacuous greens is not green",
			records: []any{
				bashCall("c1", "go test ./..."),
				bashResultOutput("c1", "?   \tpkg\t[no test files]", false),
				answer("done"),
			},
			want: -1,
		},
		{
			name: "a masked failure is not green",
			records: []any{
				bashCall("c1", "go test ./... | tee out"),
				bashResultOutput("c1", "--- FAIL: TestThing\nFAIL\nexit status 1", false),
				answer("done"),
			},
			want: -1,
		},
		{
			name: "a compaction line does not hide the green call",
			records: []any{
				bashCall("c1", "make check"),
				bashResult("c1", false),
				answer("summarized away"),
				session.Compaction{Summary: "so far"},
				answer("done"),
			},
			want: 2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := turnsAfterGreen(writeSession(t, tt.records...)); got != tt.want {
				t.Errorf("turnsAfterGreen = %d, want %d", got, tt.want)
			}
		})
	}
}

// TestGreenOutput checks the rule that decides whether the output of a bash
// result proves the work was verified (T165).
func TestGreenOutput(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    bool
	}{
		{"real green", "ok  \tpkg\t0.1s", true},
		{"ok with a tab separator", "ok\tpkg\t0.1s", true},
		{"no test files", "?   \tpkg\t[no test files]", false},
		{"no test files next to an ok package", "?   \tother\t[no test files]\nok  \tpkg\t0.1s", true},
		{"only no test files packages", "?   \tpkg\t[no test files]\n?   \tother\t[no test files]", false},
		{"test failure", "--- FAIL: TestThing (0.00s)", false},
		{"FAIL line with a tab", "FAIL\tpkg\t0.1s", false},
		{"FAIL line with a space", "FAIL pkg", false},
		{"FAIL line alone", "some output\nFAIL\n", false},
		{"build failed", "[build failed]", false},
		{"setup failed", "[setup failed]", false},
		{"build error header", "# pkg\n./x.go:1:2: undefined: y", false},
		{"hash without a space is fine", "#hashtag", true},
		{"a word containing FAIL is fine", "FAILURE is not a line", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := greenOutput(tt.content); got != tt.want {
				t.Errorf("greenOutput(%q) = %v, want %v", tt.content, got, tt.want)
			}
		})
	}
}

// TestTurnsAfterGreenMissingFile checks that a session that cannot be read is
// not an error: the measurement is simply -1.
func TestTurnsAfterGreenMissingFile(t *testing.T) {
	tests := []struct {
		name string
		path string
	}{
		{"missing file", filepath.Join(t.TempDir(), "nope.jsonl")},
		{"no session path", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := turnsAfterGreen(tt.path); got != -1 {
				t.Errorf("turnsAfterGreen(%q) = %d, want -1", tt.path, got)
			}
		})
	}
}
