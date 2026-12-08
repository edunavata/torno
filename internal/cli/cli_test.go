package cli

import (
	"bytes"
	"errors"
	"os"
	"runtime/debug"
	"testing"
)

// TestParseError checks the rewording of the flag package's errors and the
// token it quotes: as typed, without "=value", the first match for an unknown
// flag and the last one for a flag missing its value.
func TestParseError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		args []string
		want string
	}{
		{"unknown flag as typed", errors.New("flag provided but not defined: -bogus"),
			[]string{"-p", "x", "--bogus"}, "unknown flag: --bogus"},
		{"unknown flag with a value", errors.New("flag provided but not defined: -bogus"),
			[]string{"--bogus=1"}, "unknown flag: --bogus"},
		{"unknown flag with a single dash", errors.New("flag provided but not defined: -bogus"),
			[]string{"-bogus"}, "unknown flag: -bogus"},
		{"unknown flag before the terminator", errors.New("flag provided but not defined: -bogus"),
			[]string{"--", "--bogus"}, "unknown flag: -bogus"},
		{"unknown flag, first match", errors.New("flag provided but not defined: -seed"),
			[]string{"-seed", "--seed"}, "unknown flag: -seed"},
		{"missing value", errors.New("flag needs an argument: -tasks"),
			[]string{"--tasks"}, "flag needs a value: --tasks"},
		{"missing value, last match", errors.New("flag needs an argument: -seed"),
			[]string{"-seed", "--seed"}, "flag needs a value: --seed"},
		{"missing value not in args", errors.New("flag needs an argument: -tasks"),
			[]string{"-p", "x"}, "flag needs a value: -tasks"},
		{"other error unchanged", errors.New("invalid value \"x\""),
			[]string{"-j", "x"}, `invalid value "x"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ParseError(tt.err, tt.args).Error(); got != tt.want {
				t.Errorf("ParseError = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestUsageError checks the usage-error template: one error line naming the
// program and the hint to -h, both to the writer.
func TestUsageError(t *testing.T) {
	var buf bytes.Buffer
	UsageError(&buf, "torno-eval", errors.New("unknown flag: --nope"))
	want := "torno-eval: unknown flag: --nope\nrun 'torno-eval -h' for usage\n"
	if got := buf.String(); got != want {
		t.Errorf("UsageError = %q, want %q", got, want)
	}
}

// TestVersionLine checks the --version line of the three programs: the module
// version, the short vcs revision and the dirty mark.
func TestVersionLine(t *testing.T) {
	rev := []debug.BuildSetting{
		{Key: "vcs.revision", Value: "0123456789abcdef"},
		{Key: "vcs.modified", Value: "false"},
	}
	tests := []struct {
		name string
		prog string
		info *debug.BuildInfo
		ok   bool
		want string
	}{
		{"no build info", "torno", nil, false, "torno devel"},
		{"devel without vcs", "torno", &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}}, true, "torno devel"},
		{"clean", "torno", &debug.BuildInfo{Main: debug.Module{Version: "v1.2.3"}, Settings: rev}, true, "torno v1.2.3 (0123456)"},
		{"dirty", "torno", &debug.BuildInfo{Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "0123456789abcdef"}, {Key: "vcs.modified", Value: "true"}}}, true, "torno devel (0123456, dirty)"},
		{"short revision kept", "torno", &debug.BuildInfo{Main: debug.Module{Version: "v1.2.3"}, Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "abc"}}}, true, "torno v1.2.3 (abc)"},
		{"no build info for another program", "torno-watch", nil, false, "torno-watch devel"},
		{"clean for another program", "torno-eval", &debug.BuildInfo{Main: debug.Module{Version: "v1.2.3"}, Settings: rev}, true, "torno-eval v1.2.3 (0123456)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := VersionLine(tt.prog, tt.info, tt.ok); got != tt.want {
				t.Errorf("VersionLine = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestVersion checks the module version alone: "devel" unless the build
// carries one.
func TestVersion(t *testing.T) {
	tests := []struct {
		name string
		info *debug.BuildInfo
		ok   bool
		want string
	}{
		{"no build info", nil, false, "devel"},
		{"devel", &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}}, true, "devel"},
		{"empty version", &debug.BuildInfo{}, true, "devel"},
		{"tagged", &debug.BuildInfo{Main: debug.Module{Version: "v1.2.3"}}, true, "v1.2.3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Version(tt.info, tt.ok); got != tt.want {
				t.Errorf("Version = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestNoColorWhenNotTTY checks that colors are off unless the writer is a
// terminal and NO_COLOR is unset.
func TestNoColorWhenNotTTY(t *testing.T) {
	var buf bytes.Buffer
	if IsTTY(&buf) {
		t.Error("IsTTY(buffer) = true, want false")
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if IsTTY(w) {
		t.Error("IsTTY(pipe) = true, want false")
	}
	f, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if IsTTY(f) {
		t.Error("IsTTY(file) = true, want false")
	}
	if UseColor(&buf) {
		t.Error("UseColor(buffer) = true, want false")
	}
	if UseColor(w) {
		t.Error("UseColor(pipe) = true, want false")
	}

	t.Setenv("NO_COLOR", "1")
	if UseColor(&buf) {
		t.Error("UseColor with NO_COLOR set = true, want false")
	}
}
