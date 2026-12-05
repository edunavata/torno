package permission

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/tool"
)

type fakeTool struct {
	name     string
	readOnly bool
}

func (f fakeTool) Spec() llm.ToolSpec { return llm.ToolSpec{Name: f.name} }
func (f fakeTool) ReadOnly() bool     { return f.readOnly }
func (fakeTool) PermissionKey(in json.RawMessage) string {
	var v struct{ Command, Path string }
	_ = json.Unmarshal(in, &v)
	return v.Command + v.Path
}
func (fakeTool) Run(context.Context, json.RawMessage) (tool.Result, error) {
	return tool.Result{}, nil
}

func registry(t *testing.T) *tool.Registry {
	t.Helper()
	r := tool.NewRegistry()
	for _, ft := range []fakeTool{{"read", true}, {"edit", false}, {"write", false}, {"bash", false}} {
		if err := r.Register(ft); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func call(name, input string) llm.ToolCall {
	return llm.ToolCall{ID: "1", Name: name, Input: json.RawMessage(input)}
}

func TestCheck(t *testing.T) {
	tests := []struct {
		name   string
		mode   Mode
		layers []Rules
		call   llm.ToolCall
		want   Kind
	}{
		{"default read-only allowed", ModeDefault, nil, call("read", `{"path":"a"}`), Allow},
		{"default edit asks", ModeDefault, nil, call("edit", `{"path":"a"}`), Ask},
		{"default bash asks", ModeDefault, nil, call("bash", `{"command":"rm x"}`), Ask},
		{"default unknown tool asks", ModeDefault, nil, call("nope", `{}`), Ask},
		{"acceptEdits edit allowed", ModeAcceptEdits, nil, call("edit", `{"path":"a"}`), Allow},
		{"acceptEdits write allowed", ModeAcceptEdits, nil, call("write", `{"path":"a"}`), Allow},
		{"acceptEdits bash asks", ModeAcceptEdits, nil, call("bash", `{"command":"rm x"}`), Ask},
		{"plan read allowed", ModePlan, nil, call("read", `{"path":"a"}`), Allow},
		{"plan edit denied", ModePlan, nil, call("edit", `{"path":"a"}`), Deny},
		{"plan denies even with allow rule", ModePlan, []Rules{{Allow: []string{"Bash(rm *)"}}}, call("bash", `{"command":"rm x"}`), Deny},
		{"bypass allows bash", ModeBypass, nil, call("bash", `{"command":"rm -rf x"}`), Allow},
		{"bypass honours deny", ModeBypass, []Rules{{Deny: []string{"Bash(git push *)"}}}, call("bash", `{"command":"git push origin"}`), Deny},
		{"allow rule glob", ModeDefault, []Rules{{Allow: []string{"Bash(go test *)"}}}, call("bash", `{"command":"go test ./..."}`), Allow},
		{"allow rule no match", ModeDefault, []Rules{{Allow: []string{"Bash(go test *)"}}}, call("bash", `{"command":"go vet ./..."}`), Ask},
		{"tool name case-insensitive", ModeDefault, []Rules{{Allow: []string{"bash(ls)"}}}, call("bash", `{"command":"ls"}`), Allow},
		{"bare tool rule", ModeDefault, []Rules{{Allow: []string{"Edit"}}}, call("edit", `{"path":"x"}`), Allow},
		{"path glob", ModeDefault, []Rules{{Allow: []string{"Edit(src/**)"}}}, call("edit", `{"path":"src/a/b.go"}`), Allow},
		{"path glob outside", ModeDefault, []Rules{{Allow: []string{"Edit(src/**)"}}}, call("edit", `{"path":"lib/b.go"}`), Ask},
		{"ask beats allow", ModeDefault, []Rules{{Allow: []string{"Bash(*)"}, Ask: []string{"Bash(rm *)"}}}, call("bash", `{"command":"rm x"}`), Ask},
		{"deny beats ask and allow", ModeDefault, []Rules{{Allow: []string{"Bash(*)"}, Ask: []string{"Bash(git *)"}, Deny: []string{"Bash(git push *)"}}}, call("bash", `{"command":"git push o"}`), Deny},
		{"deny in later layer beats allow in earlier", ModeDefault,
			[]Rules{{Allow: []string{"Bash(git push *)"}}, {Deny: []string{"Bash(git push *)"}}}, call("bash", `{"command":"git push o"}`), Deny},
		{"deny in earlier layer beats allow in later", ModeDefault,
			[]Rules{{Deny: []string{"Bash(git push *)"}}, {Allow: []string{"Bash(git push *)"}}}, call("bash", `{"command":"git push o"}`), Deny},
		{"deny rule on read-only tool", ModeDefault, []Rules{{Deny: []string{"Read(.env)"}}}, call("read", `{"path":".env"}`), Deny},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(tc.mode, registry(t), tc.layers...)
			if err != nil {
				t.Fatal(err)
			}
			got := c.Check(tc.call)
			if got.Kind != tc.want {
				t.Errorf("Check = %v (%s), want %v", got.Kind, got.Reason, tc.want)
			}
			if got.Reason == "" {
				t.Error("empty reason")
			}
		})
	}
}

func TestNewErrors(t *testing.T) {
	tests := []struct {
		name  string
		mode  Mode
		rules Rules
	}{
		{"bad mode", "yolo", Rules{}},
		{"unclosed paren", ModeDefault, Rules{Allow: []string{"Bash(ls"}}},
		{"empty tool", ModeDefault, Rules{Deny: []string{"(x)"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := New(tc.mode, registry(t), tc.rules); err == nil {
				t.Fatal("want error")
			}
		})
	}
}

func TestParseMode(t *testing.T) {
	for in, want := range map[string]Mode{"": ModeDefault, "plan": ModePlan, "acceptEdits": ModeAcceptEdits, "bypass": ModeBypass} {
		if got, err := ParseMode(in); err != nil || got != want {
			t.Errorf("ParseMode(%q) = %q, %v", in, got, err)
		}
	}
	if _, err := ParseMode("x"); err == nil {
		t.Error("want error")
	}
}

func TestWildcard(t *testing.T) {
	tests := []struct {
		p, s string
		want bool
	}{
		{"go test *", "go test ./...", true},
		{"go test *", "go test", false},
		{"*", "", true},
		{"a*c", "abbbc", true},
		{"a*c", "abbbd", false},
		{"src/**", "src/a/b", true},
		{"exact", "exact", true},
		{"exact", "exactly", false},
	}
	for _, tc := range tests {
		if got := wildcard(tc.p, tc.s); got != tc.want {
			t.Errorf("wildcard(%q,%q) = %v", tc.p, tc.s, got)
		}
	}
}
