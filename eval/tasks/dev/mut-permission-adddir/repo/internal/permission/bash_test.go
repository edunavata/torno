package permission

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"mvdan.cc/sh/v3/syntax"
)

func TestCheckRedirectGlobs(t *testing.T) {
	cwd := t.TempDir()
	mustWrite(t, filepath.Join(cwd, ".env"))
	mustWrite(t, filepath.Join(cwd, ".git", "hooks", "keep"))
	mustWrite(t, filepath.Join(cwd, "a.go"))
	denyEnv := []Rules{{Deny: []string{"Read(.env)", "Write(.env)"}}}
	tests := []struct {
		name   string
		mode   Mode
		layers []Rules
		cmd    string
		want   Kind
	}{
		{"read glob hits denied file", ModeAsk, denyEnv, "cat < .en[v]", Deny},
		{"read glob star hits denied file", ModeAsk, denyEnv, "cat < .e*", Deny},
		{"write glob hits denied file", ModeAsk, denyEnv, "echo x > .en[v]", Deny},
		{"write glob into protected dir asks", ModeAsk, nil, "echo x > .gi[t]/hooks/x", Ask},
		{"write glob matching existing protected file asks", ModeAsk, nil, "echo x > .gi[t]/hooks/kee[p]", Ask},
		{"read glob inside stays allowed", ModeAsk, nil, "cat < *.go", Allow},
		{"read glob with no match stays allowed", ModeAsk, nil, "cat < *.nomatch", Allow},
		{"read glob dotdot after glob asks", ModeAsk, nil, "cat < */../x", Ask},
		{"read bad glob asks", ModeAsk, nil, "cat < [", Ask},
		{"write glob dotdot after glob asks", ModeAsk, nil, "echo x > */../x", Ask},
		{"read glob outside asks", ModeAsk, nil, "cat < /etc/host*", Ask},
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

func TestLiteral(t *testing.T) {
	tests := []struct {
		src  string
		want string
		ok   bool
	}{
		{`a\ b`, "a b", true},
		{`\.env`, ".env", true},
		{"a\\\nb", "ab", true},
		{`"a\$b"`, "a$b", true},
		{`"a\\b"`, `a\b`, true},
		{`"a\qb"`, `a\qb`, true},
		{`'a\qb'`, `a\qb`, true},
		{`$'a'`, "", false},
		{`$"a"`, "", false},
		{`"a$b"`, "", false},
	}
	for _, tc := range tests {
		f, err := syntax.NewParser().Parse(strings.NewReader("x "+tc.src), "")
		if err != nil {
			t.Fatal(err)
		}
		got, ok := literal(f.Stmts[0].Cmd.(*syntax.CallExpr).Args[1])
		if got != tc.want || ok != tc.ok {
			t.Errorf("literal(%s) = %q, %v; want %q, %v", tc.src, got, ok, tc.want, tc.ok)
		}
	}
}

func bashCall(cmd string) string {
	b, _ := json.Marshal(map[string]string{"command": cmd})
	return string(b)
}

func jsonPath(path string) (string, error) {
	b, err := json.Marshal(map[string]string{"path": path})
	return string(b), err
}

func TestCheckBash(t *testing.T) {
	denyPush := []Rules{{Deny: []string{"Bash(git push *)"}}}
	allowTest := []Rules{{Allow: []string{"Bash(go test *)"}}}
	allowEcho := []Rules{{Allow: []string{"Bash(echo *)"}}}
	allowGitDenyPush := []Rules{{Allow: []string{"Bash(git *)"}, Deny: []string{"Bash(git push *)"}}}
	tests := []struct {
		name   string
		mode   Mode
		layers []Rules
		cmd    string
		want   Kind
	}{
		// deny reaches every subcommand
		{"deny after &&", ModeAsk, denyPush, "git status && git push origin main", Deny},
		{"deny after ;", ModeAsk, denyPush, "ls; git push o", Deny},
		{"deny after ||", ModeAsk, denyPush, "false || git push o", Deny},
		{"deny in pipe", ModeAsk, denyPush, "echo x | git push o", Deny},
		{"deny in $()", ModeAsk, denyPush, "echo $(git push o)", Deny},
		{"deny in backticks", ModeAsk, denyPush, "echo `git push o`", Deny},
		{"deny in <()", ModeAsk, denyPush, "cat <(git push o)", Deny},
		{"deny in subshell", ModeAsk, denyPush, "(git push o)", Deny},
		{"deny in if", ModeAsk, denyPush, "if true; then git push o; fi", Deny},
		{"deny in loop", ModeAsk, denyPush, "for f in a; do git push o; done", Deny},
		{"deny with VAR prefix", ModeAsk, denyPush, "FOO=x git push o", Deny},
		{"deny with redirect", ModeAsk, denyPush, "git push o > out", Deny},
		// all subcommands must be allowed
		{"allow rule", ModeAsk, allowTest, "go test ./...", Allow},
		{"allow rule no args", ModeAsk, allowTest, "go test", Allow},
		{"allow rule does not match go testx", ModeAsk, allowTest, "go testx", Ask},
		{"allow rule with VAR prefix", ModeAsk, allowTest, "FOO=x go test ./...", Allow},
		{"allow + read-only", ModeAsk, allowTest, "go test ./... && git status", Allow},
		{"allow + unknown asks", ModeAsk, allowTest, "go test ./... && rm -rf x", Ask},
		{"VAR prefix removes read-only", ModeAsk, nil, "LD_PRELOAD=x ls", Ask},
		{"VAR prefix does not make rm read-only", ModeAsk, nil, "FOO=x rm a", Ask},
		{"ask rule beats read-only", ModeAsk, []Rules{{Ask: []string{"Bash(git log *)"}}}, "git log -1", Ask},
		// bash rule normalization
		{"git -C push denied", ModeAsk, allowGitDenyPush, "git -C . push", Deny},
		{"quoted git push denied", ModeAsk, allowGitDenyPush, `"git" push`, Deny},
		{"path git push denied", ModeAsk, allowGitDenyPush, "/usr/bin/git push", Deny},
		{"git --bare push denied", ModeAsk, allowGitDenyPush, "git --bare push", Deny},
		{"git -p push denied", ModeAsk, allowGitDenyPush, "git -p push", Deny},
		{"git --no-optional-locks push denied", ModeAsk, allowGitDenyPush, "git --no-optional-locks push", Deny},
		{"git --namespace x push denied", ModeAsk, allowGitDenyPush, "git --namespace x push", Deny},
		{"git --exec-path=x push denied", ModeAsk, allowGitDenyPush, "git --exec-path=/x push", Deny},
		{"path-qualified git not allowed by git *", ModeAsk, allowGitDenyPush, "./git status", Ask},
		{"path-qualified rule still allows", ModeAsk, []Rules{{Allow: []string{"Bash(./git *)"}}}, "./git status", Allow},
		{"command git push denied", ModeAsk, allowGitDenyPush, "command git push", Deny},
		{"env VAR git push denied", ModeAsk, allowGitDenyPush, "env FOO=1 git push", Deny},
		{"git global flags push denied", ModeAsk, allowGitDenyPush, "git -c k=v --no-pager --git-dir=/tmp/g --work-tree=. push", Deny},
		{"git --git-dir= push denied", ModeAsk, allowGitDenyPush, "git --git-dir=.git push", Deny},
		{"git -C status allowed by rule", ModeAsk, allowGitDenyPush, "git -C . status", Allow},
		{"command -v not stripped", ModeAsk, []Rules{{Allow: []string{"Bash(git *)"}}}, "command -v git", Ask},
		// dynamic arguments, braces, ~user, unresolvable globs, --opt=path
		{"echo $X asks", ModeAsk, nil, "echo $X", Ask},
		{"echo quoted $X asks", ModeAsk, nil, `echo "a $X"`, Ask},
		{"echo $(..) asks", ModeAsk, nil, "echo $(pwd)", Ask},
		{"echo backticks asks", ModeAsk, nil, "echo `pwd`", Ask},
		{"ls glob allowed", ModeAsk, nil, "ls *.go", Allow},
		{"cat brace expansion asks", ModeAsk, nil, "cat {/etc/passwd,x}", Ask},
		{"cat other user tilde asks", ModeAsk, nil, "cat ~edu/.ssh/x", Ask},
		{"grep --file outside asks", ModeAsk, nil, "grep --file=/etc/x y", Ask},
		{"grep --file outside denied", ModeAsk, []Rules{{Deny: []string{"Read(/etc/**)"}}}, "grep --file=/etc/x y", Deny},
		{"grep --file inside allowed", ModeAsk, nil, "grep --file=ok.txt y", Allow},
		{"grep --file ~user asks", ModeAsk, nil, "grep --file=~edu/.ssh/x y", Ask},
		{"glob then dotdot asks", ModeAsk, nil, "cat */../*", Ask},
		{"bad glob asks", ModeAsk, nil, "cat [", Ask},
		// statements that are not plain commands are never read-only
		{"export then ls", ModeAsk, nil, "export PATH=.:$PATH; ls", Ask},
		{"declare then ls", ModeAsk, nil, "declare -x A=1; ls", Ask},
		{"let then ls", ModeAsk, nil, "let a=1; ls", Ask},
		{"assignment then ls", ModeAsk, nil, "PATH=.:$PATH; ls", Ask},
		{"export allowed by rule", ModeAsk, []Rules{{Allow: []string{"Bash(export *)"}}}, "export A=1", Allow},
		// path-looking arguments of read-only commands
		{"cat absolute outside", ModeAsk, nil, "cat /etc/passwd", Ask},
		{"cat tilde", ModeAsk, nil, "cat ~/x", Ask},
		{"cat dotdot", ModeAsk, nil, "cat ../x", Ask},
		{"ls glob outside", ModeAsk, nil, "ls /etc/*", Ask},
		{"cat absolute inside", ModeAsk, nil, "cat /work/a", Allow},
		{"cat dotdot inside asks", ModeAsk, nil, "cat a/../b", Ask},
		{"deny Read on ~/.ssh", ModeAsk, []Rules{{Deny: []string{"Read(~/.ssh/**)"}}}, "cat ~/.ssh/x", Deny},
		{"deny Read on absolute", ModeAsk, []Rules{{Deny: []string{"Read(/etc/**)"}}}, "head -n1 /etc/shadow", Deny},
		{"outside path with allow rule", ModeAsk, []Rules{{Allow: []string{"Bash(cat /etc/hosts)"}}}, "cat /etc/hosts", Allow},
		// read-only list
		{"ls | wc", ModeAsk, nil, "ls | wc -l", Allow},
		{"git status", ModeAsk, nil, "git status", Allow},
		{"git branch", ModeAsk, nil, "git branch", Allow},
		{"git branch -D", ModeAsk, nil, "git branch -D x", Ask},
		{"git rev-parse", ModeAsk, nil, "git rev-parse HEAD", Allow},
		{"git diff --output", ModeAsk, nil, "git diff --output=x", Ask},
		{"git diff --ext-diff", ModeAsk, nil, "git diff --ext-diff", Ask},
		{"git log --textconv", ModeAsk, nil, "git log -p --textconv", Ask},
		{"git show abbreviated --textc", ModeAsk, nil, "git show --textc", Ask},
		{"git diff --no-ext-diff stays read-only", ModeAsk, nil, "git diff --no-ext-diff", Allow},
		// cd is read-only for one literal target, checked as a path
		{"cd inside then grep", ModeAsk, nil, "cd sub && grep -n x f", Allow},
		{"cd outside then cat asks", ModeAsk, nil, "cd /etc && cat passwd", Ask},
		{"cd dotdot asks", ModeAsk, nil, "cd .. && ls", Ask},
		{"cd alone asks", ModeAsk, nil, "cd", Ask},
		{"cd dash asks", ModeAsk, nil, "cd -", Ask},
		{"cd tilde asks", ModeAsk, nil, "cd ~", Ask},
		{"cd option asks", ModeAsk, nil, "cd -P sub", Ask},
		{"cd dynamic asks", ModeAsk, nil, "cd $D", Ask},
		{"cd two args asks", ModeAsk, nil, "cd sub other", Ask},
		{"cd with CDPATH prefix asks", ModeAsk, nil, "CDPATH=/etc cd sub", Ask},
		{"cd deny Read", ModeAsk, []Rules{{Deny: []string{"Read(secret/**)"}}}, "cd secret && cat key", Deny},
		{"cd plan mode inside allowed", ModePlan, nil, "cd sub && ls", Allow},
		{"dynamic write redirect asks", ModeAsk, nil, `echo x > "$D/x"`, Ask},
		{"other-user tilde write redirect asks", ModeAsk, nil, "echo x > ~other/x", Ask},
		{"dynamic write redirect deny wins", ModeAsk, []Rules{{Deny: []string{"Bash(echo *)"}}}, `echo x > "$D/x"`, Deny},
		{"git -C", ModeAsk, nil, "git -C d status", Ask},
		{"git push", ModeAsk, nil, "git push", Ask},
		{"find", ModeAsk, nil, "find . -name '*.go'", Allow},
		{"find -delete", ModeAsk, nil, "find . -delete", Ask},
		{"find -exec", ModeAsk, nil, `find . -exec rm {} \;`, Ask},
		{"find dynamic arg", ModeAsk, nil, "find . $X", Ask},
		{"rg", ModeAsk, nil, "rg foo", Allow},
		{"rg --pre", ModeAsk, nil, "rg --pre=cmd foo", Ask},
		{"tree", ModeAsk, nil, "tree -L 2", Allow},
		{"tree -o", ModeAsk, nil, "tree -o out", Ask},
		{"go version", ModeAsk, nil, "go version", Allow},
		{"go list", ModeAsk, nil, "go list ./...", Allow},
		{"go env", ModeAsk, nil, "go env GOPATH", Allow},
		{"go env -w", ModeAsk, nil, "go env -w X=1", Ask},
		{"go build asks", ModeAsk, nil, "go build ./...", Ask},
		{"cat", ModeAsk, nil, "cat a b", Allow},
		{"dynamic command name", ModeAsk, nil, `"$CMD" x`, Ask},
		{"absolute path command", ModeAsk, nil, "/bin/ls", Ask},
		// redirections
		{"write redirect", ModeAsk, nil, "ls > out.txt", Ask},
		{"append redirect", ModeAsk, nil, "cat a >> b", Ask},
		{"redirect only", ModeAsk, nil, "> out.txt", Ask},
		{"redirect on subshell", ModeAsk, nil, "(ls) > out.txt", Ask},
		{"redirect to /dev/null", ModeAsk, nil, "ls 2>/dev/null", Allow},
		{"fd dup", ModeAsk, nil, "ls 2>&1", Allow},
		{"input redirect", ModeAsk, nil, "wc -l < a", Allow},
		{"allow echo + redirect to protected asks", ModeAsk, allowEcho, "echo x > .torno/config.toml", Ask},
		{"allow echo + append to protected asks", ModeAsk, allowEcho, "echo x >> .torno/config.toml", Ask},
		{"allow echo + redirect outside asks", ModeAsk, allowEcho, "echo x > /etc/passwd", Ask},
		{"allow echo + redirect dynamic asks", ModeAsk, allowEcho, "echo x > $OUT", Ask},
		{"allow echo + redirect to /dev/null allowed", ModeAsk, allowEcho, "echo x > /dev/null", Allow},
		{"allow echo + deny Write wins", ModeAsk, []Rules{{Allow: []string{"Bash(echo *)"}, Deny: []string{"Write(.env)"}}}, "echo x > .env", Deny},
		{"allow echo + subshell redirect to protected asks", ModeEdit, allowEcho, "(echo x) > .torno/config.toml", Ask},
		// shell word unescaping
		{"escaped absolute path asks", ModeAsk, nil, `cat \/etc\/passwd`, Ask},
		{"escaped deny Read", ModeAsk, []Rules{{Deny: []string{"Read(.env)"}}}, `cat \.env`, Deny},
		{"dquote keeps other backslashes", ModeAsk, []Rules{{Deny: []string{"Read(.env)"}}}, `cat ".\env"`, Allow},
		{"escaped redirect to protected not allowed", ModeEdit, allowTest, `go test > \.git/hooks/x`, Ask},
		{"escaped redirect to protected asks", ModeAsk, nil, `echo x > \.git/hooks/pre-commit`, Ask},
		{"escaped append outside asks", ModeEdit, allowEcho, `echo x >> \/home/x/.bashrc`, Ask},
		{"escaped git push denied", ModeAsk, denyPush, `g\it push`, Deny},
		{"escaped newline joins word", ModeAsk, denyPush, "gi\\\nt push", Deny},
		{"dollar-quote is not read-only", ModeAsk, nil, `echo $'\x41'`, Ask},
		{"dollar-dquote is not read-only", ModeAsk, nil, `echo $"a"`, Ask},
		{"file -f path not read-only", ModeAsk, nil, "file -f/etc/passwd", Ask},
		{"file -f./ path not read-only", ModeAsk, nil, "file -f./x", Ask},
		{"file -f~/ path not read-only", ModeAsk, nil, "file -f~/x", Ask},
		{"short option with plain value stays read-only", ModeAsk, nil, "head -n5 a", Allow},
		// input redirects
		{"input redirect outside asks", ModeAsk, nil, "cat < /etc/passwd", Ask},
		{"input redirect outside in plan not allowed", ModePlan, nil, "cat < /etc/passwd", Ask},
		{"input redirect inside in plan allowed", ModePlan, nil, "cat < a", Allow},
		{"fd input redirect outside asks", ModeAsk, nil, "head -c 100 0</etc/hostname", Ask},
		{"input redirect beats allow rule", ModeAsk, allowTest, "go test < /etc/passwd", Ask},
		{"input redirect inside with allow rule", ModeAsk, allowTest, "go test < a", Allow},
		{"input redirect deny Read", ModeAsk, []Rules{{Deny: []string{"Read(.env)"}}}, "go test < .env", Deny},
		{"input redirect deny Read wins", ModeAsk, []Rules{{Deny: []string{"Read(.env)"}}}, "echo < .env", Deny},
		{"input redirect dynamic asks", ModeAsk, nil, "cat < $F", Ask},
		{"read-write redirect deny Read", ModeAsk, []Rules{{Deny: []string{"Read(/etc/**)"}}}, "cat <> /etc/x", Deny},
		{"read-write redirect protected asks", ModeAsk, nil, "cat <> .git/x", Ask},
		{"input redirect on subshell outside asks", ModeAsk, nil, "(cat) < /etc/passwd", Ask},
		{"input redirect on subshell inside allowed", ModeAsk, nil, "(cat) < a", Allow},
		{"heredoc is not a file read", ModeAsk, nil, "cat <<EOF\nx\nEOF", Allow},
		// limits and failures
		{"sh -c not looked into", ModeAsk, nil, `sh -c "git push"`, Ask},
		{"parse error", ModeAsk, nil, "echo (", Ask},
		{"parse error still hits deny", ModeAsk, []Rules{{Deny: []string{"Bash(*)"}}}, "echo (", Deny},
		{"empty command", ModeAsk, nil, "", Ask},
		// file operations are decided like any other non-read-only command
		{"rm asks", ModeAsk, nil, "rm x", Ask},
		{"mkdir asks", ModeAsk, nil, "mkdir d", Ask},
		{"mv asks", ModeAsk, nil, "mv a b", Ask},
		{"rm allowed by rule", ModeAsk, []Rules{{Allow: []string{"Bash(rm *)"}}}, "rm x", Allow},
		{"rm denied by rule", ModeAsk, []Rules{{Deny: []string{"Bash(rm *)"}}}, "rm x", Deny},
		// modes
		{"plan read-only bash", ModePlan, nil, "ls | wc -l", Allow},
		{"plan non read-only", ModePlan, nil, "ls && rm x", Deny},
		{"plan ignores allow rule", ModePlan, allowTest, "go test ./...", Deny},
		{"deny honoured in a compound command", ModeAsk, denyPush, "ls && git push o", Deny},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(tc.mode, false, registry(t), root, tc.layers...)
			if err != nil {
				t.Fatal(err)
			}
			got := c.Check(call("bash", bashCall(tc.cmd)))
			if got.Kind != tc.want {
				t.Errorf("Check(%q) = %v (%s), want %v", tc.cmd, got.Kind, got.Reason, tc.want)
			}
		})
	}
}

