package permission

import (
	"os"
	"path/filepath"
	"testing"
)

type fileOpCase struct {
	name   string
	layers []Rules
	cmd    string
	want   Kind
}

// checkFileOps runs every case against a fresh Checker in mode.
func checkFileOps(t *testing.T, cwd string, mode Mode, cases []fileOpCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(mode, false, registry(t), cwd, tc.layers...)
			if err != nil {
				t.Fatal(err)
			}
			if got := c.Check(call("bash", bashCall(tc.cmd))); got.Kind != tc.want {
				t.Errorf("Check(%q) = %v (%s), want %v", tc.cmd, got.Kind, got.Reason, tc.want)
			}
		})
	}
}

// In acceptEdits a plain file operation on paths inside the working directory
// runs without prompting, exactly like an edit or a write. "Plain" is narrow:
// a recursive flag, a glob or a wrapper keeps the bash decision instead (see
// TestFileOpsReviewBypasses).
func TestFileOpsAcceptEdits(t *testing.T) {
	cwd := t.TempDir()
	mustWrite(t, filepath.Join(cwd, "x.go"))
	mustWrite(t, filepath.Join(cwd, "a"))
	if err := os.MkdirAll(filepath.Join(cwd, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	checkFileOps(t, cwd, ModeAcceptEdits, []fileOpCase{
		{"rm a file", nil, "rm x.go", Allow},
		{"rm a file with a flag", nil, "rm -f x.go", Allow},
		{"mv source and destination", nil, "mv a b", Allow},
		{"cp source and destination", nil, "cp a b", Allow},
		{"cp into a directory", nil, "cp a sub", Allow},
		{"mkdir", nil, "mkdir d", Allow},
		{"mkdir -p", nil, "mkdir -p d/e", Allow},
		{"touch", nil, "touch t", Allow},
		{"chain of file operations", nil, "mkdir -p d/e && touch d/e/f && rm -f d/e/f", Allow},
	})
}

// Any path outside the working directory makes the whole command ask.
func TestFileOpsOutsideRoot(t *testing.T) {
	cwd, outside := t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(outside, "x"))
	mustWrite(t, filepath.Join(cwd, "a"))
	abs := filepath.Join(outside, "x")
	checkFileOps(t, cwd, ModeAcceptEdits, []fileOpCase{
		{"rm dotdot", nil, "rm ../x", Ask},
		{"rm absolute", nil, "rm " + abs, Ask},
		{"rm a glob outside", nil, "rm -rf /*", Ask},
		{"allow rule does not reach outside the root", []Rules{{Allow: []string{"Bash(rm *)"}}}, "rm " + abs, Ask},
		{"mv outside source", nil, "mv " + abs + " b", Ask},
		{"cp outside destination", nil, "cp a " + abs, Ask},
		{"mkdir outside", nil, "mkdir " + outside + "/d", Ask},
		{"touch after cd outside", nil, "cd " + outside + " && touch f", Ask},
	})
}

// A protected path asks like a write to it, even in acceptEdits and even with an
// allow rule for the command; an explicit deny wins.
func TestFileOpsProtected(t *testing.T) {
	cwd := t.TempDir()
	mustWrite(t, filepath.Join(cwd, ".git", "config"))
	mustWrite(t, filepath.Join(cwd, "AGENTS.md"))
	checkFileOps(t, cwd, ModeAcceptEdits, []fileOpCase{
		{"rm in .git", nil, "rm .git/config", Ask},
		{"rm .git", nil, "rm -rf .git", Ask},
		{"mv AGENTS.md", nil, "mv AGENTS.md x", Ask},
		{"touch .torno", nil, "touch .torno/config.toml", Ask},
		{"mkdir .github/workflows", nil, "mkdir .github/workflows", Ask},
		{"allow rule does not unlock a protected path", []Rules{{Allow: []string{"Bash(rm *)"}}}, "rm .git/config", Ask},
		{"deny rule wins", []Rules{{Deny: []string{"Write(.env)"}}}, "rm .env", Deny},
	})
}

// A target that cannot be resolved to a path inside the root asks: a variable, a
// substitution, another user's home, or a glob that matches nothing.
func TestFileOpsDynamic(t *testing.T) {
	cwd := t.TempDir()
	mustWrite(t, filepath.Join(cwd, "x.go"))
	checkFileOps(t, cwd, ModeAcceptEdits, []fileOpCase{
		{"rm a variable", nil, "rm $F", Ask},
		{"rm a command substitution", nil, "rm $(pwd)/x", Ask},
		{"rm a backtick substitution", nil, "rm `pwd`/x", Ask},
		{"rm a glob matching nothing", nil, "rm *.tmp", Ask},
		{"mv a variable destination", nil, "mv x.go $D", Ask},
		{"touch another user's home", nil, "touch ~other/x", Ask},
		{"rm a literal path", nil, "rm x.go", Allow},
	})
}

// The T52 security review: a bash file operation only gets the file-op Allow
// when the engine can read it — a bare command word, plain literal paths, no
// recursive or dereferencing flag — and when no earlier command of the line can
// have changed what one of its paths means. Every case below was allowed in
// acceptEdits before the review.
func TestFileOpsReviewBypasses(t *testing.T) {
	cwd, outside := t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(cwd, "secret"))
	mustWrite(t, filepath.Join(cwd, "a"))
	mustWrite(t, filepath.Join(cwd, "x"))
	mustWrite(t, filepath.Join(cwd, "passwd"))
	mustWrite(t, filepath.Join(cwd, "payload"))
	mustWrite(t, filepath.Join(cwd, "dir", "file"))
	mustWrite(t, filepath.Join(cwd, "sub", "keep"))
	mustWrite(t, filepath.Join(outside, "secret"))
	mustLink(t, outside, filepath.Join(cwd, "out"))
	mustLink(t, filepath.Join(outside, "secret"), filepath.Join(cwd, "-"))
	mustLink(t, filepath.Join(outside, "secret"), filepath.Join(cwd, "sub", "payload"))
	mustLink(t, filepath.Join(outside, "secret"), filepath.Join(cwd, "dir", "link"))
	checkFileOps(t, cwd, ModeAcceptEdits, []fileOpCase{
		// The text says one path, the shell writes another.
		{"rm out/../secret", nil, "rm out/../secret", Ask},
		{"rm {a,/etc/passwd}", nil, "rm {a,/etc/passwd}", Ask},
		{"rm -rf [", nil, "rm -rf [", Ask},
		// The command word is not the bare operation.
		{"env -C/etc rm passwd", nil, "env -C/etc rm passwd", Ask},
		{"PATH=. rm x", nil, "PATH=. rm x", Ask},
		{"./rm x", nil, "./rm x", Ask},
		{"command rm x", nil, "command rm x", Ask},
		{"nice rm x", nil, "nice rm x", Ask},
		{"timeout 5 rm x", nil, "timeout 5 rm x", Ask},
		{"xargs rm", nil, "xargs rm", Ask},
		{`sh -c "rm x"`, nil, `sh -c "rm x"`, Ask},
		// A recursive or dereferencing flag writes more than the paths given.
		{"rm -rf sub", nil, "rm -rf sub", Ask},
		{"rm --recursive sub", nil, "rm --recursive sub", Ask},
		{"rm abbreviated recursive flag", nil, "rm --rec sub", Ask},
		{"cp -rL sub dst", nil, "cp -rL sub dst", Ask},
		{"cp abbreviated recursive flag", nil, "cp --rec sub dst", Ask},
		{"cp abbreviated archive flag", nil, "cp --arch sub dst", Ask},
		{"cp abbreviated dereference flag", nil, "cp --derefer payload dst", Ask},
		{"cp -a is recursive", nil, "cp -a sub dst", Ask},
		{"cp --archive is recursive", nil, "cp --archive sub dst", Ask},
		{"cp -L payload dst", nil, "cp -L payload dst", Ask},
		// A directory destination hides where a source lands.
		{"cp payload sub where sub/payload is a link outside", nil, "cp payload sub", Ask},
		{"standalone dash source is checked", nil, "cp - dst", Ask},
		{"mv payload sub where sub/payload is a link outside", nil, "mv payload sub", Ask},
		{"target directory value beginning with a dash is checked", nil, "mkdir -- - && cp -t -/../.. a", Ask},
		{"abbreviated target directory value is checked", nil, "mkdir -- - && cp --target-d -/../.. a", Ask},
		// An earlier command of the line may leave a link behind.
		{"mv dir newdir && cat newdir/link", nil, "mv dir newdir && cat newdir/link", Ask},
	})
}

