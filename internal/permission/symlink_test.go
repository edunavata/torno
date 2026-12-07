package permission

import (
	"os"
	"path/filepath"
	"testing"
)

// After a read-only cd, relative paths are also checked against the cd target.
func TestCheckAfterCd(t *testing.T) {
	cwd, outside := t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(outside, "target"))
	mustWrite(t, filepath.Join(cwd, "x"))
	if err := os.MkdirAll(filepath.Join(cwd, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "target"), filepath.Join(cwd, "sub", "link")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	allowEcho := []Rules{{Allow: []string{"Bash(echo *)"}}}
	tests := []struct {
		name   string
		mode   Mode
		layers []Rules
		cmd    string
		want   Kind
	}{
		{"read through symlink in cd target asks", ModeDefault, nil, "cd sub && cat link", Ask},
		{"write through symlink in cd target asks", ModeAcceptEdits, allowEcho, "cd sub && echo x > link", Ask},
		{"read through symlink after subshell cd asks", ModeDefault, nil, "(cd sub); cat link", Ask},
		{"path scoped deny Read in cd target", ModeDefault, []Rules{{Deny: []string{"Read(secret/*.pem)"}}}, "cd secret && cat a.pem", Deny},
		{"plain file after subshell cd allowed", ModeDefault, nil, "(cd sub) && cat x", Allow},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(tc.mode, false, registry(t), cwd, tc.layers...)
			if err != nil {
				t.Fatal(err)
			}
			if got := c.Check(call("bash", bashCall(tc.cmd))); got.Kind != tc.want {
				t.Errorf("Check(%q) = %v (%s), want %v", tc.cmd, got.Kind, got.Reason, tc.want)
			}
		})
	}
}

func mustWrite(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustLink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func TestCheckSymlinks(t *testing.T) {
	cwd, outside := t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(cwd, ".git", "HEAD"))
	mustWrite(t, filepath.Join(cwd, "AGENTS.md"))
	mustWrite(t, filepath.Join(cwd, "CLAUDE.md"))
	mustWrite(t, filepath.Join(cwd, ".envrc"))
	mustWrite(t, filepath.Join(cwd, ".github", "workflows", "ci.yml"))
	mustWrite(t, filepath.Join(cwd, ".vscode", "settings.json"))
	mustWrite(t, filepath.Join(cwd, "ok.txt"))
	mustWrite(t, filepath.Join(outside, "secret"))
	mustLink(t, filepath.Join(cwd, ".git"), filepath.Join(cwd, "link-git"))
	mustLink(t, filepath.Join(cwd, "AGENTS.md"), filepath.Join(cwd, "link-agents"))
	mustLink(t, filepath.Join(cwd, "CLAUDE.md"), filepath.Join(cwd, "link-claude"))
	mustLink(t, filepath.Join(cwd, ".envrc"), filepath.Join(cwd, "link-envrc"))
	mustLink(t, filepath.Join(cwd, ".github", "workflows"), filepath.Join(cwd, "link-wf"))
	mustLink(t, filepath.Join(cwd, ".vscode"), filepath.Join(cwd, "link-vscode"))
	mustLink(t, outside, filepath.Join(cwd, "out"))
	mustLink(t, "ok.txt", filepath.Join(cwd, "link-ok"))
	mustLink(t, filepath.Join(cwd, ".git", "newfile"), filepath.Join(cwd, "dangling"))
	mustLink(t, "loop", filepath.Join(cwd, "loop"))

	tests := []struct {
		name string
		tool string
		path string
		want Kind
	}{
		{"plain edit inside", "edit", "ok.txt", Allow},
		{"new file, missing parent dir", "edit", "sub/new.go", Allow},
		{"link to a file inside", "edit", "link-ok", Allow},
		{"write through link to .git", "write", "link-git/HEAD", Ask},
		{"write through link to AGENTS.md", "write", "link-agents", Ask},
		{"read through link to AGENTS.md is fine", "read", "link-agents", Allow},
		{"write through link to CLAUDE.md", "edit", "link-claude", Ask},
		{"write through link to .envrc", "write", "link-envrc", Ask},
		{"write through link to .github/workflows", "write", "link-wf/ci.yml", Ask},
		{"write through link to .vscode", "write", "link-vscode/settings.json", Ask},
		{"new file through link to .git", "write", "link-git/new", Ask},
		{"dangling link into .git", "write", "dangling", Ask},
		{"read through link to outside", "read", "out/secret", Ask},
		{"new file through link to outside", "write", "out/new.txt", Ask},
		{"edit file through link to outside", "edit", "out/secret", Ask},
		{"read through link to .git is fine", "read", "link-git/HEAD", Allow},
		{"link loop does not hang", "edit", "loop", Allow},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(ModeAcceptEdits, false, registry(t), cwd)
			if err != nil {
				t.Fatal(err)
			}
			in, _ := jsonPath(tc.path)
			got := c.Check(call(tc.tool, in))
			if got.Kind != tc.want {
				t.Errorf("Check = %v (%s), want %v", got.Kind, got.Reason, tc.want)
			}
		})
	}
}

