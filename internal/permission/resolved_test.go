package permission

import (
	"path/filepath"
	"testing"
)

func TestRulesOnResolvedPaths(t *testing.T) {
	cwd, outside := t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(cwd, "src", "real.go"))
	mustWrite(t, filepath.Join(outside, "secret"))
	mustLink(t, filepath.Join(outside, "secret"), filepath.Join(cwd, "src", "x"))
	allowSrc := Rules{Allow: []string{"Edit(src/**)", "Read(src/**)"}}
	denyOut := Rules{Deny: []string{"Edit(" + outside + "/**)"}}
	tests := []struct {
		name  string
		mode  Mode
		rules []Rules
		tool  string
		path  string
		want  Kind
	}{
		{"edit allowed on a real file", ModeDefault, []Rules{allowSrc}, "edit", "src/real.go", Allow},
		{"edit allow does not follow a link outside", ModeDefault, []Rules{allowSrc}, "edit", "src/x", Ask},
		{"read allow does not follow a link outside", ModeDefault, []Rules{allowSrc}, "read", "src/x", Ask},
		{"deny on the target holds through a link", ModeDefault, []Rules{allowSrc, denyOut}, "edit", "src/x", Deny},
		{"deny on the target holds in bypass", ModeBypass, []Rules{denyOut}, "edit", "src/x", Deny},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(tc.mode, false, registry(t), cwd, tc.rules...)
			if err != nil {
				t.Fatal(err)
			}
			in, _ := jsonPath(tc.path)
			if got := c.Check(call(tc.tool, in)); got.Kind != tc.want {
				t.Errorf("Check = %v (%s), want %v", got.Kind, got.Reason, tc.want)
			}
		})
	}
}

func TestRulesWithRootUnderSymlink(t *testing.T) {
	real := t.TempDir()
	mustWrite(t, filepath.Join(real, "src", "a.go"))
	link := filepath.Join(t.TempDir(), "root")
	mustLink(t, real, link)
	rules := Rules{Allow: []string{"Edit(src/**)"}, Deny: []string{"Edit(lib/**)"}}
	tests := []struct {
		name, path string
		want       Kind
	}{
		{"real file by relative path", "src/a.go", Allow},
		{"real file by link path", filepath.Join(link, "src", "a.go"), Allow},
		{"real file by real path", filepath.Join(real, "src", "a.go"), Allow},
		{"other dir asks", "other/a.go", Ask},
		{"deny rule through real path", filepath.Join(real, "lib", "a.go"), Deny},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(ModeDefault, false, registry(t), link, rules)
			if err != nil {
				t.Fatal(err)
			}
			in, _ := jsonPath(tc.path)
			if got := c.Check(call("edit", in)); got.Kind != tc.want {
				t.Errorf("Check = %v (%s), want %v", got.Kind, got.Reason, tc.want)
			}
		})
	}
}

func TestBashWrappedRules(t *testing.T) {
	rules := Rules{
		Allow: []string{"Bash(git *)", "Bash(exec *)", "Bash(timeout *)"},
		Deny:  []string{"Bash(git push *)"},
		Ask:   []string{"Bash(git commit *)"},
	}
	tests := []struct {
		cmd  string
		want Kind
	}{
		{"git push origin", Deny},
		{"exec git push origin", Deny},
		{"timeout 5 git push origin", Deny},
		{"timeout 5 git -C . push origin", Deny},
		{"nice -n 5 git push origin", Deny},
		{"builtin command git push origin", Deny},
		{"echo git push", Deny}, // accepted cost
		{"timeout 5 git commit -m x", Ask},
		{"exec git status", Allow}, // allow still matches the full command
		{"nice -n 5 git status", Ask},
	}
	for _, tc := range tests {
		t.Run(tc.cmd, func(t *testing.T) {
			c, err := New(ModeDefault, false, registry(t), t.TempDir(), rules)
			if err != nil {
				t.Fatal(err)
			}
			if got := c.Check(call("bash", bashCall(tc.cmd))); got.Kind != tc.want {
				t.Errorf("Check = %v (%s), want %v", got.Kind, got.Reason, tc.want)
			}
		})
	}
}
