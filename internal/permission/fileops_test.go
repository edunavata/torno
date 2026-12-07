package permission

import (
	"path/filepath"
	"testing"
)

// In the ask profile a bash file operation is a non-read-only command like any
// other: it asks unless an allow rule matches, and a deny or ask rule still
// applies. The narrowing that used to auto-allow plain operations (T52) is gone
// with acceptEdits (T134).
func TestFileOpsAsk(t *testing.T) {
	cwd := t.TempDir()
	mustWrite(t, filepath.Join(cwd, "x"))
	tests := []struct {
		name   string
		layers []Rules
		cmd    string
		want   Kind
	}{
		{"rm asks", nil, "rm x", Ask},
		{"mkdir asks", nil, "mkdir d", Ask},
		{"mv asks", nil, "mv a b", Ask},
		{"rm outside the root asks", nil, "rm /etc/x", Ask},
		{"rm allowed by rule", []Rules{{Allow: []string{"Bash(rm *)"}}}, "rm x", Allow},
		{"rm denied by rule", []Rules{{Deny: []string{"Bash(rm *)"}}}, "rm x", Deny},
		{"rm asked by rule", []Rules{{Ask: []string{"Bash(rm *)"}}}, "rm x", Ask},
		{"allow for another command does not lift rm", []Rules{{Allow: []string{"Bash(echo *)"}}}, "rm x", Ask},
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

// Commands that run other commands from a string are never read-only: whatever
// they are given, find -exec, find -delete and xargs ask.
func TestNestedExecNotReadOnly(t *testing.T) {
	cwd := t.TempDir()
	mustWrite(t, filepath.Join(cwd, "x.go"))
	tests := []struct {
		name string
		cmd  string
		want Kind
	}{
		{"find -exec rm", "find . -exec rm {} \\;", Ask},
		{"find -execdir rm", "find . -execdir rm {} +", Ask},
		{"find -delete", "find . -delete", Ask},
		{"xargs rm", "xargs rm", Ask},
		{"xargs of a read-only command", "xargs cat", Ask},
		{"plain find stays read-only", "find . -name x.go", Allow},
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