func TestGitBranchReadOnly(t *testing.T) {
	cwd := t.TempDir()
	tests := []struct {
		name string
		cmd  string
		want Kind
	}{
		{"no word lists the branches", "git branch", Allow},
		{"-a lists all", "git branch -a", Allow},
		{"-r lists remotes", "git branch -r", Allow},
		{"-v adds commit info", "git branch -v", Allow},
		{"-vv adds upstream info", "git branch -vv", Allow},
		{"--list prints", "git branch --list", Allow},
		{"--show-current prints", "git branch --show-current", Allow},
		{"listing flags combine", "git branch -a -vv --list", Allow},
		{"-d deletes a branch", "git branch -d x", Ask},
		{"-D deletes a branch", "git branch -D x", Ask},
		{"-m moves a branch", "git branch -m old new", Ask},
		{"a word creates a branch", "git branch new", Ask},
		{"a path-like word asks", "git branch ../x", Ask},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(ModeAsk, false, registry(t), cwd)
			if err != nil {
				t.Fatal(err)
			}
			if got := c.Check(call("bash", bashCall(tc.cmd))); got.Kind != tc.want {
				t.Errorf("Check(%q) = %v (%s), want %v", tc.cmd, got.Kind, got.Reason, tc.want)
			}
		})
	}
}

