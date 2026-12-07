package permission

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// addDirChecker builds a Checker rooted at cwd with dirs as --add-dir values.
func addDirChecker(t *testing.T, mode Mode, cwd string, layers []Rules, dirs ...string) *Checker {
	t.Helper()
	c, err := New(mode, false, registry(t), cwd, layers...)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.AddReadDirs(dirs...); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestResolveReadDir(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "home")
	refs := filepath.Join(base, "refs")
	file := filepath.Join(base, "file")
	link := filepath.Join(base, "link")
	for _, dir := range []string{home, refs, filepath.Join(home, "x")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(t, file)
	if err := os.Symlink(refs, link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	t.Setenv("HOME", home)
	t.Chdir(base)

	tests := []struct {
		name    string
		dir     string
		want    string
		wantErr string
	}{
		{"relative", "refs", refs, ""},
		{"home shorthand", "~/x", filepath.Join(home, "x"), ""},
		{"tilde alone", "~", home, ""},
		{"link to a directory", link, refs, ""},
		{"absolute", refs, refs, ""},
		{"missing", filepath.Join(base, "nope"), "", "no such directory"},
		{"missing shorthand", "~/nope", "", "no such directory"},
		{"a file", file, "", "not a directory"},
		{"root", "/", "", "the filesystem root is not allowed"},
		{"another user's home", "~user", "", "no such directory"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ResolveReadDir(tt.dir)
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("ResolveReadDir(%q) = %q, %v; want error %q", tt.dir, got, err, tt.wantErr)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Errorf("ResolveReadDir(%q) = %q, %v; want %q", tt.dir, got, err, tt.want)
			}
		})
	}
}

func TestAddDirReadTools(t *testing.T) {
	cwd, add, other := t.TempDir(), t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(add, "f.go"))
	mustWrite(t, filepath.Join(other, "f.go"))
	tests := []struct {
		name string
		mode Mode
		tool string
		path string
		want Kind
	}{
		{"read inside", ModeDefault, "read", filepath.Join(add, "f.go"), Allow},
		{"read inside acceptEdits", ModeAcceptEdits, "read", filepath.Join(add, "f.go"), Allow},
		{"read inside plan", ModePlan, "read", filepath.Join(add, "f.go"), Allow},
		{"read a directory", ModeDefault, "read", add, Allow},
		{"glob inside", ModeDefault, "glob", add, Allow},
		{"glob inside plan", ModePlan, "glob", add, Allow},
		{"grep inside", ModeDefault, "grep", filepath.Join(add, "f.go"), Allow},
		{"grep inside acceptEdits", ModeAcceptEdits, "grep", add, Allow},
		{"read outside every add-dir", ModeDefault, "read", filepath.Join(other, "f.go"), Ask},
		{"glob outside every add-dir", ModeDefault, "glob", other, Ask},
		{"grep outside every add-dir", ModeDefault, "grep", filepath.Join(other, "f.go"), Ask},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := addDirChecker(t, tt.mode, cwd, nil, add)
			in, err := jsonPath(tt.path)
			if err != nil {
				t.Fatal(err)
			}
			got := c.Check(call(tt.tool, in))
			if got.Kind != tt.want {
				t.Errorf("Check(%s %s) = %v (%s), want %v", tt.tool, tt.path, got.Kind, got.Reason, tt.want)
			}
			if tt.want == Allow && !strings.Contains(got.Reason, "--add-dir "+add) {
				t.Errorf("reason = %q, want the add-dir named", got.Reason)
			}
		})
	}
}

