package permission

import (
	"os"
	"path/filepath"
	"testing"
)

// grepPatternChecker builds a Checker rooted at a temp directory with src/ and
// f files, so only the operands of the tested command can take the call out.
func grepPatternChecker(t *testing.T, rules ...Rules) *Checker {
	t.Helper()
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeInDir(t, cwd, "f")
	writeInDir(t, cwd, "src/app.go")
	c, err := New(ModeDefault, false, registry(t), cwd, rules...)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func writeInDir(t *testing.T, dir, name string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestGrepPatternNotAPath(t *testing.T) {
	tests := []string{
		`grep -rn '/tmp/' .`,
		`grep -rn "/tmp/" src`,
		`rg '/etc/passwd' .`,
		`rg -n 'a/../b' .`,
		`grep -e '/tmp/' -r .`,
		`grep -E '^/usr/(bin|lib)' f`,
		`grep -rn -- '/tmp/' .`,
		`grep --regexp=/tmp/ -r .`,
		`grep '/tmp/'`,
		`grep -rn --include='*.go' '/tmp/' .`,
	}
	c := grepPatternChecker(t)
	for _, cmd := range tests {
		t.Run(cmd, func(t *testing.T) {
			if got := c.Check(call("bash", bashCall(cmd))); got.Kind != Allow {
				t.Errorf("Check(%q) = %v (%s), want Allow", cmd, got.Kind, got.Reason)
			}
		})
	}
}

func TestGrepPathOperandsStillChecked(t *testing.T) {
	tests := []string{
		`grep -rn x /etc`,
		`grep '/tmp/' /etc/passwd`,
		`grep -e x /etc/hosts`,
		`rg -e a -e b /etc`,
		`grep x ../out`,
	}
	c := grepPatternChecker(t)
	for _, cmd := range tests {
		t.Run(cmd, func(t *testing.T) {
			if got := c.Check(call("bash", bashCall(cmd))); got.Kind != Ask {
				t.Errorf("Check(%q) = %v (%s), want Ask", cmd, got.Kind, got.Reason)
			}
		})
	}

	t.Run("deny on a path operand", func(t *testing.T) {
		c := grepPatternChecker(t, Rules{Deny: []string{"Read(/etc/**)"}})
		if got := c.Check(call("bash", bashCall("grep x /etc/passwd"))); got.Kind != Deny {
			t.Errorf("Check = %v (%s), want Deny", got.Kind, got.Reason)
		}
	})
}

func TestGrepUnknownOptionKeepsPathCheck(t *testing.T) {
	tests := []string{
		`grep -f /etc/shadow x`,
		`grep -m 5 -rn /etc/passwd .`,
		`grep -A 2 x /etc/hosts`,
		`rg --files /etc`,
		`rg -g '*.go' /tmp/ .`,
	}
	c := grepPatternChecker(t)
	for _, cmd := range tests {
		t.Run(cmd, func(t *testing.T) {
			if got := c.Check(call("bash", bashCall(cmd))); got.Kind != Ask {
				t.Errorf("Check(%q) = %v (%s), want Ask", cmd, got.Kind, got.Reason)
			}
		})
	}
}