// TestGitLsFilesReadOnly checks that `git ls-files` is read-only with exactly
// the flags that only read the index or the working tree: -c/--cached,
// -o/--others and --exclude-standard. Any other flag, a path or a pathspec
// asks.
func TestGitLsFilesReadOnly(t *testing.T) {
	cwd := t.TempDir()
	tests := []struct {
		name string
		cmd  string
		want Kind
	}{
		{"no word lists the index", "git ls-files", Allow},
		{"-c lists the index", "git ls-files -c", Allow},
		{"--cached lists the index", "git ls-files --cached", Allow},
		{"-o lists the untracked files", "git ls-files -o", Allow},
		{"--others lists the untracked files", "git ls-files --others", Allow},
		{"--others --exclude-standard skips the ignored files", "git ls-files --others --exclude-standard", Allow},
		{"the flags combine", "git ls-files -c -o --exclude-standard", Allow},
		{"-d asks", "git ls-files -d", Ask},
		{"-m asks", "git ls-files -m", Ask},
		{"-s asks", "git ls-files -s", Ask},
		{"--stage asks", "git ls-files --stage", Ask},
		{"--error-unmatch asks", "git ls-files --error-unmatch a.go", Ask},
		{"a path asks", "git ls-files a.go", Ask},
		{"a pathspec asks", "git ls-files *.go", Ask},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(ModeAsk, false, registry(t), cwd)
			if err != nil {
				t.Fatal(err)
			}
			if got := c.Check(call("bash", bashCall(tc.cmd))); got.Kind != tc.want {
				t.Errorf("Check(%q) = %v (%s), want %v", tc.cmd, got.Kind, got.Reason, tc.want)
			}
		})
	}
}

