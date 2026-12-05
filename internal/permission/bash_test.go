package permission

import (
	"encoding/json"
	"testing"
)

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
		{"deny after &&", ModeDefault, denyPush, "git status && git push origin main", Deny},
		{"deny after ;", ModeDefault, denyPush, "ls; git push o", Deny},
		{"deny after ||", ModeDefault, denyPush, "false || git push o", Deny},
		{"deny in pipe", ModeDefault, denyPush, "echo x | git push o", Deny},
		{"deny in $()", ModeDefault, denyPush, "echo $(git push o)", Deny},
		{"deny in backticks", ModeDefault, denyPush, "echo `git push o`", Deny},
		{"deny in <()", ModeDefault, denyPush, "cat <(git push o)", Deny},
		{"deny in subshell", ModeDefault, denyPush, "(git push o)", Deny},
		{"deny in if", ModeDefault, denyPush, "if true; then git push o; fi", Deny},
		{"deny in loop", ModeDefault, denyPush, "for f in a; do git push o; done", Deny},
		{"deny with VAR prefix", ModeDefault, denyPush, "FOO=x git push o", Deny},
		{"deny with redirect", ModeDefault, denyPush, "git push o > out", Deny},
		// all subcommands must be allowed
		{"allow rule", ModeDefault, allowTest, "go test ./...", Allow},
		{"allow rule no args", ModeDefault, allowTest, "go test", Allow},
		{"allow rule does not match go testx", ModeDefault, allowTest, "go testx", Ask},
		{"allow rule with VAR prefix", ModeDefault, allowTest, "FOO=x go test ./...", Allow},
		{"allow + read-only", ModeDefault, allowTest, "go test ./... && git status", Allow},
		{"allow + unknown asks", ModeDefault, allowTest, "go test ./... && rm -rf x", Ask},
		{"VAR prefix removes read-only", ModeDefault, nil, "LD_PRELOAD=x ls", Ask},
		{"VAR prefix does not make rm read-only", ModeDefault, nil, "FOO=x rm a", Ask},
		{"ask rule beats read-only", ModeDefault, []Rules{{Ask: []string{"Bash(git log *)"}}}, "git log -1", Ask},
		// bash rule normalization
		{"git -C push denied", ModeDefault, allowGitDenyPush, "git -C . push", Deny},
		{"quoted git push denied", ModeDefault, allowGitDenyPush, `"git" push`, Deny},
		{"path git push denied", ModeDefault, allowGitDenyPush, "/usr/bin/git push", Deny},
		{"git --bare push denied", ModeDefault, allowGitDenyPush, "git --bare push", Deny},
		{"git -p push denied", ModeDefault, allowGitDenyPush, "git -p push", Deny},
		{"git --no-optional-locks push denied", ModeDefault, allowGitDenyPush, "git --no-optional-locks push", Deny},
		{"git --namespace x push denied", ModeDefault, allowGitDenyPush, "git --namespace x push", Deny},
		{"git --exec-path=x push denied", ModeDefault, allowGitDenyPush, "git --exec-path=/x push", Deny},
		{"path-qualified git not allowed by git *", ModeDefault, allowGitDenyPush, "./git status", Ask},
		{"path-qualified rule still allows", ModeDefault, []Rules{{Allow: []string{"Bash(./git *)"}}}, "./git status", Allow},
		{"command git push denied", ModeDefault, allowGitDenyPush, "command git push", Deny},
		{"env VAR git push denied", ModeDefault, allowGitDenyPush, "env FOO=1 git push", Deny},
		{"git global flags push denied", ModeDefault, allowGitDenyPush, "git -c k=v --no-pager --git-dir=/tmp/g --work-tree=. push", Deny},
		{"git --git-dir= push denied", ModeDefault, allowGitDenyPush, "git --git-dir=.git push", Deny},
		{"git -C status allowed by rule", ModeDefault, allowGitDenyPush, "git -C . status", Allow},
		{"command -v not stripped", ModeDefault, []Rules{{Allow: []string{"Bash(git *)"}}}, "command -v git", Ask},
		// dynamic arguments, braces, ~user, unresolvable globs, --opt=path
		{"echo $X asks", ModeDefault, nil, "echo $X", Ask},
		{"echo quoted $X asks", ModeDefault, nil, `echo "a $X"`, Ask},
		{"echo $(..) asks", ModeDefault, nil, "echo $(pwd)", Ask},
		{"echo backticks asks", ModeDefault, nil, "echo `pwd`", Ask},
		{"ls glob allowed", ModeDefault, nil, "ls *.go", Allow},
		{"cat brace expansion asks", ModeDefault, nil, "cat {/etc/passwd,x}", Ask},
		{"cat other user tilde asks", ModeDefault, nil, "cat ~edu/.ssh/x", Ask},
		{"grep --file outside asks", ModeDefault, nil, "grep --file=/etc/x y", Ask},
		{"grep --file outside denied", ModeDefault, []Rules{{Deny: []string{"Read(/etc/**)"}}}, "grep --file=/etc/x y", Deny},
		{"grep --file inside allowed", ModeDefault, nil, "grep --file=ok.txt y", Allow},
		{"grep --file ~user asks", ModeDefault, nil, "grep --file=~edu/.ssh/x y", Ask},
		{"glob then dotdot asks", ModeDefault, nil, "cat */../*", Ask},
		{"bad glob asks", ModeDefault, nil, "cat [", Ask},
		// statements that are not plain commands are never read-only
		{"export then ls", ModeDefault, nil, "export PATH=.:$PATH; ls", Ask},
		{"declare then ls", ModeDefault, nil, "declare -x A=1; ls", Ask},
		{"let then ls", ModeDefault, nil, "let a=1; ls", Ask},
		{"assignment then ls", ModeDefault, nil, "PATH=.:$PATH; ls", Ask},
		{"export allowed by rule", ModeDefault, []Rules{{Allow: []string{"Bash(export *)"}}}, "export A=1", Allow},
		// path-looking arguments of read-only commands
		{"cat absolute outside", ModeDefault, nil, "cat /etc/passwd", Ask},
		{"cat tilde", ModeDefault, nil, "cat ~/x", Ask},
		{"cat dotdot", ModeDefault, nil, "cat ../x", Ask},
		{"ls glob outside", ModeDefault, nil, "ls /etc/*", Ask},
		{"cat absolute inside", ModeDefault, nil, "cat /work/a", Allow},
		{"cat dotdot staying inside", ModeDefault, nil, "cat a/../b", Allow},
		{"deny Read on ~/.ssh", ModeDefault, []Rules{{Deny: []string{"Read(~/.ssh/**)"}}}, "cat ~/.ssh/x", Deny},
		{"deny Read on absolute", ModeDefault, []Rules{{Deny: []string{"Read(/etc/**)"}}}, "head -n1 /etc/shadow", Deny},
		{"deny Read beats bypass", ModeBypass, []Rules{{Deny: []string{"Read(/etc/**)"}}}, "cat /etc/shadow", Deny},
		{"outside path with allow rule", ModeDefault, []Rules{{Allow: []string{"Bash(cat /etc/hosts)"}}}, "cat /etc/hosts", Allow},
		// read-only list
		{"ls | wc", ModeDefault, nil, "ls | wc -l", Allow},
		{"git status", ModeDefault, nil, "git status", Allow},
		{"git branch", ModeDefault, nil, "git branch", Allow},
		{"git branch -D", ModeDefault, nil, "git branch -D x", Ask},
		{"git rev-parse", ModeDefault, nil, "git rev-parse HEAD", Allow},
		{"git diff --output", ModeDefault, nil, "git diff --output=x", Ask},
		{"git -C", ModeDefault, nil, "git -C d status", Ask},
		{"git push", ModeDefault, nil, "git push", Ask},
		{"find", ModeDefault, nil, "find . -name '*.go'", Allow},
		{"find -delete", ModeDefault, nil, "find . -delete", Ask},
		{"find -exec", ModeDefault, nil, `find . -exec rm {} \;`, Ask},
		{"find dynamic arg", ModeDefault, nil, "find . $X", Ask},
		{"rg", ModeDefault, nil, "rg foo", Allow},
		{"rg --pre", ModeDefault, nil, "rg --pre=cmd foo", Ask},
		{"tree", ModeDefault, nil, "tree -L 2", Allow},
		{"tree -o", ModeDefault, nil, "tree -o out", Ask},
		{"go version", ModeDefault, nil, "go version", Allow},
		{"go list", ModeDefault, nil, "go list ./...", Allow},
		{"go env", ModeDefault, nil, "go env GOPATH", Allow},
		{"go env -w", ModeDefault, nil, "go env -w X=1", Ask},
		{"go build asks", ModeDefault, nil, "go build ./...", Ask},
		{"cat", ModeDefault, nil, "cat a b", Allow},
		{"dynamic command name", ModeDefault, nil, `"$CMD" x`, Ask},
		{"absolute path command", ModeDefault, nil, "/bin/ls", Ask},
		// redirections
		{"write redirect", ModeDefault, nil, "ls > out.txt", Ask},
		{"append redirect", ModeDefault, nil, "cat a >> b", Ask},
		{"redirect only", ModeDefault, nil, "> out.txt", Ask},
		{"redirect on subshell", ModeDefault, nil, "(ls) > out.txt", Ask},
		{"redirect to /dev/null", ModeDefault, nil, "ls 2>/dev/null", Allow},
		{"fd dup", ModeDefault, nil, "ls 2>&1", Allow},
		{"input redirect", ModeDefault, nil, "wc -l < a", Allow},
		{"allow echo + redirect to protected asks", ModeDefault, allowEcho, "echo x > .torno/config.toml", Ask},
		{"allow echo + append to protected asks", ModeAcceptEdits, allowEcho, "echo x >> .torno/config.toml", Ask},
		{"allow echo + redirect outside asks", ModeAcceptEdits, allowEcho, "echo x > /etc/passwd", Ask},
		{"allow echo + redirect dynamic asks", ModeAcceptEdits, allowEcho, "echo x > $OUT", Ask},
		{"allow echo + redirect inside acceptEdits allowed", ModeAcceptEdits, allowEcho, "echo x > out.txt", Allow},
		{"allow echo + redirect to /dev/null allowed", ModeDefault, allowEcho, "echo x > /dev/null", Allow},
		{"allow echo + deny Write wins", ModeDefault, []Rules{{Allow: []string{"Bash(echo *)"}, Deny: []string{"Write(.env)"}}}, "echo x > .env", Deny},
		{"allow echo + subshell redirect to protected asks", ModeAcceptEdits, allowEcho, "(echo x) > .torno/config.toml", Ask},
		// limits and failures
		{"sh -c not looked into", ModeDefault, nil, `sh -c "git push"`, Ask},
		{"parse error", ModeDefault, nil, "echo (", Ask},
		{"parse error still hits deny", ModeDefault, []Rules{{Deny: []string{"Bash(*)"}}}, "echo (", Deny},
		{"empty command", ModeDefault, nil, "", Ask},
		// modes
		{"plan read-only bash", ModePlan, nil, "ls | wc -l", Allow},
		{"plan non read-only", ModePlan, nil, "ls && rm x", Deny},
		{"plan ignores allow rule", ModePlan, allowTest, "go test ./...", Deny},
		{"bypass allows", ModeBypass, nil, "rm x", Allow},
		{"bypass honours deny", ModeBypass, denyPush, "ls && git push o", Deny},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(tc.mode, registry(t), root, tc.layers...)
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
