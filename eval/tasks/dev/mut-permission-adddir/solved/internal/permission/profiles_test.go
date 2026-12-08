package permission

import (
	"path/filepath"
	"testing"
)

// want is the answer one (profile, sandboxed) cell must get: the answer with the
// sandbox on and its network off, and the answer without it, where bash falls
// back to the ask profile's rules.
type want struct {
	sandboxed Kind
	host      Kind
}

// same is the answer of a call the sandbox cannot change.
func same(k Kind) want { return want{sandboxed: k, host: k} }

// TestProfiles checks the plan, ask and edit profiles of D-030 cell by cell:
// profile × sandboxed × call. sandboxed means the bash sandbox is on with its
// network off, so plan and edit run bash without asking and only deny and ask
// rules still decide it.
func TestProfiles(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(root, "s.sh"))
	rules := Rules{Deny: []string{"Bash(git push *)"}, Ask: []string{"Bash(git status *)"}}

	calls := []struct {
		name   string
		tool   string
		input  string
		layers []Rules // nil means the shared rules
		want   map[Mode]want
	}{
		{
			name: "read-only command",
			tool: "bash", input: bashCall("ls"),
			want: map[Mode]want{ModePlan: same(Allow), ModeAsk: same(Allow), ModeEdit: same(Allow)},
		},
		{
			name: "delete command",
			tool: "bash", input: bashCall("rm x"),
			want: map[Mode]want{ModePlan: {Allow, Deny}, ModeAsk: same(Ask), ModeEdit: {Allow, Ask}},
		},
		{
			// The paths of a bash file operation follow the allow rule exactly as
			// they do under the ask profile, which is the default mode.
			name: "delete command with an allow rule",
			tool: "bash", input: bashCall("rm x"),
			layers: []Rules{rules, {Allow: []string{"Bash(rm *)"}}},
			want:   map[Mode]want{ModePlan: {Allow, Deny}, ModeAsk: same(Allow), ModeEdit: {Allow, Allow}},
		},
		{
			name: "go test",
			tool: "bash", input: bashCall("go test ./..."),
			want: map[Mode]want{ModePlan: {Allow, Deny}, ModeAsk: same(Ask), ModeEdit: {Allow, Ask}},
		},
		{
			name: "script run",
			tool: "bash", input: bashCall("bash s.sh"),
			want: map[Mode]want{ModePlan: {Allow, Deny}, ModeAsk: same(Ask), ModeEdit: {Allow, Ask}},
		},
		{
			name: "deny rule",
			tool: "bash", input: bashCall("git push origin main"),
			want: map[Mode]want{ModePlan: same(Deny), ModeAsk: same(Deny), ModeEdit: same(Deny)},
		},
		{
			name: "deny rule behind a wrapper",
			tool: "bash", input: bashCall("timeout 5 git push origin main"),
			want: map[Mode]want{ModePlan: same(Deny), ModeAsk: same(Deny), ModeEdit: same(Deny)},
		},
		{
			name: "ask rule",
			tool: "bash", input: bashCall("git status"),
			want: map[Mode]want{ModePlan: same(Ask), ModeAsk: same(Ask), ModeEdit: same(Ask)},
		},
		{
			name: "write to a protected path",
			tool: "edit", input: mustJSONPath(t, filepath.Join(root, ".git", "x")),
			want: map[Mode]want{ModePlan: same(Deny), ModeAsk: same(Ask), ModeEdit: same(Ask)},
		},
		{
			name: "write inside the root",
			tool: "edit", input: mustJSONPath(t, filepath.Join(root, "a.go")),
			want: map[Mode]want{ModePlan: same(Deny), ModeAsk: same(Ask), ModeEdit: same(Allow)},
		},
		{
			name: "write outside the root",
			tool: "edit", input: mustJSONPath(t, filepath.Join(outside, "a.go")),
			want: map[Mode]want{ModePlan: same(Deny), ModeAsk: same(Ask), ModeEdit: same(Ask)},
		},
		{
			name: "read outside the root",
			tool: "read", input: mustJSONPath(t, filepath.Join(outside, "a.go")),
			want: map[Mode]want{ModePlan: same(Ask), ModeAsk: same(Ask), ModeEdit: same(Ask)},
		},
	}

	for _, mode := range []Mode{ModePlan, ModeAsk, ModeEdit} {
		for _, sandboxed := range []bool{false, true} {
			for _, tc := range calls {
				rs := tc.layers
				if rs == nil {
					rs = []Rules{rules}
				}
				c, err := New(mode, sandboxed, registry(t), root, rs...)
				if err != nil {
					t.Fatal(err)
				}
				w := tc.want[mode]
				if sandboxed {
					w.host = w.sandboxed
				}
				t.Run(tc.name, func(t *testing.T) {
					got := c.Check(call(tc.tool, tc.input))
					if got.Kind != w.host {
						t.Errorf("profile %s, sandboxed %v: Check = %v (%s), want %v",
							mode, sandboxed, got.Kind, got.Message(), w.host)
					}
					if got.Reason == "" {
						t.Error("empty reason")
					}
				})
			}
		}
	}
}