// TestGitHistoryReadOnly checks the two extra read-only shapes: `git merge-base
// --is-ancestor A B` and `git branch --contains REV`. Only those exact shapes
// pass; every other word, a flag-like rev included, asks.
func TestGitHistoryReadOnly(t *testing.T) {
	cwd := t.TempDir()
	tests := []struct {
		name string
		cmd  string
		want Kind
	}{
		{"is-ancestor answers with the exit status", "git merge-base --is-ancestor main HEAD", Allow},
		{"is-ancestor takes two revs", "git merge-base --is-ancestor v1.0 v2.0", Allow},
		{"is-ancestor with one rev asks", "git merge-base --is-ancestor main", Ask},
		{"is-ancestor with three revs asks", "git merge-base --is-ancestor a b c", Ask},
		{"is-ancestor with a flag-like rev asks", "git merge-base --is-ancestor --all b", Ask},
		{"is-ancestor with an extra option asks", "git merge-base --is-ancestor --octopus a b", Ask},
		{"is-ancestor= form asks", "git merge-base --is-ancestor=a b", Ask},
		{"a bare merge-base asks", "git merge-base main HEAD", Ask},
		{"merge-base --all asks", "git merge-base --all", Ask},
		{"merge-base --fork-point asks", "git merge-base --fork-point main", Ask},
		{"merge-base with a dynamic rev asks", "git merge-base --is-ancestor $(id) HEAD", Ask},
		{"contains lists the branches with the rev", "git branch --contains HEAD", Allow},
		{"contains takes a named rev", "git branch --contains v1.0", Allow},
		{"contains= form asks", "git branch --contains=HEAD", Ask},
		{"contains with a flag-like rev asks", "git branch --contains --all", Ask},
		{"contains with two revs asks", "git branch --contains a b", Ask},
		{"contains combined with a listing flag asks", "git branch -a --contains HEAD", Ask},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(ModeAsk, false, registry(t), cwd)
			if err != nil {
				t.Fatal(err)
			}
			if got := c.Check(call("bash", bashCall(tc.cmd))); got.Kind != tc.want {
				t.Errorf("Check(%q) = %v (%s), want %v", tc.cmd, got.Kind, got.Reason, tc.want)
			}
		})
	}
}