func TestRelativeRulesNormalized(t *testing.T) {
	t.Setenv("HOME", "/home/u")
	rules := []Rules{{Allow: []string{"Edit(src/**)", "Read(~/notes/*)", "Write(/abs/**)", "Bash(src/run *)"}}}
	tests := []struct {
		name string
		tool string
		in   string
		want Kind
	}{
		{"relative rule, relative key", "edit", "src/a/b.go", Allow},
		{"relative rule, absolute key", "edit", "/work/src/a/b.go", Allow},
		{"relative rule, other dir", "edit", "lib/b.go", Ask},
		{"relative rule does not match outside root", "edit", "/other/src/b.go", Ask},
		{"tilde rule", "read", "/home/u/notes/a.md", Allow},
		{"tilde rule other dir", "read", "/home/u/other", Ask},
		{"absolute rule kept", "write", "/abs/x", Allow},
		{"absolute rule, other path", "write", "/abs2/x", Ask},
		{"bash pattern untouched", "bash", "", Allow},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(ModeDefault, false, registry(t), root, rules...)
			if err != nil {
				t.Fatal(err)
			}
			in := ""
			if tc.tool == "bash" {
				in = bashCall("src/run x")
			} else {
				in, _ = jsonPath(tc.in)
			}
			if got := c.Check(call(tc.tool, in)); got.Kind != tc.want {
				t.Errorf("Check = %v (%s), want %v", got.Kind, got.Reason, tc.want)
			}
		})
	}
}

func TestBashReadOnlyThroughSymlink(t *testing.T) {
	cwd, home := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	mustWrite(t, filepath.Join(home, ".ssh", "id"))
	mustWrite(t, filepath.Join(cwd, "ok.txt"))
	mustWrite(t, filepath.Join(cwd, "AGENTS.md"))
	mustLink(t, filepath.Join(home, ".ssh"), filepath.Join(cwd, "keys"))
	mustLink(t, home, filepath.Join(cwd, "home"))
	mustLink(t, filepath.Join(cwd, "AGENTS.md"), filepath.Join(cwd, "link-agents"))
	deny := Rules{Deny: []string{"Read(~/.ssh/**)"}}
	tests := []struct {
		name  string
		rules []Rules
		cmd   string
		want  Kind
	}{
		{"link to ~/.ssh with deny", []Rules{deny}, "cat keys/id", Deny},
		{"link to ~ with deny", []Rules{deny}, "cat home/.ssh/id", Deny},
		{"glob hitting link to ~/.ssh with deny", []Rules{deny}, "cat k*/id", Deny},
		{"link to ~/.ssh without deny asks", nil, "cat keys/id", Ask},
		{"glob hitting link to ~/.ssh asks", nil, "cat k*/id", Ask},
		{"redirect through link to AGENTS.md asks", []Rules{{Allow: []string{"Bash(echo *)"}}}, "echo x > link-agents", Ask},
		{"plain file inside", []Rules{deny}, "cat ok.txt", Allow},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(ModeDefault, false, registry(t), cwd, tc.rules...)
			if err != nil {
				t.Fatal(err)
			}
			if got := c.Check(call("bash", bashCall(tc.cmd))); got.Kind != tc.want {
				t.Errorf("Check = %v (%s), want %v", got.Kind, got.Reason, tc.want)
			}
		})
	}
}
