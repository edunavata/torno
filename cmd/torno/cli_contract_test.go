package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/edunavata/torno/internal/ui/headless"
)

func TestVersionFlag(t *testing.T) {
	// No config and no credentials: point HOME at an empty dir and unset the key.
	setHome(t, t.TempDir())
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
	setHome(t, home)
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

// TestHelpNamesConfigAndStateEnv checks that --help says where the user config
// and the state live, naming the variable that moves each of them, and that the
// --add-dir description starts where the other descriptions of its block do.
func TestHelpNamesConfigAndStateEnv(t *testing.T) {
	home, state := t.TempDir(), t.TempDir()
	setHome(t, home)
	t.Setenv("XDG_STATE_HOME", state)
	var out strings.Builder
	printHelp(&out)
	help := out.String()
	for _, want := range []string{
		"XDG_CONFIG_HOME", home + "/.config/torno/config.toml",
		"XDG_STATE_HOME", filepath.Join(state, "torno"),
	} {
		if !strings.Contains(help, want) {
			t.Errorf("help does not contain %q:\n%s", want, help)
		}
	}

	// column is where the description of the line starting with prefix begins.
	column := func(prefix string) int {
		i := strings.Index(help, prefix)
		if i < 0 {
			t.Fatalf("help does not list %q", prefix)
		}
		line, _, _ := strings.Cut(help[i:], "\n")
		rest := strings.TrimLeft(line[len(prefix):], " ")
		return len(line) - len(rest)
	}
	want := column("  --permission-mode MODE")
	for _, prefix := range []string{"  --max-turns N", "  --max-cost USD", "  --add-dir DIR"} {
		if got := column(prefix); got != want {
			t.Errorf("%q description at column %d, other flags at %d:\n%s", prefix, got, want, help)
		}
	}
}

// TestSetupErrorPrintsResultObject checks that a failure after flag parsing is
// reported like the end of a run: the machine-readable formats print the result
// object and the exit code is 1.
func TestSetupErrorPrintsResultObject(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	for _, format := range []string{headless.FormatJSON, headless.FormatStreamJSON} {
		t.Run(format, func(t *testing.T) {
			args := []string{"-p", "task", "--resume", "nope", "--output-format", format}
			var stdout, stderr strings.Builder
			if got := run(args, &stdout, &stderr); got != headless.ExitError {
				t.Fatalf("run(%q) = %d, want %d; stderr: %s", args, got, headless.ExitError, stderr.String())
			}
			out := stdout.String()
			if strings.Count(out, "\n") != 1 || !strings.HasSuffix(out, "\n") {
				t.Fatalf("stdout = %q, want one result object line", out)
			}
			var res struct {
				Type    string `json:"type"`
				Subtype string `json:"subtype"`
				IsError bool   `json:"is_error"`
				Error   string `json:"error"`
			}
			if err := json.Unmarshal([]byte(out), &res); err != nil {
				t.Fatalf("stdout is not a result object: %v; stdout: %q", err, out)
			}
			if res.Type != "result" || res.Subtype != "error_during_execution" || !res.IsError || res.Error == "" {
				t.Errorf("result = %+v, want an error_during_execution result", res)
			}
		})
	}
}

// TestSignalBeforeBuildExits130 checks the exit code of a signal that arrives
// while setup runs: whatever it interrupted, the run reports the cancellation
// and exits 130, not the setup error the interrupted step left behind. Every
// setup error goes through setupFail, so the test drives it with the context of
// a real SIGTERM.
func TestSignalBeforeBuildExits130(t *testing.T) {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatalf("kill: %v", err)
	}
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("SIGTERM did not cancel the context")
	}

	init := headless.Init{Model: "v/m", SessionID: "s", SessionPath: "/tmp/s.jsonl"}
	var stdout strings.Builder
	if got := setupFail(ctx, &stdout, headless.FormatJSON, "task", init, errors.New("state dir: boom")); got != headless.ExitCancelled {
		t.Fatalf("cancelled setup = %d, want %d; stdout: %s", got, headless.ExitCancelled, stdout.String())
	}
	var res struct {
		Type    string `json:"type"`
		Subtype string `json:"subtype"`
		IsError bool   `json:"is_error"`
		Error   string `json:"error"`
		Model   string `json:"model"`
		Session string `json:"session_id"`
	}
	if err := json.Unmarshal([]byte(stdout.String()), &res); err != nil {
		t.Fatalf("stdout is not a result object: %v; stdout: %q", err, stdout.String())
	}
	if res.Type != "result" || res.Subtype != "cancelled" || !res.IsError || res.Error != "cancelled" {
		t.Errorf("result = %+v, want a cancelled result", res)
	}
	if res.Model != init.Model || res.Session != init.SessionID {
		t.Errorf("result = %+v, want model %q and session %q", res, init.Model, init.SessionID)
	}

	// Without a signal the same failure is the setup error itself: exit 1.
	var plain strings.Builder
	if got := setupFail(context.Background(), &plain, headless.FormatJSON, "task", init, errors.New("state dir: boom")); got != headless.ExitError {
		t.Fatalf("setup error = %d, want %d", got, headless.ExitError)
	}
	var errRes struct {
		Subtype string `json:"subtype"`
		Error   string `json:"error"`
	}
	if err := json.Unmarshal([]byte(plain.String()), &errRes); err != nil {
		t.Fatalf("stdout is not a result object: %v; stdout: %q", err, plain.String())
	}
	if errRes.Subtype != "error_during_execution" || errRes.Error != "state dir: boom" {
		t.Errorf("result = %+v, want the setup error", errRes)
	}
}