func TestDotDotAfterSymlinkAsks(t *testing.T) {
	cwd, outside := t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(cwd, "sub", "b"))
	mustWrite(t, filepath.Join(outside, "secret"))
	mustWrite(t, filepath.Join(outside, "sub", "x"))
	mustLink(t, filepath.Join(outside, "sub"), filepath.Join(cwd, "link"))
	denyOut := []Rules{{Deny: []string{"Read(" + outside + "/**)"}}}
	allowEcho := []Rules{{Allow: []string{"Bash(echo *)"}}}
	tests := []struct {
		name   string
		mode   Mode
		layers []Rules
		cmd    string
		want   Kind
	}{
		{"cat dotdot after symlink to outside asks", ModeAsk, nil, "cat link/../secret", Ask},
		{"cat dotdot after symlink to non-existent outside asks", ModeAsk, nil, "cat link/../missing", Ask},
		{"cat dotdot inside dir asks", ModeAsk, nil, "cat sub/../b", Ask},
		{"cd dotdot after symlink asks", ModeAsk, nil, "cd link/.. && cat secret", Ask},
		{"read redirect dotdot after symlink asks", ModeAsk, nil, "cat < link/../secret", Ask},
		{"write redirect dotdot after symlink asks", ModeEdit, allowEcho, "echo x > link/../secret", Ask},
		{"deny on resolved target after symlink and dotdot wins", ModeAsk, denyOut, "cat link/../secret", Deny},
		{"deny on non-existent resolved target after symlink and dotdot wins", ModeAsk, denyOut, "cat link/../missing", Deny},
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

func TestBracketGlobInReadOnlyArgAsks(t *testing.T) {
	cwd, home := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	mustWrite(t, filepath.Join(cwd, "a.go"))
	mustWrite(t, filepath.Join(cwd, "b.go"))
	mustWrite(t, filepath.Join(cwd, "ok.txt"))
	mustWrite(t, filepath.Join(cwd, "sub", "c.go"))
	mustWrite(t, filepath.Join(cwd, ".env"))
	mustWrite(t, filepath.Join(home, ".ssh", "id"))
	mustLink(t, filepath.Join(home, ".ssh"), filepath.Join(cwd, "keys"))
	denySSH := []Rules{{Deny: []string{"Read(~/.ssh/**)"}}}
	denyEnv := []Rules{{Deny: []string{"Read(.env)"}}}
	tests := []struct {
		name   string
		layers []Rules
		cmd    string
		want   Kind
	}{
		{"plain star glob stays allowed", nil, "ls *.go", Allow},
		{"plain question glob stays allowed", nil, "cat ?.go", Allow},
		{"plain glob redirect stays allowed", nil, "cat < *.go", Allow},
		{"negated bracket class asks", nil, "cat [!x]*", Ask},
		{"bracket class in cat asks", nil, "cat [ab].go", Ask},
		{"bracket class in cd asks", nil, "cd [s]* && ls", Ask},
		{"double star globstar asks", nil, "cat **/*.go", Ask},
		{"brace expansion asks", nil, "cat {a,b}.go", Ask},
		{"extglob asks", nil, "ls !(a.go)", Ask},
		{"extglob at asks", nil, "cat @(a|b).go", Ask},
		{"bracket class in redirect asks", nil, "cat < [!x].go", Ask},
		{"globstar in redirect asks", nil, "cat < **/*.go", Ask},
		{"brace in redirect asks", nil, "cat < {a,b}.go", Ask},
		{"quoted bracket class stays allowed", nil, "grep '[0-9]' ok.txt", Allow},
		{"quoted globstar stays allowed", nil, "cat '**/*.go'", Allow},
		{"plain glob hitting denied symlink still denies", denySSH, "cat k*/id", Deny},
		{"bracket glob hitting denied file in redirect still denies", denyEnv, "cat < .en[v]", Deny},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(ModeAsk, false, registry(t), cwd, tc.layers...)
			if err != nil {
				t.Fatal(err)
			}
			if got := c.Check(call("bash", bashCall(tc.cmd))); got.Kind != tc.want {
				t.Errorf("Check(%q) = %v (%s), want %v", tc.cmd, got.Kind, got.Reason, tc.want)
			}
		})
	}
}

