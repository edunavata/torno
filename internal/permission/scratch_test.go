package permission

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/scratch"
)

// With a scratch directory, a tool call on /tmp is decided like one on a file in
// the working directory; a path that resolves outside the scratch directory is
// denied; without it /tmp stays outside the working directory.
func TestScratchPaths(t *testing.T) {
	cwd := t.TempDir()
	if !strings.HasPrefix(cwd, "/tmp/") {
		t.Skip("the working directory of this test is not under /tmp")
	}
	if err := os.MkdirAll(filepath.Join(cwd, ".git", "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	rule := func(r ...string) []Rules { return []Rules{{Allow: r}} }
	tests := []struct {
		name    string
		mode    Mode
		layers  []Rules
		noScr   bool
		call    string
		path    string
		link    string // created in the scratch dir as /tmp/<name>, pointing at the target
		target  string
		want    Kind
		wantMsg string
	}{
		{name: "ask read", mode: ModeAsk, call: "read", path: "/tmp/a/b.go", want: Allow},
		{name: "ask glob dir", mode: ModeAsk, call: "glob", path: "/tmp", want: Allow},
		{name: "ask write asks like the working directory", mode: ModeAsk, call: "write", path: "/tmp/a.go", want: Ask, wantMsg: reasonNoEdits},
		{name: "edit write", mode: ModeEdit, call: "write", path: "/tmp/a.go", want: Allow, wantMsg: reasonEditProfile},
		{name: "edit edit", mode: ModeEdit, call: "edit", path: "/tmp/a/b.go", want: Allow},
		{name: "plan read", mode: ModePlan, call: "read", path: "/tmp/a.go", want: Allow},
		{name: "plan write stays read-only", mode: ModePlan, call: "write", path: "/tmp/a.go", want: Deny, wantMsg: reasonPlan},
		{name: "protected names are not protected in scratch", mode: ModeEdit, call: "write", path: "/tmp/x/.git/config", want: Allow},
		{name: "working directory under /tmp is not scratch", mode: ModeEdit, call: "write", path: filepath.Join(cwd, "f.go"), want: Allow},
		{name: "protected path of the working directory still asks", mode: ModeEdit, call: "write", path: filepath.Join(cwd, ".git", "config"), want: Ask, wantMsg: "protected path"},
		{name: "relative path is the working directory", mode: ModeEdit, call: "write", path: "tmp/a.go", want: Allow},
		{name: "outside /tmp still asks", mode: ModeEdit, call: "write", path: "/etc/x", want: Ask},
		{name: "deny rule sees the /tmp path", mode: ModeEdit, layers: []Rules{{Deny: []string{"Write(/tmp/secret/*)"}}}, call: "write", path: "/tmp/secret/k", want: Deny},
		{name: "allow rule sees the /tmp path", mode: ModeAsk, layers: rule("Write(/tmp/ok/*)"), call: "write", path: "/tmp/ok/k", want: Allow},
		{name: "symlink to a file outside", mode: ModeEdit, call: "write", path: "/tmp/l", link: "l", target: filepath.Join(outside, "bashrc"), want: Deny, wantMsg: "outside the session scratch"},
		{name: "symlink to a file outside, read", mode: ModeAsk, call: "read", path: "/tmp/l", link: "l", target: filepath.Join(outside, "bashrc"), want: Deny},
		{name: "symlink parent outside", mode: ModeEdit, call: "write", path: "/tmp/d/new.go", link: "d", target: outside, want: Deny},
		{name: "symlink into a protected path", mode: ModeEdit, call: "write", path: "/tmp/h", link: "h", target: filepath.Join(cwd, ".git", "hooks", "pre-commit"), want: Deny},
		{name: "symlink to a directory outside, grep", mode: ModeAsk, call: "grep", path: "/tmp/d", link: "d", target: outside, want: Deny},
		{name: "no scratch: read asks", mode: ModeAsk, noScr: true, call: "read", path: "/tmp/a.go", want: Ask, wantMsg: "outside the working directory"},
		{name: "no scratch: edit-profile write asks", mode: ModeEdit, noScr: true, call: "write", path: "/tmp/a.go", want: Ask},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(tc.mode, true, registry(t), cwd, tc.layers...)
			if err != nil {
				t.Fatal(err)
			}
			if !tc.noScr {
				d, err := scratch.New(cwd)
				if err != nil {
					t.Fatal(err)
				}
				defer d.Close()
				c.SetScratch(d)
				if tc.link != "" {
					if err := os.Symlink(tc.target, filepath.Join(d.Host(), tc.link)); err != nil {
						t.Fatal(err)
					}
				}
			}
			got := c.Check(call(tc.call, `{"path":"`+tc.path+`"}`))
			if got.Kind != tc.want || !strings.Contains(got.Reason, tc.wantMsg) {
				t.Errorf("Check(%s %s) = %v (%s), want %v containing %q", tc.call, tc.path, got.Kind, got.Reason, tc.want, tc.wantMsg)
			}
		})
	}
}

// A bash command is decided as before: the scratch mapping is for tool calls.
func TestScratchLeavesBashAlone(t *testing.T) {
	cwd := t.TempDir()
	d, err := scratch.New(cwd)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	c, err := New(ModeAsk, false, registry(t), cwd)
	if err != nil {
		t.Fatal(err)
	}
	c.SetScratch(d)
	if got := c.Check(call("bash", `{"command":"cat /tmp/zzz-not-scratch"}`)); got.Kind != Ask {
		t.Errorf("cat of a /tmp file = %v (%s), want ask", got.Kind, got.Reason)
	}
}