// A recursive rm needs a target, and never the working directory itself: that
// would remove everything the run owns. The recursion alone also keeps the bash
// decision, so a recursive rm inside the root asks (TestFileOpsReviewBypasses).
func TestFileOpsRoot(t *testing.T) {
	cwd := t.TempDir()
	mustWrite(t, filepath.Join(cwd, "x.go"))
	checkFileOps(t, cwd, ModeAcceptEdits, []fileOpCase{
		{"rm -rf without a path", nil, "rm -rf", Ask},
		{"rm -r without a path", nil, "rm -r", Ask},
		{"rm without arguments", nil, "rm", Ask},
		{"rm -rf the working directory", nil, "rm -rf .", Ask},
		{"rm -rf the working directory by path", nil, "rm -rf " + cwd, Ask},
		{"rm -rf ..", nil, "rm -rf ..", Ask},
		{"rm -rf inside the working directory", nil, "rm -rf x.go", Ask},
		{"rm a file inside the working directory", nil, "rm x.go", Allow},
	})
}

// The default mode is unchanged: a file operation is a write, so it asks.
func TestFileOpsDefaultMode(t *testing.T) {
	cwd := t.TempDir()
	mustWrite(t, filepath.Join(cwd, "x.go"))
	mustWrite(t, filepath.Join(cwd, "a"))
	checkFileOps(t, cwd, ModeDefault, []fileOpCase{
		{"rm", nil, "rm x.go", Ask},
		{"mv", nil, "mv a b", Ask},
		{"cp", nil, "cp a b", Ask},
		{"mkdir", nil, "mkdir d", Ask},
		{"touch", nil, "touch t", Ask},
		{"write allow rule allows the operation", []Rules{{Allow: []string{"Write(**)"}}}, "rm x.go", Allow},
	})
}