func TestAddDirNeverWrites(t *testing.T) {
	cwd, add := t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(add, "f"))
	tests := []struct {
		name string
		mode Mode
		tool string
		in   string
	}{
		{"edit default", ModeDefault, "edit", `{"path":"` + filepath.Join(add, "f") + `"}`},
		{"edit acceptEdits", ModeAcceptEdits, "edit", `{"path":"` + filepath.Join(add, "f") + `"}`},
		{"write default", ModeDefault, "write", `{"path":"` + filepath.Join(add, "new") + `"}`},
		{"write acceptEdits", ModeAcceptEdits, "write", `{"path":"` + filepath.Join(add, "new") + `"}`},
		{"write redirect", ModeDefault, "bash", bashCall("echo x > " + filepath.Join(add, "f"))},
		{"rm", ModeDefault, "bash", bashCall("rm " + filepath.Join(add, "f"))},
		{"cp into the working directory", ModeDefault, "bash", bashCall("cp " + filepath.Join(add, "f") + " .")},
		{"touch", ModeDefault, "bash", bashCall("touch " + filepath.Join(add, "new"))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := addDirChecker(t, tt.mode, cwd, nil, add)
			if got := c.Check(call(tt.tool, tt.in)); got.Kind != Ask {
				t.Errorf("Check = %v (%s), want Ask", got.Kind, got.Reason)
			}
		})
	}
}

func TestAddDirSymlinkEscape(t *testing.T) {
	cwd, add, outside, realAdd := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(add, "ok"))
	mustWrite(t, filepath.Join(outside, "secret"))
	mustWrite(t, filepath.Join(realAdd, "f"))
	mustLink(t, filepath.Join(outside, "secret"), filepath.Join(add, "link"))
	mustLink(t, outside, filepath.Join(add, "out"))
	mustWrite(t, filepath.Join(add, "..", "other"))
	linkedAdd := filepath.Join(t.TempDir(), "linked-add")
	mustLink(t, realAdd, linkedAdd)

	tests := []struct {
		name string
		dir  string
		tool string
		in   string
		want Kind
	}{
		{"read a link out of the add-dir", add, "read", `{"path":"` + filepath.Join(add, "link") + `"}`, Ask},
		{"cat a link out of the add-dir", add, "bash", bashCall("cat " + filepath.Join(add, "link")), Ask},
		{"cat through a link out of the add-dir", add, "bash", bashCall("cat " + filepath.Join(add, "out", "secret")), Ask},
		{"a .. that leaves the add-dir", add, "bash", bashCall("cat " + filepath.Join(add, "..", "other")), Ask},
		{"read a .. that leaves the add-dir", add, "read", `{"path":"` + filepath.Join(add, "..", "other") + `"}`, Ask},
		{"an add-dir given as a link", linkedAdd, "read", `{"path":"` + filepath.Join(realAdd, "f") + `"}`, Allow},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := addDirChecker(t, ModeDefault, cwd, nil, tt.dir)
			if got := c.Check(call(tt.tool, tt.in)); got.Kind != tt.want {
				t.Errorf("Check = %v (%s), want %v", got.Kind, got.Reason, tt.want)
			}
		})
	}
}

func TestAddDirSiblingPrefix(t *testing.T) {
	base := t.TempDir()
	add := filepath.Join(base, "a")
	sibling := filepath.Join(base, "ab")
	mustWrite(t, filepath.Join(add, "f"))
	mustWrite(t, filepath.Join(sibling, "f"))
	c := addDirChecker(t, ModeDefault, t.TempDir(), nil, add)
	in, _ := jsonPath(filepath.Join(sibling, "f"))
	if got := c.Check(call("read", in)); got.Kind != Ask {
		t.Errorf("read of a sibling prefix = %v (%s), want Ask", got.Kind, got.Reason)
	}
	if got := c.Check(call("bash", bashCall("cat "+filepath.Join(sibling, "f")))); got.Kind != Ask {
		t.Errorf("cat of a sibling prefix = %v (%s), want Ask", got.Kind, got.Reason)
	}
}

