package permission

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/tool"
)

const root = "/work"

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
	for _, ft := range []fakeTool{{"read", true}, {"glob", true}, {"grep", true}, {"edit", false}, {"write", false}, {"bash", false}} {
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
		{"ask read-only allowed", ModeAsk, nil, call("read", `{"path":"a"}`), Allow},
		{"ask edit asks", ModeAsk, nil, call("edit", `{"path":"a"}`), Ask},
		{"ask bash asks", ModeAsk, nil, call("bash", `{"command":"rm x"}`), Ask},
		{"ask unknown tool asks", ModeAsk, nil, call("nope", `{}`), Ask},
		{"edit profile edit allowed", ModeEdit, nil, call("edit", `{"path":"a"}`), Allow},
		{"edit profile write allowed", ModeEdit, nil, call("write", `{"path":"a"}`), Allow},
		{"edit profile bash outside asks", ModeEdit, nil, call("bash", `{"command":"cat /etc/passwd"}`), Ask},
		{"edit profile other bash asks", ModeEdit, nil, call("bash", `{"command":"go build ./..."}`), Ask},
		{"plan read allowed", ModePlan, nil, call("read", `{"path":"a"}`), Allow},
		{"plan edit denied", ModePlan, nil, call("edit", `{"path":"a"}`), Deny},
		{"plan denies even with allow rule", ModePlan, []Rules{{Allow: []string{"Bash(rm *)"}}}, call("bash", `{"command":"rm x"}`), Deny},
		{"allow rule glob", ModeAsk, []Rules{{Allow: []string{"Bash(go test *)"}}}, call("bash", `{"command":"go test ./..."}`), Allow},
		{"allow rule no match", ModeAsk, []Rules{{Allow: []string{"Bash(go test *)"}}}, call("bash", `{"command":"go vet ./..."}`), Ask},
		{"tool name case-insensitive", ModeAsk, []Rules{{Allow: []string{"bash(ls)"}}}, call("bash", `{"command":"ls"}`), Allow},
		{"bare tool rule", ModeAsk, []Rules{{Allow: []string{"Edit"}}}, call("edit", `{"path":"x"}`), Allow},
		{"path glob", ModeAsk, []Rules{{Allow: []string{"Edit(src/**)"}}}, call("edit", `{"path":"src/a/b.go"}`), Allow},
		{"path glob outside", ModeAsk, []Rules{{Allow: []string{"Edit(src/**)"}}}, call("edit", `{"path":"lib/b.go"}`), Ask},
		{"ask beats allow", ModeAsk, []Rules{{Allow: []string{"Bash(*)"}, Ask: []string{"Bash(rm *)"}}}, call("bash", `{"command":"rm x"}`), Ask},
		{"deny beats ask and allow", ModeAsk, []Rules{{Allow: []string{"Bash(*)"}, Ask: []string{"Bash(git *)"}, Deny: []string{"Bash(git push *)"}}}, call("bash", `{"command":"git push o"}`), Deny},
		{"deny in later layer beats allow in earlier", ModeAsk,
			[]Rules{{Allow: []string{"Bash(git push *)"}}, {Deny: []string{"Bash(git push *)"}}}, call("bash", `{"command":"git push o"}`), Deny},
		{"deny in earlier layer beats allow in later", ModeAsk,
			[]Rules{{Deny: []string{"Bash(git push *)"}}, {Allow: []string{"Bash(git push *)"}}}, call("bash", `{"command":"git push o"}`), Deny},
		{"deny rule on read-only tool", ModeAsk, []Rules{{Deny: []string{"Read(.env)"}}}, call("read", `{"path":".env"}`), Deny},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(tc.mode, false, registry(t), root, tc.layers...)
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
		{"unclosed paren", ModeAsk, Rules{Allow: []string{"Bash(ls"}}},
		{"empty tool", ModeAsk, Rules{Deny: []string{"(x)"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := New(tc.mode, false, registry(t), root, tc.rules); err == nil {
				t.Fatal("want error")
			}
		})
	}
}

func TestParseMode(t *testing.T) {
	for in, want := range map[string]Mode{"": ModeAsk, "plan": ModePlan, "ask": ModeAsk, "edit": ModeEdit} {
		if got, err := ParseMode(in); err != nil || got != want {
			t.Errorf("ParseMode(%q) = %q, %v", in, got, err)
		}
	}
	// The old names are gone (D-033) and the error says which profiles to use.
	for _, old := range []string{"default", "acceptEdits", "bypass", "x"} {
		_, err := ParseMode(old)
		if err == nil {
			t.Errorf("ParseMode(%q) accepted an old mode name", old)
			continue
		}
		for _, want := range []string{old, "plan", "ask", "edit"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("ParseMode(%q) error %q does not name %q", old, err, want)
			}
		}
	}
}

