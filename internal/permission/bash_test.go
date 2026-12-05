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
		{"allow rule with VAR prefix", ModeDefault, allowTest, "FOO=x go test ./...", Allow},
		{"allow + read-only", ModeDefault, allowTest, "go test ./... && git status", Allow},
		{"allow + unknown asks", ModeDefault, allowTest, "go test ./... && rm -rf x", Ask},
		{"VAR prefix removes read-only", ModeDefault, nil, "LD_PRELOAD=x ls", Ask},
		{"VAR prefix does not make rm read-only", ModeDefault, nil, "FOO=x rm a", Ask},
		{"ask rule beats read-only", ModeDefault, []Rules{{Ask: []string{"Bash(git log *)"}}}, "git log -1", Ask},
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