func TestShCWithAllowStillAsks(t *testing.T) {
	rules := []Rules{{Allow: []string{"Bash(sh *)", "Bash(bash *)", "Bash(/bin/sh *)", "Bash(xargs *)"}}}
	tests := []struct {
		cmd  string
		want Kind
	}{
		{`sh -c "rm x"`, Ask},
		{`bash -c "rm x"`, Ask},
		{`sh -ec "rm x"`, Ask},
		{`bash -lc "rm x"`, Ask},
		{`/bin/sh -c "rm x"`, Ask},
		{`xargs rm`, Ask},
		{`echo x | xargs rm`, Ask},
	}
	for _, tc := range tests {
		t.Run(tc.cmd, func(t *testing.T) {
			c, err := New(ModeAsk, false, registry(t), t.TempDir(), rules...)
			if err != nil {
				t.Fatal(err)
			}
			if got := c.Check(call("bash", bashCall(tc.cmd))); got.Kind != tc.want {
				t.Errorf("Check(%q) = %v (%s), want %v", tc.cmd, got.Kind, got.Reason, tc.want)
			}
		})
	}
}

func TestFindDeleteWithAllowAsks(t *testing.T) {
	rules := []Rules{{Allow: []string{"Bash(find *)"}}}
	tests := []struct {
		cmd  string
		want Kind
	}{
		{"find . -delete", Ask},
		{`find . -exec rm {} \;`, Ask},
		{"find . -execdir rm {} +", Ask},
		{`find . -ok rm {} \;`, Ask},
		{"find . -name '*.go'", Allow},
	}
	for _, tc := range tests {
		t.Run(tc.cmd, func(t *testing.T) {
			c, err := New(ModeAsk, false, registry(t), t.TempDir(), rules...)
			if err != nil {
				t.Fatal(err)
			}
			if got := c.Check(call("bash", bashCall(tc.cmd))); got.Kind != tc.want {
				t.Errorf("Check(%q) = %v (%s), want %v", tc.cmd, got.Kind, got.Reason, tc.want)
			}
		})
	}
}