func TestFileOpsDefaultModeExplicitAllowKept(t *testing.T) {
	cwd, outside := t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(cwd, "x.go"))
	mustWrite(t, filepath.Join(outside, "secret"))
	allowRm := []Rules{{Allow: []string{"Bash(rm *)"}}}
	checkFileOps(t, cwd, ModeDefault, []fileOpCase{
		{"explicit Bash allow keeps rm inside the root allowed", allowRm, "rm x.go", Allow},
		{"explicit Bash allow still asks outside the root", allowRm, "rm " + filepath.Join(outside, "secret"), Ask},
		{"explicit Bash allow still asks for protected paths", allowRm, "rm .git/config", Ask},
	})
}

// A symlink is resolved before deciding: a link leaving the root asks, a link to
// a path inside it does not.
func TestFileOpsSymlink(t *testing.T) {
	cwd, outside := t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(cwd, "ok.txt"))
	mustWrite(t, filepath.Join(outside, "secret"))
	if err := os.Symlink(outside, filepath.Join(cwd, "out")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	mustLink(t, "ok.txt", filepath.Join(cwd, "link-ok"))
	checkFileOps(t, cwd, ModeAcceptEdits, []fileOpCase{
		{"rm through a link to outside", nil, "rm out/secret", Ask},
		{"rm the link to outside", nil, "rm out", Ask},
		{"rm -rf the link to outside", nil, "rm -rf out", Ask},
		{"mv into a link to outside", nil, "mv ok.txt out/x", Ask},
		{"mv a link to inside", nil, "mv link-ok b", Allow},
		{"cp onto a link to inside", nil, "cp ok.txt link-ok", Allow},
	})
}