func TestWildcard(t *testing.T) {
	tests := []struct {
		p, s string
		want bool
	}{
		{"go test *", "go test ./...", true},
		{"go test *", "go test", true},
		{"go test *", "go testx", false},
		{"go test*", "go testx", true},
		{"go test*", "go test", true},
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

func TestCheckPaths(t *testing.T) {
	tests := []struct {
		name   string
		mode   Mode
		layers []Rules
		call   llm.ToolCall
		want   Kind
	}{
		{"read inside", ModeAsk, nil, call("read", `{"path":"/work/a.go"}`), Allow},
		{"read outside asks", ModeAsk, nil, call("read", `{"path":"/etc/passwd"}`), Ask},
		{"read sibling prefix asks", ModeAsk, nil, call("read", `{"path":"/work2/a"}`), Ask},
		{"read .git is fine", ModeAsk, nil, call("read", `{"path":"/work/.git/HEAD"}`), Allow},
		{"glob outside asks", ModeAsk, nil, call("glob", `{"path":"/etc"}`), Ask},
		{"read outside with allow rule", ModeAsk, []Rules{{Allow: []string{"Read(/etc/*)"}}}, call("read", `{"path":"/etc/hosts"}`), Allow},
		{"read outside, deny rule", ModeAsk, []Rules{{Deny: []string{"Read(/etc/*)"}}}, call("read", `{"path":"/etc/hosts"}`), Deny},
		{"edit inside in edit", ModeEdit, nil, call("edit", `{"path":"/work/a.go"}`), Allow},
		{"edit outside in edit asks", ModeEdit, nil, call("edit", `{"path":"/tmp/a.go"}`), Ask},
		{"edit .git asks", ModeEdit, nil, call("edit", `{"path":"/work/.git/config"}`), Ask},
		{"write .torno asks", ModeAsk, nil, call("write", `{"path":"/work/.torno/config.toml"}`), Ask},
		{"write nested .claude asks", ModeEdit, nil, call("write", `{"path":"/work/sub/.claude/settings.json"}`), Ask},
		{"write .git asks despite allow rule", ModeAsk, []Rules{{Allow: []string{"Write"}}}, call("write", `{"path":"/work/.git/x"}`), Ask},
		{"write .git denied by deny rule", ModeAsk, []Rules{{Deny: []string{"Write"}}}, call("write", `{"path":"/work/.git/x"}`), Deny},
		{"write .git denied in plan", ModePlan, nil, call("write", `{"path":"/work/.git/x"}`), Deny},
		{"write .github is not protected", ModeEdit, nil, call("write", `{"path":"/work/.github/ci.yml"}`), Allow},
		{"write AGENTS.md asks", ModeEdit, nil, call("write", `{"path":"/work/AGENTS.md"}`), Ask},
		{"write nested AGENTS.md asks", ModeEdit, nil, call("write", `{"path":"/work/sub/AGENTS.md"}`), Ask},
		{"read AGENTS.md allowed", ModeAsk, nil, call("read", `{"path":"/work/AGENTS.md"}`), Allow},
		{"write CLAUDE.md asks", ModeEdit, nil, call("write", `{"path":"/work/CLAUDE.md"}`), Ask},
		{"write nested CLAUDE.md asks", ModeEdit, nil, call("write", `{"path":"/work/sub/CLAUDE.md"}`), Ask},
		{"write .envrc asks", ModeEdit, nil, call("write", `{"path":"/work/.envrc"}`), Ask},
		{"write nested .envrc asks", ModeEdit, nil, call("write", `{"path":"/work/sub/.envrc"}`), Ask},
		{"write .github/workflows asks", ModeEdit, nil, call("write", `{"path":"/work/.github/workflows/ci.yml"}`), Ask},
		{"write nested .github/workflows asks", ModeEdit, nil, call("write", `{"path":"/work/sub/.github/workflows/ci.yml"}`), Ask},
		{"write .vscode asks", ModeEdit, nil, call("write", `{"path":"/work/.vscode/settings.json"}`), Ask},
		{"write nested .vscode asks", ModeEdit, nil, call("write", `{"path":"/work/sub/.vscode/tasks.json"}`), Ask},
		{"write .githooks asks", ModeEdit, nil, call("write", `{"path":"/work/.githooks/pre-push"}`), Ask},
		{"write nested .githooks asks", ModeEdit, nil, call("write", `{"path":"/work/sub/.githooks/pre-push"}`), Ask},
		{"write .mcp.json asks", ModeEdit, nil, call("write", `{"path":"/work/.mcp.json"}`), Ask},
		{"write nested .mcp.json asks", ModeEdit, nil, call("write", `{"path":"/work/sub/.mcp.json"}`), Ask},
		{"dotdot escapes", ModeAsk, nil, call("read", `{"path":"/work/../etc/x"}`), Ask},
		{"relative key is inside", ModeEdit, nil, call("edit", `{"path":"a/b.go"}`), Allow},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(tc.mode, false, registry(t), root, tc.layers...)
			if err != nil {
				t.Fatal(err)
			}
			if got := c.Check(tc.call); got.Kind != tc.want {
				t.Errorf("Check = %v (%s), want %v", got.Kind, got.Reason, tc.want)
			}
		})
	}
}
