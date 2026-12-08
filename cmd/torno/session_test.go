package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/edunavata/torno/internal/agent"
	"github.com/edunavata/torno/internal/cli"
	"github.com/edunavata/torno/internal/config"
	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/llm/catalog"
	"github.com/edunavata/torno/internal/netproxy"
	"github.com/edunavata/torno/internal/permission"
	"github.com/edunavata/torno/internal/session"
	"github.com/edunavata/torno/internal/shell"
	"github.com/edunavata/torno/internal/tool"
	"github.com/edunavata/torno/internal/tool/builtin"
	"github.com/edunavata/torno/internal/ui/headless"
)

func mk(t *testing.T, dir, id, cwd string, age time.Duration) {
	t.Helper()
	w, err := session.Create(dir, id, session.Meta{CWD: cwd})
	if err != nil {
		t.Fatal(err)
	}
	w.Close()
	mt := time.Now().Add(-age)
	if err := os.Chtimes(filepath.Join(dir, id+".jsonl"), mt, mt); err != nil {
		t.Fatal(err)
	}
}

func TestFindSession(t *testing.T) {
	dir := t.TempDir()
	mk(t, dir, "mine-old", "/a/b", 3*time.Hour)
	mk(t, dir, "mine-new", "/a/b", 2*time.Hour)
	mk(t, dir, "other-newest", "/a-b", time.Hour) // same Dir, different cwd
	if err := os.WriteFile(filepath.Join(dir, "bad.jsonl"), []byte("not json\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, cwd, resume string
		cont              bool
		want              string
		wantErr           bool
	}{
		{"new session", "/a/b", "", false, "", false},
		{"continue skips other cwd", "/a/b", "", true, "mine-new", false},
		{"continue none matches", "/x", "", true, "", true},
		{"resume ok", "/a/b", "mine-old", false, "mine-old", false},
		{"resume wrong cwd", "/a/b", "other-newest", false, "", true},
		{"resume missing", "/a/b", "nope", false, "", true},
		{"resume path traversal", "/a/b", "../x", false, "", true},
		{"both flags", "/a/b", "mine-old", true, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := findSession(dir, tt.cwd, tt.resume, tt.cont)
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Errorf("got %q, %v; want %q, err=%v", got, err, tt.want, tt.wantErr)
			}
		})
	}
	t.Run("continue with no dir", func(t *testing.T) {
		if _, err := findSession(filepath.Join(dir, "missing"), "/a/b", "", true); err == nil {
			t.Error("want error")
		}
	})
}