// The destination attached to -t (also inside a combined flag cluster holding
// it) is a path like any other argument, so a flag cannot hide a target.
func TestFileOpsAttachedTarget(t *testing.T) {
	cwd, outside := t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(cwd, "f"))
	mustWrite(t, filepath.Join(cwd, "sub"))
	target := filepath.Join(outside, "x")
	checkFileOps(t, cwd, ModeAcceptEdits, []fileOpCase{
		{"cp -tDIR outside", nil, "cp -t" + target + " f", Ask},
		{"cp -tsub inside", nil, "cp -tsub f", Allow},
		{"cp -t/tmp/x outside", nil, "cp -t/tmp/x f", Ask},
		{"mv -itDIR outside", nil, "mv -it" + target + " f", Ask},
		{"mv -vtsub inside", nil, "mv -vtsub f", Allow},
		{"long target directory outside", nil, "cp --target-directory=" + target + " f", Ask},
		{"separate -t value outside", nil, "cp -t " + target + " f", Ask},
		{"touch -t is a timestamp, not a target", nil, "touch -t" + target + " f", Allow},
	})
}

// In default mode a file operation inside the working directory asks: no rule
// allows a write, and the mode default of the bash command does not lift it.
func TestFileOpsDefaultModeAsks(t *testing.T) {
	cwd := t.TempDir()
	mustWrite(t, filepath.Join(cwd, "x.go"))
	mustWrite(t, filepath.Join(cwd, "a"))
	checkFileOps(t, cwd, ModeDefault, []fileOpCase{
		{"rm inside the root", nil, "rm x.go", Ask},
		{"mv inside the root", nil, "mv a b", Ask},
		{"cp inside the root", nil, "cp a b", Ask},
		{"mkdir inside the root", nil, "mkdir d", Ask},
		{"touch inside the root", nil, "touch t", Ask},
		{"a read-only allow does not allow the write", []Rules{{Allow: []string{"Read(**)"}}}, "rm x.go", Ask},
	})
}

// A file operation after a command that can leave a link asks: a path it is
// given may resolve elsewhere than it does at check time.
func TestFileOpsAfterLinkAsks(t *testing.T) {
	cwd, outside := t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(outside, "x"))
	mustWrite(t, filepath.Join(cwd, "a"))
	allowLn := []Rules{{Allow: []string{"Bash(ln *)"}}}
	checkFileOps(t, cwd, ModeAcceptEdits, []fileOpCase{
		{"ln then rm through the link", allowLn, "ln -s " + outside + " link && rm link/x", Ask},
		{"ln then rm without a rule", nil, "ln -s " + outside + " link && rm link/x", Ask},
		{"mv then rm of the destination", nil, "mv a b && rm b", Ask},
		{"cp then touch of the destination", nil, "cp a b && touch b", Ask},
		{"mv then a read through the destination", nil, "mv a b && cat b", Ask},
		{"mv then a read of another path", nil, "mv a b && cat c", Ask},
		{"mv then a read-only command without paths", nil, "mv a b && ls", Allow},
		{"mv then a read-only command with a flag only", nil, "mv a b && ls -la", Allow},
		{"mkdir then rm inside it is not affected", nil, "mkdir -p d/e && rm d/e/f", Allow},
	})
}

