package agent

import (
	"runtime"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/tool"
)

func TestSystemPrompt(t *testing.T) {
	reg := tool.NewRegistry()
	if err := reg.Register(okTool("read")); err != nil {
		t.Fatal(err)
	}
	got := SystemPrompt("/work/dir", reg)
	for _, want := range []string{"/work/dir", runtime.GOOS, "read"} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt lacks %q:\n%s", want, got)
		}
	}
}