// TestSessionMetaRecordsBuildVersion checks that a new session's meta line
// carries the build version of the process (the --version line) and not the
// "dev" placeholder it used to hard-code.
func TestSessionMetaRecordsBuildVersion(t *testing.T) {
	info, ok := debug.ReadBuildInfo()
	version := cli.VersionLine("torno", info, ok)
	if !strings.HasPrefix(version, "torno ") {
		t.Fatalf("VersionLine = %q, want a 'torno ...' line", version)
	}
	dir, cwd := t.TempDir(), "/w"
	w, history, ids, err := openSession(buildOpts{sessDir: dir, sessionID: "s", version: version}, cwd, "v/m")
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 0 || len(ids) != 0 {
		t.Fatalf("new session history = %+v, ids = %v; want empty", history, ids)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	m, err := readMeta(filepath.Join(dir, "s.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if m.Torno != version {
		t.Errorf("meta.torno = %q, want the build version %q", m.Torno, version)
	}
	if m.Torno == "dev" {
		t.Error(`meta.torno = "dev", want the build version`)
	}
	if m.Model != "v/m" || m.CWD != cwd {
		t.Errorf("meta = %+v, want model v/m and cwd %s", m, cwd)
	}
}

func TestPermMode(t *testing.T) {
	for _, tt := range []struct{ flag, cfg, want string }{
		{"", "", ""}, {"", "plan", "plan"}, {"bypass", "plan", "bypass"},
	} {
		if got := permMode(tt.flag, tt.cfg); got != tt.want {
			t.Errorf("permMode(%q,%q) = %q", tt.flag, tt.cfg, got)
		}
	}
}

func TestStringList(t *testing.T) {
	var l stringList
	_ = l.Set("Bash(go test *)")
	_ = l.Set("Read")
	if len(l) != 2 || l.String() != "Bash(go test *),Read" {
		t.Errorf("%v", l)
	}
}

func TestValidFormat(t *testing.T) {
	for _, tt := range []struct {
		format string
		want   bool
	}{
		{headless.FormatText, true},
		{headless.FormatJSON, true},
		{headless.FormatStreamJSON, true},
		{"", false},
		{"xml", false},
	} {
		if got := validFormat(tt.format); got != tt.want {
			t.Errorf("validFormat(%q) = %v, want %v", tt.format, got, tt.want)
		}
	}
}

func TestNewChecker(t *testing.T) {
	cwd := t.TempDir()
	reg := tool.NewRegistry()
	if err := reg.Register(builtin.NewBash(cwd, shell.Local{})); err != nil {
		t.Fatal(err)
	}
	call := func(cmd string) llm.ToolCall {
		in, _ := json.Marshal(map[string]string{"command": cmd})
		return llm.ToolCall{ID: "1", Name: "bash", Input: in}
	}
	tests := []struct {
		name  string
		perms config.Permissions
		mode  string
		allow []string
		cmd   string
		want  permission.Kind
	}{
		{"no rule asks", config.Permissions{}, "", nil, "go test ./...", permission.Ask},
		{"--allow turns ask into allow", config.Permissions{}, "", []string{"Bash(go test *)"}, "go test ./...", permission.Allow},
		{"--allow does not widen", config.Permissions{}, "", []string{"Bash(go test *)"}, "go vet ./...", permission.Ask},
		{"config deny beats --allow", config.Permissions{Deny: []string{"Bash(go test *)"}}, "", []string{"Bash(go test *)"}, "go test ./...", permission.Deny},
		{"--permission-mode overrides config", config.Permissions{Mode: "bypass"}, "plan", nil, "go test ./...", permission.Deny},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mode, err := permission.ParseMode(tt.mode)
			if err != nil {
				t.Fatal(err)
			}
			c, err := newChecker(reg, cwd, tt.perms, mode, false, tt.allow, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := c.Check(call(tt.cmd)).Kind; got != tt.want {
				t.Errorf("Check = %v, want %v", got, tt.want)
			}
		})
	}
	if _, err := newChecker(reg, cwd, config.Permissions{}, permission.ModeAsk, false, []string{"Bash(("}, nil); err == nil {
		t.Error("malformed --allow rule accepted")
	}
}

func TestReadMetaFirstLineOnly(t *testing.T) {
	dir := t.TempDir()
	mk(t, dir, "s", "/a/b", 0)
	// Garbage after the meta line must not matter: only line one is read.
	f, err := os.OpenFile(filepath.Join(dir, "s.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("not json\n")
	f.Close()
	if m, err := readMeta(filepath.Join(dir, "s.jsonl")); err != nil || m.CWD != "/a/b" {
		t.Errorf("meta = %+v, %v", m, err)
	}
	if got, err := findSession(dir, "/a/b", "", true); err != nil || got != "s" {
		t.Errorf("continue = %q, %v", got, err)
	}
}

func TestPickShell(t *testing.T) {
	bad := func(context.Context) error { return errors.New("no userns") }
	good := func(context.Context) error { return nil }
	readDirs := []string{"/w/ref"}
	tests := []struct {
		name    string
		sandbox string
		usable  func(context.Context) error
		want    string // "bwrap", "local" or "error"
	}{
		{"on usable", "on", good, "bwrap"},
		{"on unusable", "on", bad, "error"},
		{"off unusable", "off", bad, "local"},
		{"off usable", "off", good, "local"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sh, err := pickShell(context.Background(), &config.Config{Sandbox: tt.sandbox, SandboxNetwork: true}, "/w", readDirs, tt.usable)
			switch got := sh.(type) {
			case shell.Bwrap:
				found := false
				for _, d := range got.ReadDirs {
					found = found || d == "/w/ref"
				}
				if tt.want != "bwrap" || !got.Network || got.Root != "/w" || !found {
					t.Fatalf("got %+v", got)
				}
			case shell.Local:
				if tt.want != "local" {
					t.Fatalf("got %+v", got)
				}
			default:
				want := "bash sandbox unavailable: no userns\nWithout it, commands the model runs can read and change anything your user can.\n" +
					"Install bubblewrap, or set sandbox = \"off\" in ~/.config/torno/config.toml to run unsandboxed."
				if tt.want != "error" || err == nil || err.Error() != want {
					t.Fatalf("got %v, %v", sh, err)
				}
			}
		})
	}
}

// TestWireSandbox checks the profile-to-shell wiring of a run: plan mounts a
// bubblewrap root read-only, only a bubblewrap shell counts as sandboxed and
// gets a SandboxInfo, and sandbox_network turns sandboxing off. The writable set
// it names is the one a command really has: the root except in plan, /tmp in
// every profile, and the module cache of proxy mode (D-066).
func TestWireSandbox(t *testing.T) {
	const root = "/w"
	bwrap := shell.Bwrap{Root: root}
	allow, err := netproxy.ParseAllow([]string{"example.com"})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name          string
		sh            shell.Shell
		mode          permission.Mode
		network       bool
		proxy         bool
		wantReadOnly  bool
		wantSandboxed bool
		wantWritable  []string
		wantLocal     bool
	}{
		{"plan with bwrap", bwrap, permission.ModePlan, false, false, true, true,
			[]string{sandboxTmp}, false},
		{"ask with bwrap", bwrap, permission.ModeAsk, false, false, false, true,
			[]string{root, sandboxTmp}, false},
		{"edit with bwrap", bwrap, permission.ModeEdit, false, false, false, true,
			[]string{root, sandboxTmp}, false},
		{"edit with proxy", bwrap, permission.ModeEdit, false, true, false, true,
			[]string{root, sandboxTmp}, false},
		{"plan with network", bwrap, permission.ModePlan, true, false, true, false,
			[]string{sandboxTmp}, false},
		{"edit with network", bwrap, permission.ModeEdit, true, false, false, false,
			[]string{root, sandboxTmp}, false},
		{"local shell", shell.Local{}, permission.ModeEdit, false, false, false, false, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var egress *netproxy.Allow
			if tt.proxy {
				egress = &allow
			}
			sh, sandboxed, info := wireSandbox(tt.sh, tt.mode, root, tt.network, egress)
			if got, _ := sh.(shell.Bwrap); got.ReadOnlyRoot != tt.wantReadOnly {
				t.Errorf("ReadOnlyRoot = %v, want %v", got.ReadOnlyRoot, tt.wantReadOnly)
			}
			if sandboxed != tt.wantSandboxed {
				t.Errorf("sandboxed = %v, want %v", sandboxed, tt.wantSandboxed)
			}
			if tt.wantLocal {
				if info != nil {
					t.Errorf("info = %+v, want nil for a shell without sandbox", info)
				}
				return
			}
			want := &builtin.SandboxInfo{
				Profile: string(tt.mode), Network: tt.network, Proxy: tt.proxy,
				Writable: append([]string{}, tt.wantWritable...),
			}
			if tt.proxy {
				// The module cache is only named when the host has a user cache directory.
				if cache := sandboxModCache(); cache != "" {
					want.Writable = append(want.Writable, cache)
				}
			}
			if !reflect.DeepEqual(info, want) {
				t.Errorf("info = %+v, want %+v", info, want)
			}
		})
	}
}