// A later file operation after a read-only cd asks: the relative paths it is
// given mean another directory from there on, and a link in it cannot be decided
// from the root (still checked against every cd target through bases).
func TestFileOpsCdSymlinkBase(t *testing.T) {
	cwd, outside := t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(outside, "x"))
	mustWrite(t, filepath.Join(cwd, "sub", "ok.txt"))
	mustWrite(t, filepath.Join(cwd, "sub", "x"))
	mustLink(t, outside, filepath.Join(cwd, "out"))
	mustLink(t, outside, filepath.Join(cwd, "sub", "link"))
	checkFileOps(t, cwd, ModeAcceptEdits, []fileOpCase{
		{"cd a link to outside then rm", nil, "cd out && rm x", Ask},
		{"cd a link to outside then mkdir", nil, "cd out && mkdir d", Ask},
		{"cd a directory holding a link to outside", nil, "cd sub && rm link/x", Ask},
		{"cd a directory then rm inside it", nil, "cd sub && rm ok.txt", Ask},
		{"wrapped cd then rm", nil, "command cd sub && rm ok.txt", Ask},
		{"builtin cd then rm", []Rules{{Allow: []string{"Bash(builtin *)"}}}, "builtin cd " + outside + " && rm x", Ask},
	})
}

// Commands that run other commands from a string are never read-only: whatever
// they are given, find -exec, find -delete and xargs ask.
func TestNestedExecNotReadOnly(t *testing.T) {
	cwd := t.TempDir()
	mustWrite(t, filepath.Join(cwd, "x.go"))
	checkFileOps(t, cwd, ModeAcceptEdits, []fileOpCase{
		{"find -exec rm", nil, "find . -exec rm {} \\;", Ask},
		{"find -execdir rm", nil, "find . -execdir rm {} +", Ask},
		{"find -delete", nil, "find . -delete", Ask},
		{"xargs rm", nil, "xargs rm", Ask},
		{"xargs of a read-only command", nil, "xargs cat", Ask},
		{"plain find stays read-only", nil, "find . -name x.go", Allow},
	})
}

func TestFileOpPaths(t *testing.T) {
	tests := []struct {
		name string
		op   string
		args []string
		want []string
	}{
		{"options only", "rm", []string{"-rf"}, nil},
		{"option and path", "rm", []string{"-rf", "x"}, []string{"x"}},
		{"two paths", "mv", []string{"-f", "a", "b"}, []string{"a", "b"}},
		{"double dash ends the options", "rm", []string{"--", "-weird"}, []string{"-weird"}},
		{"long suffix value is consumed", "cp", []string{"--suffix=.bak", "a"}, []string{"a"}},
		{"long target directory", "cp", []string{"--target-directory=/tmp/x", "a"}, []string{"/tmp/x", "a"}},
		{"abbreviated target directory", "cp", []string{"--target-d", "-/../..", "a"}, []string{"-/../..", "a"}},
		{"abbreviated attached target directory", "cp", []string{"--target-d=-/../..", "a"}, []string{"-/../..", "a"}},
		{"attached short target directory", "cp", []string{"-t/tmp/x", "a"}, []string{"/tmp/x", "a"}},
		{"combined flags ending in t", "mv", []string{"-it/tmp/x", "a"}, []string{"/tmp/x", "a"}},
		{"attached target with a bare value", "cp", []string{"-tsub", "a"}, []string{"sub", "a"}},
		{"separate -t value is a path on its own", "cp", []string{"-t", "/tmp/x", "a"}, []string{"/tmp/x", "a"}},
		{"separate -t value beginning with a dash is a path", "cp", []string{"-t", "-/../..", "a"}, []string{"-/../..", "a"}},
		{"separate suffix value beginning with a dash is consumed", "cp", []string{"--suffix", "-rf", "a", "b"}, []string{"a", "b"}},
		{"abbreviated suffix value beginning with a dash is consumed", "cp", []string{"--suff", "-rf", "a", "b"}, []string{"a", "b"}},
		{"separate short suffix value beginning with a dash is consumed", "mv", []string{"-S", "-rf", "a", "b"}, []string{"a", "b"}},
		{"standalone dash is a path", "cp", []string{"-", "b"}, []string{"-", "b"}},
		{"t of another command is not a target", "rm", []string{"-t/tmp/x", "a"}, []string{"a"}},
		{"touch -t is a timestamp", "touch", []string{"-t/tmp/x", "a"}, []string{"a"}},
		{"dynamic argument", "rm", []string{dynamic}, []string{dynamic}},
		{"no arguments", "rm", nil, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := fileOpPaths(tc.op, tc.args)
			if len(got) != len(tc.want) {
				t.Fatalf("fileOpPaths(%q, %q) = %q, want %q", tc.op, tc.args, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("fileOpPaths(%q, %q) = %q, want %q", tc.op, tc.args, got, tc.want)
					return
				}
			}
		})
	}
}