// TestUsageListsEveryRegisteredFlag keeps the hand-written usage texts in sync
// with the flag sets: every flag that parses is a flag a user can read about.
func TestUsageListsEveryRegisteredFlag(t *testing.T) {
	setHome(t, t.TempDir())
	var help strings.Builder
	printHelp(&help)
	var models modelsOptions
	usages := []struct {
		name  string
		usage string
		fs    *flag.FlagSet
	}{
		{"helpText", help.String(), newFlagSet(&options{})},
		{"modelsUsage", modelsUsage, newModelsFlagSet(&models)},
	}
	for _, u := range usages {
		t.Run(u.name, func(t *testing.T) {
			u.fs.VisitAll(func(f *flag.Flag) {
				if !mentionsFlag(u.usage, f.Name) {
					t.Errorf("%s does not list -%s", u.name, f.Name)
				}
			})
		})
	}
	if !strings.Contains(modelsUsage, "--config") {
		t.Error("modelsUsage does not list --config")
	}
}

// mentionsFlag reports whether a usage text lists a flag as the token "-x" for
// a one-letter flag and "--name" otherwise, alone and not inside a longer flag
// name (the "-v" of "--verbose" does not count as the flag -v).
func mentionsFlag(usage, name string) bool {
	token := "--" + name
	if len(name) == 1 {
		token = "-" + name
	}
	for i := 0; ; {
		j := strings.Index(usage[i:], token)
		if j < 0 {
			return false
		}
		i += j
		before, after := byte(' '), byte(' ')
		if i > 0 {
			before = usage[i-1]
		}
		if end := i + len(token); end < len(usage) {
			after = usage[end]
		}
		if !flagNameChar(before) && !flagNameChar(after) {
			return true
		}
		i += len(token)
	}
}

// flagNameChar reports whether c can extend a flag name, so a token touching it
// is part of a longer name.
func flagNameChar(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	}
	return c == '-' || c == '_'
}

// TestStrayArgumentAfterPromptIsUsageError checks the two ways a command line
// can carry more than the task: a -p value that looks like a flag (Go's flag
// package would take "-v" as the task of `torno -p -v "task"` and drop "task"),
// and any argument left over after the prompt (parsing stops at the first
// non-flag word, so `torno -p "task" extra` would silently ignore "extra").
// Both are usage errors naming the argument, and neither touches the model.
func TestStrayArgumentAfterPromptIsUsageError(t *testing.T) {
	setHome(t, t.TempDir())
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

// TestPermissionModeUsageError checks that a --permission-mode that is not a
// profile is refused before anything else runs: exit 64, one error line naming
// the profiles (D-033), and nothing on stdout.
func TestPermissionModeUsageError(t *testing.T) {
	setHome(t, t.TempDir())
	t.Setenv("OPENROUTER_API_KEY", "")
	for _, mode := range []string{"default", "acceptEdits", "bypass", "x"} {
		var stdout, stderr strings.Builder
		args := []string{"-p", "task", "--permission-mode", mode}
		if got := run(args, &stdout, &stderr); got != headless.ExitUsage {
			t.Errorf("run(%q) = %d, want 64; stderr: %s", args, got, stderr.String())
		}
		want := fmt.Sprintf("torno: unknown permission mode %q: use plan, ask or edit\nrun 'torno -h' for usage\n", mode)
		if stderr.String() != want {
			t.Errorf("run(%q) stderr = %q, want %q", args, stderr.String(), want)
		}
		if stdout.Len() != 0 {
			t.Errorf("run(%q) stdout = %q, want empty", args, stdout.String())
		}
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