func TestAddDirDenyWins(t *testing.T) {
	cwd, add := t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(add, "f"))
	mustWrite(t, filepath.Join(add, "secret", "x"))
	tests := []struct {
		name  string
		mode  Mode
		rules []Rules
		tool  string
		in    string
		want  Kind
		why   string
	}{
		{"deny under the add-dir", ModeDefault,
			[]Rules{{Deny: []string{"Read(" + filepath.Join(add, "secret") + "/**)"}}},
			"read", `{"path":"` + filepath.Join(add, "secret", "x") + `"}`, Deny, ""},
		{"deny under the add-dir in bypass", ModeBypass,
			[]Rules{{Deny: []string{"Read(" + filepath.Join(add, "secret") + "/**)"}}},
			"read", `{"path":"` + filepath.Join(add, "secret", "x") + `"}`, Deny, ""},
		{"deny on the path bash reads", ModeDefault,
			[]Rules{{Deny: []string{"Read(" + filepath.Join(add, "secret") + "/**)"}}},
			"bash", bashCall("cat " + filepath.Join(add, "secret", "x")), Deny, ""},
		{"ask rule wins over the add-dir allow", ModeDefault,
			[]Rules{{Ask: []string{"Read(" + add + "/**)"}}},
			"read", `{"path":"` + filepath.Join(add, "f") + `"}`, Ask, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := addDirChecker(t, tt.mode, cwd, tt.rules, add)
			got := c.Check(call(tt.tool, tt.in))
			if got.Kind != tt.want {
				t.Errorf("Check = %v (%s), want %v", got.Kind, got.Reason, tt.want)
			}
			if tt.why != "" && !strings.Contains(got.Reason, tt.why) {
				t.Errorf("reason = %q, want %q", got.Reason, tt.why)
			}
		})
	}
}

func TestAddDirDenyOnAResolvedLink(t *testing.T) {
	cwd, add, outside := t.TempDir(), t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(outside, "passwd"))
	link := filepath.Join(add, "etc")
	if err := os.Symlink(outside, link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	rules := []Rules{{Deny: []string{"Read(" + outside + "/**)"}}}
	c := addDirChecker(t, ModeDefault, cwd, rules, add)
	in, _ := jsonPath(filepath.Join(link, "passwd"))
	if got := c.Check(call("read", in)); got.Kind != Deny {
		t.Errorf("read of a link into a denied path = %v (%s), want Deny", got.Kind, got.Reason)
	}
	if got := c.Check(call("bash", bashCall("cat "+filepath.Join(link, "passwd")))); got.Kind != Deny {
		t.Errorf("cat of a link into a denied path = %v (%s), want Deny", got.Kind, got.Reason)
	}
}

func TestAddDirProtectedSegments(t *testing.T) {
	cwd, add := t.TempDir(), t.TempDir()
	for _, p := range []string{filepath.Join(add, ".git", "config"), filepath.Join(add, ".envrc")} {
		mustWrite(t, p)
	}
	tests := []struct {
		name string
		in   string
	}{
		{"read .git/config", `{"path":"` + filepath.Join(add, ".git", "config") + `"}`},
		{"read .envrc", `{"path":"` + filepath.Join(add, ".envrc") + `"}`},
		{"cat .git/config", bashCall("cat " + filepath.Join(add, ".git", "config"))},
		{"cat .envrc", bashCall("cat " + filepath.Join(add, ".envrc"))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := addDirChecker(t, ModeDefault, cwd, nil, add)
			tool := "read"
			if strings.HasPrefix(tt.in, `{"command"`) {
				tool = "bash"
			}
			got := c.Check(call(tool, tt.in))
			if got.Kind != Ask || !strings.Contains(got.Reason, "protected path under --add-dir") {
				t.Errorf("Check = %v (%s), want Ask with the protected add-dir reason", got.Kind, got.Reason)
			}
		})
	}
}

