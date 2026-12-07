package permission

import (
	"context"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/agent"
)

func TestBefore(t *testing.T) {
	c, err := New(ModeDefault, false, registry(t), root, Rules{Deny: []string{"Bash(git push *)"}, Allow: []string{"Bash(go test *)"}})
	if err != nil {
		t.Fatal(err)
	}
	before := Before(c)
	tests := []struct {
		cmd  string
		want agent.Decision
	}{
		{"go test ./...", agent.Decision{}},
		{"rm x", agent.Decision{Ask: true}},
		{"git push o", agent.Decision{Deny: true}},
	}
	for _, tc := range tests {
		got, err := before(context.Background(), call("bash", bashCall(tc.cmd)))
		if err != nil {
			t.Fatal(err)
		}
		if got.Deny != tc.want.Deny || got.Ask != tc.want.Ask || (tc.want.Deny && !strings.Contains(got.Reason, "git push")) {
			t.Errorf("%s: got %+v, want %+v", tc.cmd, got, tc.want)
		}
	}
}
