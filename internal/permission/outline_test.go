package permission

import (
	"path/filepath"
	"testing"

	"github.com/edunavata/torno/internal/tool"
)

// outlineRegistry has the outline tool, which the shared registry does not.
func outlineRegistry(t *testing.T) *tool.Registry {
	t.Helper()
	r := tool.NewRegistry()
	for _, ft := range []fakeTool{{"read", true}, {"outline", true}, {"edit", false}, {"bash", false}} {
		if err := r.Register(ft); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

// TestOutlineFollowsReadRules checks that outline is decided exactly as read:
// Read(...) rules, plan mode, the working-directory boundary, --add-dir and
// protected segments all reach it. There is no Outline(...) rule.
func TestOutlineFollowsReadRules(t *testing.T) {
	tests := []struct {
		name      string
		mode      Mode
		layers    []Rules
		path      string
		addReadTo string // directory passed to AddReadDirs
		want      Kind
	}{
		{"deny rule", ModeDefault, []Rules{{Deny: []string{"Read(secret/*)"}}}, "secret/a.go", "", Deny},
		{"ask rule", ModeDefault, []Rules{{Ask: []string{"Read(x/*)"}}}, "x/a.go", "", Ask},
		{"allow rule", ModeDefault, []Rules{{Allow: []string{"Read(pub/*)"}}}, "pub/a.go", "", Allow},
		{"plan mode inside", ModePlan, nil, "a.go", "", Allow},
		{"outside asks", ModeDefault, nil, "/etc/passwd", "", Ask},
		{"add-dir read", ModeDefault, nil, "a.go", "dir", Allow},
		{"below .git", ModeDefault, nil, ".git/config", "", Allow},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New(tc.mode, false, outlineRegistry(t), root, tc.layers...)
			if err != nil {
				t.Fatal(err)
			}
			if tc.addReadTo != "" {
				dir := t.TempDir()
				if err := c.AddReadDirs(dir); err != nil {
					t.Fatal(err)
				}
				tc.path = filepath.Join(dir, tc.path)
			}
			oc := c.Check(call("outline", `{"path":"`+tc.path+`"}`))
			rc := c.Check(call("read", `{"path":"`+tc.path+`"}`))
			if oc.Kind != tc.want {
				t.Errorf("outline = %v (%s), want %v", oc.Kind, oc.Reason, tc.want)
			}
			if oc.Kind != rc.Kind {
				t.Errorf("outline = %v (%s), read = %v (%s): must agree", oc.Kind, oc.Reason, rc.Kind, rc.Reason)
			}
		})
	}
}
