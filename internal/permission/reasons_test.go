package permission

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestEchoExitStatusAllowed(t *testing.T) {
	cwd := t.TempDir()
	allowCmd := []Rules{{Allow: []string{"Bash(cmd)"}}}
	tests := []struct {
		name   string
		layers []Rules
		cmd    string
		alone  string // the same command without the echo
	}{
		{"exit status", allowCmd, `cmd; echo "exit=$?"`, "cmd"},
		{"exit status without rule", nil, `cmd; echo "exit=$?"`, "cmd"},
		{"special parameters", allowCmd, `cmd && echo "$# $$ $! $- $0"`, "cmd"},
		{"printf is not read-only either way", allowCmd, `cmd; printf "%s" "$?"`, `cmd; printf "%s" ok`},
		{"exit status alone", nil, `echo "$?"`, "echo ok"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(ModeDefault, registry(t), cwd, tc.layers...)
			if err != nil {
				t.Fatal(err)
			}
			got := c.Check(call("bash", bashCall(tc.cmd)))
			want := c.Check(call("bash", bashCall(tc.alone)))
			if got.Kind != want.Kind {
				t.Errorf("Check(%q) = %v (%s), want %v like %q", tc.cmd, got.Kind, got.Message(), want.Kind, tc.alone)
			}
		})
	}
}

func TestEchoOtherVarStillAsks(t *testing.T) {
	cwd := t.TempDir()
	tests := []struct {
		name string
		cmd  string
	}{
		{"home var", "echo $HOME/x"},
		{"quoted home var", `echo "$HOME/x"`},
		{"unquoted special parameter", "echo $?"},
		{"braced length", `echo "${#HOME}"`},
		{"default value", `echo "${?:-x}"`},
		{"command substitution", `echo "$(id)"`},
		{"special parameter outside echo", `cat "$?"`},
		{"special parameter as echo name", `"$?" hi`},
		{"redirect target", `echo x > "$?"`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(ModeDefault, registry(t), cwd)
			if err != nil {
				t.Fatal(err)
			}
			if got := c.Check(call("bash", bashCall(tc.cmd))); got.Kind != Ask {
				t.Errorf("Check(%q) = %v (%s), want ask", tc.cmd, got.Kind, got.Message())
			}
		})
	}
}

func TestDenialReasonNamesSubcommand(t *testing.T) {
	cwd, home := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	mustWrite(t, filepath.Join(cwd, "a.go"))
	tests := []struct {
		name   string
		layers []Rules
		cmd    string
		want   Kind
		parts  []string // all must appear in the message
	}{
		{"path outside root", nil, "ls && cat ~/x", Ask,
			[]string{`subcommand "cat ~/x": `, "outside the working directory"}},
		{"opaque command", []Rules{{Allow: []string{"Bash(sh *)"}}}, `sh -c "ls"`, Ask,
			[]string{`subcommand "sh -c ls`, "cannot be checked statically"}},
		{"bracket glob", nil, "ls && cat [ab]*", Ask,
			[]string{`glob "[ab]*": `, "complex glob"}},
		{"deny rule", []Rules{{Deny: []string{"Bash(git push *)"}}}, "ls; git push o", Deny,
			[]string{`subcommand "git push o": `, "denied by rule Bash(git push *)"}},
		{"no rule", nil, "go build", Ask,
			[]string{`subcommand "go build": `, "no rule allows this call"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(ModeDefault, registry(t), cwd, tc.layers...)
			if err != nil {
				t.Fatal(err)
			}
			got := c.Check(call("bash", bashCall(tc.cmd)))
			if got.Kind != tc.want {
				t.Fatalf("Check(%q) = %v (%s), want %v", tc.cmd, got.Kind, got.Message(), tc.want)
			}
			msg := got.Message()
			for _, p := range tc.parts {
				if !strings.Contains(msg, p) {
					t.Errorf("Message() = %q, want it to contain %q", msg, p)
				}
			}
			if strings.Contains(got.Reason, "subcommand") {
				t.Errorf("Reason = %q: the subcommand belongs in its own field", got.Reason)
			}
		})
	}
	t.Run("whole call at fault has no prefix", func(t *testing.T) {
		c, err := New(ModePlan, registry(t), cwd)
		if err != nil {
			t.Fatal(err)
		}
		got := c.Check(call("write", mustJSONPath(t, filepath.Join(cwd, "a.go"))))
		if got.Subcommand != "" || got.Glob != "" || got.Message() != got.Reason {
			t.Errorf("Check(write) = %+v, want a plain reason", got)
		}
	})
}

func TestProtectedPathReasonText(t *testing.T) {
	cwd := t.TempDir()
	protected := filepath.Join(cwd, ".git", "config")
	want := "protected path (" + protected + "): only a human can change it; allow rules do not apply"
	// An allow rule and bypass mode must not change the text either.
	allow := []Rules{{Allow: []string{"Write", "Bash(echo *)"}}}
	tests := []struct {
		name string
		mode Mode
		tool string
		in   string
	}{
		{"write tool", ModeDefault, "write", mustJSONPath(t, protected)},
		{"write tool with allow rule", ModeAcceptEdits, "write", mustJSONPath(t, protected)},
		{"write tool in bypass", ModeBypass, "write", mustJSONPath(t, protected)},
		{"bash redirect", ModeDefault, "bash", bashCall("echo x > .git/config")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(tc.mode, registry(t), cwd, allow...)
			if err != nil {
				t.Fatal(err)
			}
			got := c.Check(call(tc.tool, tc.in))
			if got.Kind == Allow {
				t.Fatalf("Check = allow (%s), want ask", got.Message())
			}
			if got.Reason != want {
				t.Errorf("Reason = %q, want %q", got.Reason, want)
			}
			if !strings.HasSuffix(got.Message(), want) {
				t.Errorf("Message() = %q, want it to end with %q", got.Message(), want)
			}
		})
	}
}

func mustJSONPath(t *testing.T, path string) string {
	t.Helper()
	s, err := jsonPath(path)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