// TestWireSandboxEgress checks every profile in every network mode: the proxy
// reaches the shell in ask and edit only, never in plan or with sandbox_network;
// bash counts as sandboxed (so plan and edit auto-allow it) in the no-network
// and proxy modes, and never with the host network (D-030, D-060).
func TestWireSandboxEgress(t *testing.T) {
	root := t.TempDir()
	reg := tool.NewRegistry()
	if err := reg.Register(builtin.NewBash(root, shell.Local{})); err != nil {
		t.Fatal(err)
	}
	allow, err := netproxy.ParseAllow([]string{"example.com"})
	if err != nil {
		t.Fatal(err)
	}
	in, _ := json.Marshal(map[string]string{"command": "curl https://example.com/"})
	call := llm.ToolCall{ID: "1", Name: "bash", Input: in}
	const (
		none = iota
		proxy
		hostNet
	)
	tests := []struct {
		mode      permission.Mode
		net       int
		wantProxy bool
		wantBash  permission.Kind
	}{
		{permission.ModePlan, none, false, permission.Allow},
		{permission.ModePlan, proxy, false, permission.Allow},
		{permission.ModePlan, hostNet, false, permission.Deny},
		{permission.ModeAsk, none, false, permission.Ask},
		{permission.ModeAsk, proxy, true, permission.Ask},
		{permission.ModeAsk, hostNet, false, permission.Ask},
		{permission.ModeEdit, none, false, permission.Allow},
		{permission.ModeEdit, proxy, true, permission.Allow},
		{permission.ModeEdit, hostNet, false, permission.Ask},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s/%d", tt.mode, tt.net), func(t *testing.T) {
			var egress *netproxy.Allow
			if tt.net == proxy {
				egress = &allow
			}
			sh, sandboxed, info := wireSandbox(shell.Bwrap{Root: root}, tt.mode, root, tt.net == hostNet, egress)
			if got := sh.(shell.Bwrap).Egress != nil; got != tt.wantProxy {
				t.Errorf("Egress set = %v, want %v", got, tt.wantProxy)
			}
			if info.Proxy != tt.wantProxy {
				t.Errorf("info.Proxy = %v, want %v", info.Proxy, tt.wantProxy)
			}
			if want := tt.net != hostNet; sandboxed != want {
				t.Errorf("sandboxed = %v, want %v", sandboxed, want)
			}
			c, err := newChecker(reg, root, config.Permissions{}, tt.mode, sandboxed, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := c.Check(call).Kind; got != tt.wantBash {
				t.Errorf("bash = %v, want %v", got, tt.wantBash)
			}
		})
	}
}