// A path argument is plain only when the shell and a glob leave it alone: no
// rewrite character and no ".." segment.
func TestPlainPath(t *testing.T) {
	tests := []struct {
		name string
		path string
		want bool
	}{
		{"file", "x.go", true},
		{"nested", "a/b/c", true},
		{"leading dot", ".env", true},
		{"equals sign", "a=b", true},
		{"dash inside", "a-b", true},
		{"empty", "", false},
		{"dynamic", dynamic, false},
		{"dotdot", "..", false},
		{"dotdot prefix", "../x", false},
		{"dotdot in the middle", "a/../b", false},
		{"star", "*.go", false},
		{"question mark", "x?", false},
		{"class", "[ab]", false},
		{"brace", "{a,/etc/passwd}", false},
		{"tilde", "~/x", false},
		{"other home", "~other/x", false},
		{"variable", "$F", false},
		{"backslash", `a\b`, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := plainPath(tc.path); got != tc.want {
				t.Errorf("plainPath(%q) = %v, want %v", tc.path, got, tc.want)
			}
		})
	}
}

// The flags of a file operation are read from its option words only: the value
// of -t/--target-directory (mv, cp) is not a flag cluster, and nothing after a
// "--" is one.
func TestFileOpFlagWords(t *testing.T) {
	tests := []struct {
		name string
		op   string
		args []string
		want []string
	}{
		{"plain path", "rm", []string{"x"}, nil},
		{"short cluster", "rm", []string{"-rf", "x"}, []string{"-rf"}},
		{"long option", "rm", []string{"--recursive", "x"}, []string{"--recursive"}},
		{"long suffix value is not a flag", "cp", []string{"--suffix=.bak", "a"}, nil},
		{"separate target directory", "cp", []string{"-t", "dir", "a"}, nil},
		{"separate target directory starting with a dash", "cp", []string{"-t", "-rf", "a"}, nil},
		{"attached target directory", "cp", []string{"-t/tmp/x", "a"}, nil},
		{"separate suffix value is not a flag", "cp", []string{"--suffix", "-rf", "a"}, nil},
		{"abbreviated suffix value is not a flag", "cp", []string{"--suff", "-rf", "a"}, nil},
		{"separate short suffix value is not a flag", "mv", []string{"-S", "-rf", "a"}, nil},
		{"attached suffix value is not a flag", "cp", []string{"-S-rf", "a"}, nil},
		{"cluster holding a target", "mv", []string{"-it/tmp/x", "a"}, []string{"-i"}},
		{"long target directory", "mv", []string{"--target-directory=dir", "a"}, nil},
		{"t is not a target for rm", "rm", []string{"-t/x", "a"}, []string{"-t/x"}},
		{"nothing after a double dash", "rm", []string{"--", "-rf"}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := fileOpFlagWords(tc.op, tc.args)
			if len(got) != len(tc.want) {
				t.Fatalf("fileOpFlagWords(%q, %q) = %q, want %q", tc.op, tc.args, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("fileOpFlagWords(%q, %q) = %q, want %q", tc.op, tc.args, got, tc.want)
					return
				}
			}
		})
	}
}

