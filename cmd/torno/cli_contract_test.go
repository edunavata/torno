package main

import (
	"runtime/debug"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/ui/headless"
)

func TestVersionFlag(t *testing.T) {
	// No config and no credentials: point HOME at an empty dir and unset the key.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("OPENROUTER_API_KEY", "")
	for _, args := range [][]string{{"--version"}, {"-V"}} {
		var stdout, stderr strings.Builder
		if got := run(args, &stdout, &stderr); got != headless.ExitOK {
			t.Fatalf("run(%q) = %d, want 0; stderr: %s", args, got, stderr.String())
		}
		out := stdout.String()
		if !strings.HasPrefix(out, "torno ") || strings.Count(out, "\n") != 1 || !strings.HasSuffix(out, "\n") {
			t.Errorf("run(%q) stdout = %q, want one line 'torno ...'", args, out)
		}
		if stderr.Len() != 0 {
			t.Errorf("run(%q) stderr = %q, want empty", args, stderr.String())
		}
	}

	tests := []struct {
		name string
		info *debug.BuildInfo
		ok   bool
		want string
	}{
		{"no build info", nil, false, "torno devel"},
		{"devel without vcs", &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}}, true, "torno devel"},
		{"clean", &debug.BuildInfo{Main: debug.Module{Version: "v1.2.3"}, Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "0123456789abcdef"}, {Key: "vcs.modified", Value: "false"}}}, true, "torno v1.2.3 (0123456)"},
		{"dirty", &debug.BuildInfo{Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "0123456789abcdef"}, {Key: "vcs.modified", Value: "true"}}}, true, "torno devel (0123456, dirty)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := versionLine(tt.info, tt.ok); got != tt.want {
				t.Errorf("versionLine = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestHelpListsAllExitCodes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	var stdout, stderr strings.Builder
	if got := run([]string{"-h"}, &stdout, &stderr); got != headless.ExitOK {
		t.Fatalf("run(-h) = %d, want 0", got)
	}
	got := stdout.String()
	for _, code := range []string{"0", "1", "2", "3", "4", "5", "64", "130"} {
		if !strings.Contains(got, "\n  "+code+" ") {
			t.Errorf("help does not list exit code %s:\n%s", code, got)
		}
	}
	for _, want := range []string{
		"Task and session:", "Safety and budget:", "Output:",
		"--max-cost USD", "--max-turns N", "--permission-mode MODE", "--allow RULE", "--output-format FORMAT",
		"-v, --verbose", "-V, --version", "one JSON event per line",
		"torno sandbox -- CMD",
		home + "/.config/torno/config.toml",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("help does not contain %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "float") || strings.Contains(got, "duration") {
		t.Errorf("help looks like a raw flag dump:\n%s", got)
	}
}

// TestStrayArgumentAfterPromptIsUsageError checks the two ways a command line
// can carry more than the task: a -p value that looks like a flag (Go's flag
// package would take "-v" as the task of `torno -p -v "task"` and drop "task"),
// and any argument left over after the prompt (parsing stops at the first
// non-flag word, so `torno -p "task" extra` would silently ignore "extra").
// Both are usage errors naming the argument, and neither touches the model.
func TestStrayArgumentAfterPromptIsUsageError(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("OPENROUTER_API_KEY", "")
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"prompt that looks like a flag", []string{"-p", "-v", "task"},
			`torno: -p value "-v" looks like a flag; put the prompt right after -p`},
		{"long prompt that looks like a flag", []string{"-p", "--model=x", "task"},
			`torno: -p value "--model=x" looks like a flag; put the prompt right after -p`},
		{"argument after the prompt", []string{"-p", "task", "extra"},
			`torno: unexpected argument "extra"; the task is the value of -p, with nothing after it`},
		{"first of two arguments after the prompt", []string{"-p", "task", "one", "two"},
			`torno: unexpected argument "one"; the task is the value of -p, with nothing after it`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr strings.Builder
			if got := run(tt.args, &stdout, &stderr); got != headless.ExitUsage {
				t.Fatalf("run(%q) = %d, want 64; stderr: %s", tt.args, got, stderr.String())
			}
			want := tt.want + "\nrun 'torno -h' for usage\n"
			if stderr.String() != want {
				t.Errorf("stderr = %q, want %q", stderr.String(), want)
			}
			if stdout.Len() != 0 {
				t.Errorf("stdout = %q, want empty", stdout.String())
			}
		})
	}
}

func TestUnknownFlagEchoesToken(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"long", []string{"-p", "x", "--bogus"}, "torno: unknown flag: --bogus"},
		{"long with value", []string{"-p", "x", "--bogus=1"}, "torno: unknown flag: --bogus"},
		{"short", []string{"-p", "x", "-z"}, "torno: unknown flag: -z"},
		{"missing value short", []string{"-p"}, "torno: flag needs a value: -p"},
		{"missing value long", []string{"-p", "x", "--model"}, "torno: flag needs a value: --model"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr strings.Builder
			if got := run(tt.args, &stdout, &stderr); got != headless.ExitUsage {
				t.Fatalf("run(%q) = %d, want 64", tt.args, got)
			}
			want := tt.want + "\nrun 'torno -h' for usage\n"
			if stderr.String() != want {
				t.Errorf("stderr = %q, want %q", stderr.String(), want)
			}
			if stdout.Len() != 0 {
				t.Errorf("stdout = %q, want empty", stdout.String())
			}
		})
	}
}