func TestCompactThresholdReachesAgent(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)
	path := filepath.Join(home, ".config", "torno", "config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	writeUser := func(body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// load reads the user file just written and returns what build hands the agent.
	load := func() agent.Config {
		t.Helper()
		cfg, err := config.Load(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return tuning(cfg, cfg.DefaultModel, agent.Config{MaxTurns: 3})
	}
	writeUser("")
	if ac := load(); ac.CompactThreshold != 0.80 || ac.MaxTurns != 3 {
		t.Fatalf("default agent.Config = %+v", ac)
	}
	writeUser("[compaction]\nthreshold = -1\n")
	if ac := load(); ac.CompactThreshold != -1 {
		t.Fatalf("disabled agent.Config = %+v", ac)
	}
	writeUser("[compaction]\nthreshold = 0.25\n")
	if ac := load(); ac.CompactThreshold != 0.25 {
		t.Fatalf("custom agent.Config = %+v", ac)
	}
}

func TestMaxTurnsFlagOverrides(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)
	path := filepath.Join(home, ".config", "torno", "config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("max_turns = 120\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// No flag: build hands the agent the config value.
	ac := tuning(cfg, cfg.DefaultModel, agent.Config{MaxTurns: maxTurnsFor(0, cfg)})
	if ac.MaxTurns != 120 {
		t.Errorf("config max_turns ignored: agent.Config.MaxTurns = %d, want 120", ac.MaxTurns)
	}
	// Flag given: it wins.
	if got := maxTurnsFor(7, cfg); got != 7 {
		t.Errorf("maxTurnsFor(7) = %d, want 7", got)
	}
	if got := maxTurnsFor(500, cfg); got != 500 {
		t.Errorf("maxTurnsFor(500) = %d, want 500", got)
	}
}

func TestMaxCostFlag(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)
	path := filepath.Join(home, ".config", "torno", "config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("max_cost = 0.25\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got := maxCostFor(0, cfg); got != 0.25 {
		t.Errorf("maxCostFor(0) = %v, want the config value 0.25", got)
	}
	if got := maxCostFor(0.5, cfg); got != 0.5 {
		t.Errorf("maxCostFor(0.5) = %v, want the flag to win", got)
	}
	for _, v := range []string{"-1", "-0.01", "cheap"} {
		var stdout, stderr strings.Builder
		if got := run([]string{"-p", "x", "--max-cost", v}, &stdout, &stderr); got != headless.ExitUsage {
			t.Errorf("--max-cost %s: exit = %d, want %d; stderr: %s", v, got, headless.ExitUsage, stderr.String())
		}
	}
}

// TestStateDirNotWritable checks the setup failure when the state directory
// cannot be created: the error names the directory that could not be made and
// the variable that moves the state directory, for the sessions and the logs
// alike.
func TestStateDirNotWritable(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	blocked := filepath.Join(t.TempDir(), "blocked")
	writeTestFile(t, blocked, "x") // a file where the state directory should be
	state := t.TempDir()
	writeTestFile(t, filepath.Join(state, "torno", "logs"), "x") // a file where the log directory should be

	tests := []struct {
		name, stateHome, wantDir string
	}{
		{"sessions", blocked, session.Dir(filepath.Join(blocked, "torno", "sessions"), cwd)},
		{"logs", state, filepath.Join(state, "torno", "logs")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setHome(t, t.TempDir())
			t.Setenv("XDG_STATE_HOME", tt.stateHome)
			t.Setenv("OPENROUTER_API_KEY", "")
			var stdout, stderr strings.Builder
			args := []string{"-p", "task", "--output-format", headless.FormatJSON}
			if got := run(args, &stdout, &stderr); got != headless.ExitError {
				t.Fatalf("run(%q) = %d, want %d; stderr: %s", args, got, headless.ExitError, stderr.String())
			}
			var res struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal([]byte(stdout.String()), &res); err != nil {
				t.Fatalf("stdout is not a result object: %v; stdout: %q", err, stdout.String())
			}
			if !strings.Contains(res.Error, tt.wantDir) {
				t.Errorf("error = %q, want it to name %q", res.Error, tt.wantDir)
			}
			if !strings.Contains(res.Error, "XDG_STATE_HOME") {
				t.Errorf("error = %q, want it to mention XDG_STATE_HOME", res.Error)
			}
		})
	}
}

func TestCheckProjectDefault(t *testing.T) {
	price := func(p float64) agent.ModelRef {
		return agent.ModelRef{ID: "v/m", Info: catalog.Model{CompletionPrice: p}}
	}
	dear, cheap := price(agent.MaxFallbackCompletionPrice*2), price(agent.MaxFallbackCompletionPrice)
	tests := []struct {
		name        string
		fromProject bool
		primary     agent.ModelRef
		primaryID   string
		wantErr     bool
	}{
		{"project default, expensive", true, dear, "v/m", true},
		{"project default, at the ceiling", true, cheap, "v/m", false},
		{"explicit --model, expensive", false, dear, "v/m", false},
		{"project default, expensive primary was skipped", true, dear, "v/other", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkProjectDefault(tt.fromProject, "pricey", tt.primary, tt.primaryID)
			if (err != nil) != tt.wantErr || err != nil && !strings.Contains(err.Error(), "default_model pricey priced") {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