func TestAddDirBashReadOnly(t *testing.T) {
	cwd, add, other := t.TempDir(), t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(add, "f"))
	mustWrite(t, filepath.Join(add, "a.go"))
	mustWrite(t, filepath.Join(other, "f"))
	tests := []struct {
		name string
		cmd  string
		want Kind
	}{
		{"cat", "cat " + filepath.Join(add, "f"), Allow},
		{"ls", "ls " + add, Allow},
		{"head -n", "head -n 5 " + filepath.Join(add, "f"), Allow},
		{"wc -l", "wc -l " + filepath.Join(add, "f"), Allow},
		{"grep recursive with a pattern", "grep -rn x " + add, Allow},
		{"rg", "rg x " + add, Allow},
		{"find", "find " + add + " -name '*.go'", Allow},
		{"sed print", "sed -n 1,5p " + filepath.Join(add, "f"), Allow},
		{"input redirect", "cat < " + filepath.Join(add, "f"), Allow},
		{"cd then a relative path", "cd " + add + " && cat f", Allow},
		{"cat outside every add-dir", "cat " + filepath.Join(other, "f"), Ask},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := addDirChecker(t, ModeDefault, cwd, nil, add)
			if got := c.Check(call("bash", bashCall(tt.cmd))); got.Kind != tt.want {
				t.Errorf("Check(%q) = %v (%s), want %v", tt.cmd, got.Kind, got.Reason, tt.want)
			}
		})
	}
}

func TestAddDirBashNotReadOnly(t *testing.T) {
	cwd, add, other := t.TempDir(), t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(add, "f"))
	mustWrite(t, filepath.Join(other, "passwd"))
	tests := []struct {
		name string
		cmd  string
	}{
		{"find -delete", "find " + add + " -delete"},
		{"sed -i", "sed -i s/a/b/ " + filepath.Join(add, "f")},
		{"write redirect", "cat " + filepath.Join(add, "f") + " > out"},
		{"link made earlier", "ln -s " + filepath.Join(other, "passwd") + " x && cat " + filepath.Join(add, "x")},
		{"sh -c", "sh -c 'cat " + filepath.Join(add, "f") + "'"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := addDirChecker(t, ModeDefault, cwd, nil, add)
			if got := c.Check(call("bash", bashCall(tt.cmd))); got.Kind != Ask {
				t.Errorf("Check(%q) = %v (%s), want Ask", tt.cmd, got.Kind, got.Reason)
			}
		})
	}
}

func TestAddDirFollowFlagsAsk(t *testing.T) {
	cwd, add := t.TempDir(), t.TempDir()
	for _, p := range []string{filepath.Join(add, "f"), filepath.Join(add, "a"), filepath.Join(add, "b")} {
		mustWrite(t, p)
	}
	tests := []struct {
		name string
		cmd  string
		want Kind
	}{
		{"grep -R", "grep -R x " + add, Ask},
		{"rg -L", "rg -L x " + add, Ask},
		{"rg --follow", "rg --follow x " + add, Ask},
		{"find -L", "find -L " + add, Ask},
		{"find -follow", "find " + add + " -follow", Ask},
		{"diff -r", "diff -r " + filepath.Join(add, "a") + " " + filepath.Join(add, "b"), Ask},
		{"grep -r without following", "grep -r x " + add, Allow},
		{"diff of two files without following", "diff " + filepath.Join(add, "a") + " " + filepath.Join(add, "b"), Allow},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := addDirChecker(t, ModeDefault, cwd, nil, add)
			if got := c.Check(call("bash", bashCall(tt.cmd))); got.Kind != tt.want {
				t.Errorf("Check(%q) = %v (%s), want %v", tt.cmd, got.Kind, got.Reason, tt.want)
			}
		})
	}
}

func TestAddDirGitAndGoAsk(t *testing.T) {
	cwd, add := t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(add, "f"))
	rules := []Rules{{Allow: []string{"Bash(git *)", "Bash(go *)"}}}
	tests := []struct {
		name string
		cmd  string
	}{
		{"git -C", "git -C " + add + " log"},
		{"git -C attached", "git -C" + add + " log"},
		{"git after a cd", "cd " + add + " && git status"},
		{"git log of a path", "git log " + filepath.Join(add, "f")},
		{"go list", "go list " + add},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := addDirChecker(t, ModeDefault, cwd, rules, add)
			got := c.Check(call("bash", bashCall(tt.cmd)))
			if got.Kind != Ask || !strings.Contains(got.Reason, "git and go do not run in --add-dir paths") {
				t.Errorf("Check(%q) = %v (%s), want Ask with the git/go reason", tt.cmd, got.Kind, got.Reason)
			}
		})
	}
}
