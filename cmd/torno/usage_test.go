package main

import (
	"os"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/ui/headless"
)

func TestUsageErrorExit64(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want int
	}{
		{"no args", nil, headless.ExitUsage},
		{"empty prompt", []string{"-p", ""}, headless.ExitUsage},
		{"bad output format", []string{"-p", "x", "--output-format", "yaml"}, headless.ExitUsage},
		{"unknown flag", []string{"-p", "x", "--nope"}, headless.ExitUsage},
		{"bad flag value", []string{"-p", "x", "--max-turns", "many"}, headless.ExitUsage},
		{"help", []string{"-h"}, headless.ExitOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr strings.Builder
			if got := run(tt.args, &stdout, &stderr); got != tt.want {
				t.Fatalf("run(%q) = %d, want %d; stderr: %s", tt.args, got, tt.want, stderr.String())
			}
			if tt.want != headless.ExitOK && stderr.Len() == 0 {
				t.Error("usage error printed nothing to stderr")
			}
		})
	}
	if headless.ExitUsage != 64 || headless.ExitMaxTurns != 2 {
		t.Errorf("ExitUsage = %d, ExitMaxTurns = %d; want 64 and 2", headless.ExitUsage, headless.ExitMaxTurns)
	}
}

// TestResumeMisuseIsUsageError checks the two ways --resume and --continue are
// misused: both together, and a --resume value that could name a file outside
// the session directory. Both are decided before anything is read or written,
// so they are usage errors (64) like any other bad flag.
func TestResumeMisuseIsUsageError(t *testing.T) {
	setHome(t, t.TempDir())
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"both flags", []string{"-p", "x", "--resume", "s", "--continue"},
			"torno: --resume and --continue are mutually exclusive"},
		{"continue before resume", []string{"-p", "x", "--continue", "--resume", "s"},
			"torno: --resume and --continue are mutually exclusive"},
		{"path separator", []string{"-p", "x", "--resume", "a/b"},
			`torno: invalid session id "a/b"`},
		{"path traversal", []string{"-p", "x", "--resume", "../s"},
			`torno: invalid session id "../s"`},
		{"backslash", []string{"-p", "x", "--resume", `a\b`},
			`torno: invalid session id "a\\b"`},
		{"dot", []string{"-p", "x", "--resume", "."},
			`torno: invalid session id "."`},
		{"dot dot", []string{"-p", "x", "--resume", ".."},
			`torno: invalid session id ".."`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr strings.Builder
			if got := run(tt.args, &stdout, &stderr); got != headless.ExitUsage {
				t.Fatalf("run(%q) = %d, want %d; stderr: %s", tt.args, got, headless.ExitUsage, stderr.String())
			}
			if stdout.Len() != 0 {
				t.Errorf("stdout = %q, want empty", stdout.String())
			}
			want := tt.want + "\nrun 'torno -h' for usage\n"
			if stderr.String() != want {
				t.Errorf("stderr = %q, want %q", stderr.String(), want)
			}
		})
	}
}

// TestHelpToStdout checks that -h prints the usage to stdout, leaves stderr
// empty and exits 0.
func TestHelpToStdout(t *testing.T) {
	var stdout, stderr strings.Builder
	if got := run([]string{"-h"}, &stdout, &stderr); got != headless.ExitOK {
		t.Fatalf("run(-h) = %d, want 0; stderr: %s", got, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want empty", stderr.String())
	}
	got := stdout.String()
	for _, want := range []string{
		"torno: a coding agent.",
		"usage:",
		"torno -p TASK [flags]",
		"torno models [flags]      (torno models -h for its flags)",
		"-p TASK",
		"Exit codes:",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("help = %q, want %q", got, want)
		}
	}
}

// TestUsageErrorMessages checks the exact wording of a bad command line: one
// error line and the hint to -h, both on stderr, and nothing on stdout.
func TestUsageErrorMessages(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"unknown flag", []string{"-p", "x", "--nope"}, "torno: unknown flag: --nope"},
		{"missing prompt", []string{"--model", "x"}, "torno: -p TASK is required"},
		{"empty prompt", []string{"-p", ""}, "torno: -p TASK is required"},
		{"bad format", []string{"-p", "x", "--output-format", "yaml"}, `torno: invalid --output-format "yaml": want text, json or stream-json`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr strings.Builder
			if got := run(tt.args, &stdout, &stderr); got != headless.ExitUsage {
				t.Fatalf("run(%q) = %d, want %d", tt.args, got, headless.ExitUsage)
			}
			if stdout.Len() != 0 {
				t.Errorf("stdout = %q, want empty", stdout.String())
			}
			lines := strings.Split(strings.TrimSuffix(stderr.String(), "\n"), "\n")
			if len(lines) != 2 {
				t.Fatalf("stderr lines = %d, want 2:\n%s", len(lines), stderr.String())
			}
			if lines[0] != tt.want {
				t.Errorf("stderr line 1 = %q, want %q", lines[0], tt.want)
			}
			if lines[1] != "run 'torno -h' for usage" {
				t.Errorf("stderr line 2 = %q, want the hint", lines[1])
			}
		})
	}
}

// TestVerboseNoColorEnv checks that NO_COLOR turns the verbose colors off.
func TestVerboseNoColorEnv(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	if useColor(os.Stderr) {
		t.Error("useColor with NO_COLOR set = true, want false")
	}
}
