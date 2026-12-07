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
			c, err := New(ModeDefault, false, registry(t), cwd, tc.layers...)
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
			c, err := New(ModeDefault, false, registry(t), cwd)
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
			c, err := New(ModeDefault, false, registry(t), cwd, tc.layers...)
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
		c, err := New(ModePlan, false, registry(t), cwd)
		if err != nil {
			t.Fatal(err)
		}
		got := c.Check(call("write", mustJSONPath(t, filepath.Join(cwd, "a.go"))))
		if got.Subcommand != "" || got.Glob != "" || got.Message() != got.Reason {
			t.Errorf("Check(write) = %+v, want a plain reason", got)
		}
	})
}

// TestWriteModeDefaultReason checks the message the model gets for an edit or a
// write that no rule matches in the default mode: it must name the mode as the
// cause and warn against retrying through bash, which the engine would deny the
// same way. The plain "no rule allows this call" stays for every other tool.
func TestWriteModeDefaultReason(t *testing.T) {
	cwd := t.TempDir()
	const want = reasonNoEdits
	if want != "edits are not allowed in this permission mode; do not retry through bash, ask the user" {
		t.Fatalf("reasonNoEdits = %q, want the wording the model is told", want)
	}
	for _, name := range []string{"edit", "write"} {
		t.Run(name, func(t *testing.T) {
			c, err := New(ModeDefault, false, registry(t), cwd)
			if err != nil {
				t.Fatal(err)
			}
			got := c.Check(call(name, mustJSONPath(t, filepath.Join(cwd, "a.go"))))
			if got.Kind != Ask {
				t.Fatalf("Check(%s) = %v (%s), want ask", name, got.Kind, got.Message())
			}
			if got.Reason != want {
				t.Errorf("Check(%s) reason = %q, want %q", name, got.Reason, want)
			}
			if got.Message() != want {
				t.Errorf("Check(%s) message = %q, want %q", name, got.Message(), want)
			}
			if strings.Contains(got.Message(), reasonNoRule) {
				t.Errorf("Check(%s) = %q, want the edit hint instead of the plain mode default", name, got.Message())
			}
		})
	}

	t.Run("bash write redirect", func(t *testing.T) {
		c, err := New(ModeDefault, false, registry(t), cwd)
		if err != nil {
			t.Fatal(err)
		}
		got := c.Check(call("bash", bashCall("echo x > out.txt")))
		if got.Kind != Ask || !strings.Contains(got.Message(), want) {
			t.Errorf("Check(echo x > out.txt) = %v (%s), want ask with %q", got.Kind, got.Message(), want)
		}
	})

	t.Run("an allow rule still wins", func(t *testing.T) {
		c, err := New(ModeDefault, false, registry(t), cwd, Rules{Allow: []string{"Edit", "Write"}})
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"edit", "write"} {
			got := c.Check(call(name, mustJSONPath(t, filepath.Join(cwd, "a.go"))))
			if got.Kind != Allow {
				t.Errorf("Check(%s) = %v (%s), want the allow rule to decide it", name, got.Kind, got.Message())
			}
		}
	})

	t.Run("other tools keep the plain reason", func(t *testing.T) {
		c, err := New(ModeDefault, false, registry(t), cwd)
		if err != nil {
			t.Fatal(err)
		}
		got := c.Check(call("bash", bashCall("go build")))
		if got.Kind != Ask || got.Reason != reasonNoRule {
			t.Errorf("Check(go build) = %v (%q), want ask with %q", got.Kind, got.Reason, reasonNoRule)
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
			c, err := New(tc.mode, false, registry(t), cwd, allow...)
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

// TestCdReasonSaysWhatToDo checks the message the model gets when a file
// operation follows a cd: the ask is a security boundary, so it stays, but the
// reason must tell the model the way out (run the operation on its own, with a
// path relative to the working directory) instead of looking like a dead end.
// The hint belongs to the cd path only: a plain operation, and a read-only one
// after cd, are still allowed in acceptEdits.
func TestCdReasonSaysWhatToDo(t *testing.T) {
	cwd := t.TempDir()
	mustWrite(t, filepath.Join(cwd, "sub", "ok.txt"))
	tests := []struct {
		name       string
		cmd        string
		want       Kind
		wantReason string   // Reason, when the case is expected to carry the hint
		parts      []string // all must appear in the message
	}{
		{"delete after cd", "cd sub && rm ok.txt", Ask, reasonCd,
			[]string{"relative to the working directory", `subcommand "rm ok.txt"`}},
		{"mkdir after cd with a semicolon", "cd sub; mkdir d", Ask, reasonCd, nil},
		{"plain delete without cd", "rm sub/ok.txt", Allow, "", nil},
		{"read-only after cd", "cd sub && ls", Allow, "", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(ModeAcceptEdits, false, registry(t), cwd)
			if err != nil {
				t.Fatal(err)
			}
			got := c.Check(call("bash", bashCall(tc.cmd)))
			if got.Kind != tc.want {
				t.Fatalf("Check(%q) = %v (%s), want %v", tc.cmd, got.Kind, got.Message(), tc.want)
			}
			if tc.wantReason != "" && got.Reason != tc.wantReason {
				t.Errorf("Reason = %q, want %q", got.Reason, tc.wantReason)
			}
			for _, p := range tc.parts {
				if !strings.Contains(got.Message(), p) {
					t.Errorf("Message() = %q, want it to contain %q", got.Message(), p)
				}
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