// Sources and destination are read the way bash reads them: the value of
// -t/--target-directory when given, else the last path argument.
func TestFileOpSources(t *testing.T) {
	tests := []struct {
		name string
		op   string
		args []string
		srcs []string
		dst  string
		ok   bool
	}{
		{"two paths", "cp", []string{"a", "b"}, []string{"a"}, "b", true},
		{"three paths", "cp", []string{"a", "b", "c"}, []string{"a", "b"}, "c", true},
		{"flag before the paths", "mv", []string{"-f", "a", "b"}, []string{"a"}, "b", true},
		{"separate target", "cp", []string{"-t", "dir", "a", "b"}, []string{"a", "b"}, "dir", true},
		{"attached target", "cp", []string{"-tdir", "a"}, []string{"a"}, "dir", true},
		{"long target", "mv", []string{"--target-directory=dir", "a"}, []string{"a"}, "dir", true},
		{"abbreviated target", "cp", []string{"--target-d", "dir", "a"}, []string{"a"}, "dir", true},
		{"one path", "cp", []string{"a"}, nil, "", false},
		{"no path", "cp", []string{"-r"}, nil, "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srcs, dst, ok := fileOpSources(tc.op, tc.args)
			if ok != tc.ok || dst != tc.dst || len(srcs) != len(tc.srcs) {
				t.Fatalf("fileOpSources(%q, %q) = %q, %q, %v; want %q, %q, %v",
					tc.op, tc.args, srcs, dst, ok, tc.srcs, tc.dst, tc.ok)
			}
			for i := range srcs {
				if srcs[i] != tc.srcs[i] {
					t.Errorf("fileOpSources(%q, %q) = %q, want %q", tc.op, tc.args, srcs, tc.srcs)
					return
				}
			}
		})
	}
}

// plainFileOp is the whole narrowing in one place: the bare command word, plain
// literal paths, and no recursive or dereferencing flag.
func TestPlainFileOp(t *testing.T) {
	sub := func(name string, assigns bool, args ...string) subcommand {
		return subcommand{name: name, assigns: assigns, args: args}
	}
	tests := []struct {
		name string
		op   string
		s    subcommand
		want bool
	}{
		{"plain rm", "rm", sub("rm", false, "-f", "x"), true},
		{"plain cp into a directory", "cp", sub("cp", false, "a", "sub"), true},
		{"suffix value beginning with a dash is not a recursive flag", "cp", sub("cp", false, "--suffix", "-rf", "a", "b"), true},
		{"path-qualified", "rm", sub("./rm", false, "x"), false},
		{"absolute path", "rm", sub("/bin/rm", false, "x"), false},
		{"wrapped by env", "rm", sub("env", false, "-C/etc", "rm", "passwd"), false},
		{"wrapped by command", "rm", sub("command", false, "rm", "x"), false},
		{"assignment prefix", "rm", sub("rm", true, "x"), false},
		{"dynamic argument", "rm", sub("rm", false, dynamic), false},
		{"dotdot argument", "rm", sub("rm", false, "out/../secret"), false},
		{"brace argument", "rm", sub("rm", false, "{a,/etc/passwd}"), false},
		{"glob argument", "rm", sub("rm", false, "*.go"), false},
		{"recursive rm", "rm", sub("rm", false, "-rf", "sub"), false},
		{"abbreviated recursive rm", "rm", sub("rm", false, "--rec", "sub"), false},
		{"recursive cp", "cp", sub("cp", false, "-r", "sub", "dst"), false},
		{"abbreviated recursive cp", "cp", sub("cp", false, "--rec", "sub", "dst"), false},
		{"archive cp", "cp", sub("cp", false, "-a", "sub", "dst"), false},
		{"long archive cp", "cp", sub("cp", false, "--archive", "sub", "dst"), false},
		{"dereferencing cp", "cp", sub("cp", false, "-L", "payload", "dst"), false},
		{"abbreviated dereferencing cp", "cp", sub("cp", false, "--derefer", "payload", "dst"), false},
		{"recursive flag after a double dash is a path", "rm", sub("rm", false, "--", "-rf"), true},
		{"t of touch is not recursion", "touch", sub("touch", false, "-t", "202401010000", "f"), true},
		{"target directory value is not a flag", "cp", sub("cp", false, "-t/usr/lib", "f"), true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ok, why := plainFileOp(tc.op, tc.s)
			if ok != tc.want {
				t.Errorf("plainFileOp(%q, %+v) = %v (%s), want %v", tc.op, tc.s, ok, why, tc.want)
			}
		})
	}
}