func TestNiceRmWithAllowChecksInner(t *testing.T) {
	cwd := t.TempDir()
	mustWrite(t, filepath.Join(cwd, "ok.txt"))
	wrapperAllow := []Rules{{Allow: []string{"Bash(nice *)", "Bash(env *)", "Bash(timeout *)"}}}
	bothAllow := []Rules{{Allow: []string{"Bash(nice *)", "Bash(rm *)"}}}
	tests := []struct {
		name   string
		layers []Rules
		cmd    string
		want   Kind
	}{
		{"nice rm asks", wrapperAllow, "nice rm x", Ask},
		{"nice -n 5 rm asks", wrapperAllow, "nice -n 5 rm x", Ask},
		{"timeout 5 rm asks", wrapperAllow, "timeout 5 rm x", Ask},
		{"env rm asks", wrapperAllow, "env rm x", Ask},
		{"env -S rm asks", wrapperAllow, `env -S "rm x"`, Ask},
		{"nice cat outside asks", wrapperAllow, "nice cat /etc/passwd", Ask},
		{"nice sh -c asks", []Rules{{Allow: []string{"Bash(nice *)", "Bash(sh *)"}}}, `nice sh -c "rm x"`, Ask},
		{"nice ls allowed when inner read-only", wrapperAllow, "nice ls", Allow},
		{"timeout 5 cat inside allowed", wrapperAllow, "timeout 5 cat ok.txt", Allow},
		{"nice rm allowed when inner also allowed", bothAllow, "nice rm x", Allow},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(ModeAsk, false, registry(t), cwd, tc.layers...)
			if err != nil {
				t.Fatal(err)
			}
			if got := c.Check(call("bash", bashCall(tc.cmd))); got.Kind != tc.want {
				t.Errorf("Check(%q) = %v (%s), want %v", tc.cmd, got.Kind, got.Reason, tc.want)
			}
		})
	}
}

func TestInnerDenyWinsOverWrapperAllow(t *testing.T) {
	cwd := t.TempDir()
	mustWrite(t, filepath.Join(cwd, ".env"))
	rules := []Rules{{
		Allow: []string{"Bash(nice *)", "Bash(env *)", "Bash(timeout *)", "Bash(xargs *)", "Bash(find *)"},
		Deny:  []string{"Bash(rm *)", "Bash(git push *)", "Read(.env)"},
	}}
	tests := []struct {
		cmd  string
		want Kind
	}{
		{"nice rm x", Deny},
		{"nice -n 5 rm x", Deny},
		{"timeout 5 rm x", Deny},
		{"env rm x", Deny},
		{"env FOO=1 git push", Deny},
		{"xargs rm", Deny},
		{`find . -exec rm {} \;`, Deny},
		{"nice cat .env", Deny},
	}
	for _, tc := range tests {
		t.Run(tc.cmd, func(t *testing.T) {
			c, err := New(ModeAsk, false, registry(t), cwd, rules...)
			if err != nil {
				t.Fatal(err)
			}
			if got := c.Check(call("bash", bashCall(tc.cmd))); got.Kind != tc.want {
				t.Errorf("Check(%q) = %v (%s), want %v", tc.cmd, got.Kind, got.Reason, tc.want)
			}
		})
	}
}

func TestWrappedLnThenReadAsks(t *testing.T) {
	cwd := t.TempDir()
	mustWrite(t, filepath.Join(cwd, ".env"))
	rules := []Rules{{
		Allow: []string{"Bash(ln *)", "Bash(nice *)", "Bash(env *)", "Bash(command *)", "Bash(timeout *)", "Bash(echo *)"},
		Deny:  []string{"Read(.env)"},
	}}
	tests := []struct {
		name string
		mode Mode
		cmd  string
		want Kind
	}{
		{"direct ln then cat asks", ModeAsk, "ln -s /etc x && cat x/passwd", Ask},
		{"nice ln then cat asks", ModeAsk, "nice ln -s /etc x && cat x/passwd", Ask},
		{"env ln then cat asks", ModeAsk, "env ln -s /etc x; cat x/passwd", Ask},
		{"command ln then cat asks", ModeAsk, "command ln -s /etc x && cat x/passwd", Ask},
		{"timeout ln then cat asks", ModeAsk, "timeout 5 ln -s /etc x && cat x/passwd", Ask},
		{"nice ln then cd asks", ModeAsk, "nice ln -s /etc x && cd x && cat passwd", Ask},
		{"nice ln then write redirect asks", ModeEdit, "nice ln -s /etc x && echo y > x/passwd", Ask},
		{"nice ln alone allowed", ModeAsk, "nice ln -s a b", Allow},
		{"nice ln then denied read still denies", ModeAsk, "nice ln -s /etc x && cat .env", Deny},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(tc.mode, false, registry(t), cwd, rules...)
			if err != nil {
				t.Fatal(err)
			}
			if got := c.Check(call("bash", bashCall(tc.cmd))); got.Kind != tc.want {
				t.Errorf("Check(%q) = %v (%s), want %v", tc.cmd, got.Kind, got.Reason, tc.want)
			}
		})
	}
}
