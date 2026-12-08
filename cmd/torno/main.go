// Command torno is a coding agent.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"

	"github.com/edunavata/torno/internal/agent"
	"github.com/edunavata/torno/internal/config"
	"github.com/edunavata/torno/internal/id"
	"github.com/edunavata/torno/internal/instructions"
	"github.com/edunavata/torno/internal/llm/catalog"
	"github.com/edunavata/torno/internal/llm/openai"
	"github.com/edunavata/torno/internal/netproxy"
	"github.com/edunavata/torno/internal/permission"
	"github.com/edunavata/torno/internal/scratch"
	"github.com/edunavata/torno/internal/session"
	"github.com/edunavata/torno/internal/shell"
	"github.com/edunavata/torno/internal/tool"
	"github.com/edunavata/torno/internal/tool/builtin"
	"github.com/edunavata/torno/internal/ui/headless"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

// run parses args and runs the agent. A bad command line prints one error line
// and a hint to stderr and returns headless.ExitUsage, before anything else is
// touched. A setup error after that is reported as the result object of the
// output format, and a signal while setup runs is the cancellation of the run:
// exit 130, whatever it interrupted. The subcommands are "models", which lists
// the catalog or the configured models, and "sandbox", which runs one command
// in the bash sandbox.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		switch args[0] {
		case "models":
			return modelsCmd(args[1:], stdout, stderr)
		case "sandbox":
			return sandboxCmd(args[1:], stdout, stderr)
		case "__relay": // hidden: the egress proxy relay inside the bash sandbox (D-061)
			return shell.RunRelay(args[1:], stderr)
		}
	}
	f, err := parseArgs(args)
	switch {
	case errors.Is(err, flag.ErrHelp):
		printHelp(stdout)
		return headless.ExitOK
	case err != nil:
		return usageError(stderr, parseError(err, args))
	}
	if f.version {
		info, ok := debug.ReadBuildInfo()
		fmt.Fprintln(stdout, versionLine(info, ok))
		return headless.ExitOK
	}
	if f.prompt == "" {
		return usageError(stderr, errors.New("-p TASK is required"))
	}
	// -p takes the next argument as its value, so `torno -p -v "task"` would run
	// "-v" as the prompt and drop "task": refuse a value that looks like a flag,
	// and refuse any argument left over after the prompt.
	if strings.HasPrefix(f.prompt, "-") {
		return usageError(stderr, fmt.Errorf("-p value %q looks like a flag; put the prompt right after -p", f.prompt))
	}
	if len(f.rest) > 0 {
		return usageError(stderr, fmt.Errorf("unexpected argument %q; the task is the value of -p, with nothing after it", f.rest[0]))
	}
	if f.maxCost < 0 {
		return usageError(stderr, fmt.Errorf("invalid --max-cost %v: must be >= 0", f.maxCost))
	}
	if !validFormat(f.format) {
		return usageError(stderr, fmt.Errorf("invalid --output-format %q: want text, json or stream-json", f.format))
	}
	readDirs, err := resolveAddDirs(f.addDir)
	if err != nil {
		return usageError(stderr, err)
	}
	if err := checkResumeFlags(f.resume, f.cont); err != nil {
		return usageError(stderr, err)
	}
	if f.permMode != "" {
		if _, err := permission.ParseMode(f.permMode); err != nil {
			return usageError(stderr, err)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() { // after the first signal, restore default handling: a second one kills us
		<-ctx.Done()
		stop()
	}()

	cwd, err := os.Getwd()
	if err != nil {
		return setupFail(ctx, stdout, f.format, f.prompt, headless.Init{Model: f.model}, fmt.Errorf("working directory: %w", err))
	}
	init := headless.Init{Model: f.model, Cwd: cwd}
	state, err := stateDir()
	if err != nil {
		return setupFail(ctx, stdout, f.format, f.prompt, init, fmt.Errorf("state dir: %w", err))
	}
	sessDir := session.Dir(filepath.Join(state, "sessions"), cwd)
	if err := mkdirState(sessDir, 0o700); err != nil {
		return setupFail(ctx, stdout, f.format, f.prompt, init, err)
	}
	sessionID, err := findSession(sessDir, cwd, f.resume, f.cont)
	if err != nil {
		return setupFail(ctx, stdout, f.format, f.prompt, init, err)
	}
	resumed := sessionID != ""
	if !resumed {
		sessionID = id.New()
	}
	sessionPath := filepath.Join(sessDir, sessionID+".jsonl")
	init.SessionID, init.SessionPath = sessionID, sessionPath
	closeLog, err := setupLogging(sessionID, f.debug)
	if err != nil {
		return setupFail(ctx, stdout, f.format, f.prompt, init, err)
	}
	defer closeLog()

	cfg, err := config.Load(cwd)
	if err != nil {
		return setupFail(ctx, stdout, f.format, f.prompt, init, fmt.Errorf("load config: %w", err))
	}
	profile, err := permission.ParseMode(permMode(f.permMode, cfg.Permissions.Mode))
	if err != nil {
		return setupFail(ctx, stdout, f.format, f.prompt, init, fmt.Errorf("config: %w", err))
	}
	init.PermissionMode = string(profile)
	info, ok := debug.ReadBuildInfo()

	a, modelID, closeSession, err := build(ctx, buildOpts{
		cfg: cfg, alias: f.model, maxTurns: f.maxTurns, maxCost: f.maxCost, sessionID: sessionID,
		resumed: resumed, sessDir: sessDir, permMode: f.permMode, allow: f.allow, addDirs: readDirs,
		version: versionLine(info, ok),
	})
	if err != nil {
		return setupFail(ctx, stdout, f.format, f.prompt, init, err)
	}
	var summary io.Writer = stderr
	if f.quiet {
		summary = nil
	}
	var verboseLog *headless.Verbose
	if f.verbose {
		verboseLog = headless.NewVerbose(stderr, useColor(stderr))
		verboseLog.Start(modelID, sessionPath)
	}
	defer closeSession()
	init.Model, init.TornoVersion = modelID, buildVersion(info, ok)
	return headless.Run(ctx, stdout, summary, f.format, verboseLog, a.Run, f.prompt, init)
}

// options is the parsed command line of `torno -p`.
type options struct {
	prompt   string
	model    string
	maxTurns int
	maxCost  float64
	format   string
	debug    bool
	verbose  bool
	quiet    bool
	permMode string
	resume   string
	cont     bool
	version  bool
	allow    stringList
	addDir   stringList
	rest     []string // arguments left over after the flags
}

// newFlagSet returns the flag set of `torno -p`. This is the only place its
// flags are registered, so the hand-written help and the command line cannot
// drift apart.
func newFlagSet(o *options) *flag.FlagSet {
	fs := flag.NewFlagSet("torno", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&o.prompt, "p", "", "run `task` non-interactively and print the answer")
	fs.StringVar(&o.model, "model", "", "model alias from config, or a raw id like vendor/name (default: default_model)")
	fs.IntVar(&o.maxTurns, "max-turns", 0, "model calls per run (0: config max_turns)")
	fs.Float64Var(&o.maxCost, "max-cost", 0, "dollar budget per run (0: config max_cost; unlimited if unset)")
	fs.StringVar(&o.format, "output-format", headless.FormatText, "output format: text, json or stream-json")
	fs.BoolVar(&o.debug, "debug", false, "debug logging")
	fs.BoolVar(&o.verbose, "v", false, "print one line per agent event to stderr")
	fs.BoolVar(&o.quiet, "quiet", false, "do not print the usage line (text format)")
	fs.StringVar(&o.permMode, "permission-mode", "", "permission profile: plan, ask or edit (default: config)")
	fs.StringVar(&o.resume, "resume", "", "resume session `id`")
	fs.BoolVar(&o.cont, "continue", false, "resume the newest session of this directory")
	fs.BoolVar(&o.version, "version", false, "print the version and exit")
	fs.Var(&o.allow, "allow", "allow `rule` without asking, e.g. \"Bash(go test *)\" (repeatable)")
	fs.Var(&o.addDir, "add-dir", "also let the read tools and read-only bash commands read `dir` (repeatable)")
	fs.BoolVar(&o.verbose, "verbose", false, "alias of -v")
	fs.BoolVar(&o.version, "V", false, "alias of --version")
	fs.Usage = func() {}
	return fs
}

// parseArgs reads the command line of `torno -p`. flag.ErrHelp is returned
// unchanged, so the caller answers it with the help; any other error is a usage
// error. The flag package writes nothing.
func parseArgs(args []string) (options, error) {
	var o options
	fs := newFlagSet(&o)
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	o.rest = fs.Args()
	return o, nil
}

// helpText is the usage of torno. Its three %s are the default model, the user
// config path and the state directory.
const helpText = `torno: a coding agent.

usage:
  torno -p TASK [flags]
  torno models [flags]      (torno models -h for its flags)
  torno sandbox -- CMD        run one command in the bash sandbox (torno sandbox -h for usage)
  torno --version

Task and session:
  -p TASK                 run TASK non-interactively and print the answer (required)
  --model MODEL           model alias from config, or a raw id like vendor/name
                          (default: %s)
  --resume ID             resume session ID
  --continue              resume the newest session of this directory

Safety and budget:
  --permission-mode MODE  plan, ask or edit (default: from config)
  --allow RULE            allow RULE without asking, e.g. "Bash(go test *)" (repeatable)
  --add-dir DIR           also let read, glob, grep and read-only bash commands read DIR (repeatable)
  --max-turns N           model calls per run (default: max_turns from config)
  --max-cost USD          dollar budget per run (default: max_cost from config, else unlimited)

Output:
  --output-format FORMAT  text (default), json, or stream-json (one JSON event per line)
  --quiet                 do not print the usage and cost line (text format)
  -v, --verbose           print one line per agent event to stderr
  --debug                 debug logging
  -V, --version           print the version and exit
  -h, --help              show this help

Exit codes:
  0    success
  1    run or setup error
  2    max turns reached
  3    cost budget reached
  4    loop detected (same tool call failing three times in a row)
  5    denied streak (five tool calls in a row denied by permissions)
  64   usage error
  130  cancelled (SIGINT, SIGTERM)

User config: %s ($XDG_CONFIG_HOME/torno/config.toml)
State: %s ($XDG_STATE_HOME/torno: sessions and logs)
`

// printHelp writes the usage of torno to w.
func printHelp(w io.Writer) {
	cwd, _ := os.Getwd()
	user, _ := configPaths(cwd)
	if user == "" {
		user = "~/.config/torno/config.toml"
	}
	state, err := stateDir()
	if err != nil {
		state = "~/.local/state/torno"
	}
	fmt.Fprintf(w, helpText, defaultModelText(cwd), user, state)
}

// defaultModelText describes the model used without --model: the alias and its
// id from the merged config, or "none" when the config does not give one.
func defaultModelText(cwd string) string {
	cfg, err := config.Load(cwd)
	if err != nil || cfg.DefaultModel == "" {
		return "none"
	}
	if m, ok := cfg.Models[cfg.DefaultModel]; ok && m.ID != "" {
		return cfg.DefaultModel + " (" + m.ID + ")"
	}
	return cfg.DefaultModel
}

// buildVersion returns the module version of this build: "devel" when it
// carries none.
func buildVersion(info *debug.BuildInfo, ok bool) string {
	if ok && info != nil {
		if v := info.Main.Version; v != "" && v != "(devel)" {
			return v
		}
	}
	return "devel"
}

// versionLine returns the one-line output of --version: the module version
// ("devel" when unknown) and the short vcs revision, marked dirty when the
// tree had local changes.
func versionLine(info *debug.BuildInfo, ok bool) string {
	version := buildVersion(info, ok)
	var rev string
	var dirty bool
	if ok && info != nil {
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				rev = s.Value
			case "vcs.modified":
				dirty = s.Value == "true"
			}
		}
	}
	if len(rev) > 7 {
		rev = rev[:7]
	}
	switch {
	case rev == "":
		return "torno " + version
	case dirty:
		return fmt.Sprintf("torno %s (%s, dirty)", version, rev)
	}
	return fmt.Sprintf("torno %s (%s)", version, rev)
}

// parseError rewrites the flag package's errors for the user: it echoes the
// token as typed (--bogus, not -bogus) and says "value" instead of "argument".
func parseError(err error, args []string) error {
	msg := err.Error()
	if name, ok := strings.CutPrefix(msg, "flag provided but not defined: -"); ok {
		return fmt.Errorf("unknown flag: %s", flagToken(args, name, false))
	}
	if name, ok := strings.CutPrefix(msg, "flag needs an argument: -"); ok {
		return fmt.Errorf("flag needs a value: %s", flagToken(args, name, true))
	}
	return err
}

// flagToken finds in args the flag token the user typed for name, without any
// "=value". An unknown flag is the first match; a flag missing its value is the
// last argument, so the last match. It falls back to the single-dash form.
func flagToken(args []string, name string, last bool) string {
	found := ""
	for _, a := range args {
		if a == "--" {
			break
		}
		if !strings.HasPrefix(a, "-") {
			continue
		}
		tok, _, _ := strings.Cut(a, "=")
		if strings.TrimLeft(tok, "-") == name {
			found = tok
			if !last {
				break
			}
		}
	}
	if found == "" {
		return "-" + name
	}
	return found
}

// usageError reports a bad command line: one error line and the hint to -h, to
// stderr, and returns headless.ExitUsage.
func usageError(stderr io.Writer, err error) int {
	fmt.Fprintf(stderr, "torno: %v\n", err)
	fmt.Fprintln(stderr, "run 'torno -h' for usage")
	return headless.ExitUsage
}

// isTTY reports whether f is a terminal, so colored output is allowed there.
// Colors are never sent to a pipe or a file.
func isTTY(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// validFormat reports whether the flag selects a supported output format.
func validFormat(format string) bool {
	return format == headless.FormatText || format == headless.FormatJSON || format == headless.FormatStreamJSON
}

// setupFail reports a failure raised after flag parsing: the result object of
// the output format and exit 1, as headless.Fail prints it. A context a signal
// already cancelled is not a setup error but the cancellation of the run: exit
// 130 with the cancelled subtype, as headless.Run writes it at the end of a run
// cancelled mid-flight.
func setupFail(ctx context.Context, stdout io.Writer, format, prompt string, init headless.Init, err error) int {
	if ctx.Err() != nil {
		return headless.Run(ctx, stdout, nil, format, nil, cancelledRun, prompt, init)
	}
	return headless.Fail(stdout, format, err, init.Model, init.SessionID, init.SessionPath)
}

// cancelledRun is the run of a context cancelled before the agent existed: it
// reports only the cancellation, so headless.Run writes the result and the exit
// code of a cancelled run.
func cancelledRun(context.Context, string) (<-chan agent.Event, error) {
	ch := make(chan agent.Event, 1)
	ch <- agent.TurnEnd{Reason: agent.ReasonCancelled}
	close(ch)

	return ch, nil
}

type buildOpts struct {
	cfg       *config.Config // already loaded by the caller, which also reports the permission mode
	alias     string
	maxTurns  int
	maxCost   float64 // --max-cost, 0 for config
	sessionID string
	resumed   bool   // reopen sessionID instead of creating it
	sessDir   string // per-project session directory
	permMode  string // --permission-mode, "" for config
	allow     []string
	addDirs   []string // --add-dir values, already resolved
	version   string   // build version, the session meta's torno value
}

// resolveAddDirs resolves every --add-dir value, or returns the usage error that
// names the first bad one: invalid --add-dir <value>: <reason>.
func resolveAddDirs(dirs []string) ([]string, error) {
	out := make([]string, 0, len(dirs))
	for _, d := range dirs {
		r, err := permission.ResolveReadDir(d)
		if err != nil {
			return nil, fmt.Errorf("invalid --add-dir %s: %v", d, err)
		}
		out = append(out, r)
	}
	return out, nil
}

// build wires the already loaded config, provider, catalog check, tools and the
// session into an Agent. The session is opened last, so a failed build leaves
// no file behind. The returned func closes the session.
func build(ctx context.Context, o buildOpts) (*agent.Agent, string, func(), error) {
	alias, sessionID := o.alias, o.sessionID
	cwd, err := os.Getwd()
	if err != nil {
		return nil, "", nil, fmt.Errorf("working directory: %w", err)
	}
	cfg := o.cfg
	sh, err := pickShell(ctx, cfg, cwd, o.addDirs, shell.BwrapUsable)
	if err != nil {
		return nil, "", nil, err
	}
	mode, err := permission.ParseMode(permMode(o.permMode, cfg.Permissions.Mode))
	if err != nil {
		return nil, "", nil, fmt.Errorf("config: %w", err)
	}
	var egress *netproxy.Allow
	if cfg.NetworkEnabled {
		egress = &cfg.Network
	}
	sh, sandboxed, sandbox := wireSandbox(sh, mode, cwd, cfg.SandboxNetwork, egress)
	proxied := false
	if b, ok := sh.(shell.Bwrap); ok {
		proxied = b.Egress != nil
	} else if egress != nil {
		fmt.Fprintln(os.Stderr, "torno: network_allow has no effect: bash runs without the bwrap sandbox, so there is no proxy")
	}
	ok := false
	sh, scr, err := withScratch(sh, cwd, o.addDirs)
	if err != nil {
		return nil, "", nil, err
	}
	defer func() {
		if !ok && scr != nil {
			_ = scr.Close()
		}
	}()
	fromProject := alias == "" && cfg.DefaultModelFromProject
	if alias == "" {
		alias = cfg.DefaultModel
	}
	provider, ids, efforts, err := cfg.Chain(alias)
	if err != nil {
		return nil, "", nil, err
	}
	p := cfg.Providers[provider]
	key, err := p.APIKey()
	if err != nil {
		return nil, "", nil, err
	}
	retries := 0
	if p.MaxRetries != nil {
		retries = *p.MaxRetries
	}
	client := openai.New(p.BaseURL, key)

	cachePath, err := catalog.DefaultPath()
	if err != nil {
		return nil, "", nil, err
	}
	chain, err := agent.ResolveModels(ctx, ids, efforts, catalog.New(client.ListModels, cachePath).Get)
	if err != nil {
		return nil, "", nil, err
	}

	if err := checkProjectDefault(fromProject, alias, chain[0], ids[0]); err != nil {
		return nil, "", nil, err
	}

	// Open the session first: it takes the lock before any tool runs.
	w, history, historyIDs, err := openSession(o, cwd, chain[0].ID)
	if err != nil {
		return nil, "", nil, err
	}
	defer func() {
		if !ok {
			w.Close()
		}
	}()
	reg := tool.NewRegistry()
	files := builtin.NewFileState() // per agent, so reads never leak across sessions
	bash := builtin.NewBash(cwd, sh)
	bash.Sandbox = sandbox
	for _, t := range []tool.Tool{
		builtin.NewRead(cwd, files), builtin.NewGlob(cwd), builtin.NewGrep(cwd),
		builtin.NewOutline(cwd),
		builtin.NewEdit(cwd, files), builtin.NewWrite(cwd, files),
		bash,
	} {
		if scr != nil && t != tool.Tool(bash) {
			t = scratch.Wrap(t, scr)
		}
		if err := reg.Register(t); err != nil {
			return nil, "", nil, err
		}
	}
	checker, err := newChecker(reg, cwd, cfg.Permissions, mode, sandboxed, o.allow, o.addDirs)
	if err != nil {
		return nil, "", nil, err
	}
	checker.SetScratch(scr)
	var global string
	if home, err := os.UserHomeDir(); err == nil {
		global = filepath.Join(home, ".config", "torno", "AGENTS.md")
	}
	instr, err := instructions.Load(ctx, cwd, global)
	if err != nil {
		return nil, "", nil, err
	}
	// The note states the profile, the scratch directory and the writable set
	// the run really has; for edit it also needs the sandbox flag the permission
	// wiring already resolved (sandboxed), which is what internal/permission
	// auto-allows a sandboxed bash call with. The network_allow entries are
	// handed over only when the egress proxy is active: only then can bash reach
	// those hosts, and WorkspaceNote names them for no other profile.
	var allow []string
	if proxied {
		allow = cfg.NetworkAllow
	}
	note := agent.WorkspaceNote(cwd, string(mode), scr != nil, sandboxed, allow, o.addDirs...)
	a, err := agent.New(tuning(cfg, alias, agent.Config{
		Before:   permission.Before(checker),
		Provider: client, Tools: reg, Model: chain[0], Fallbacks: chain[1:], SessionID: sessionID,
		System: agent.SystemPrompt(reg, instr), WorkspaceNote: note,
		MaxRetries: retries, MaxTurns: maxTurnsFor(o.maxTurns, cfg),
		MaxCostUSD: maxCostFor(o.maxCost, cfg),
		History:    history, HistoryIDs: historyIDs, Recorder: w.Recorder(),
	}))
	if err != nil {
		return nil, "", nil, err
	}
	ok = true
	return a, chain[0].ID, func() {
		w.Close()
		if scr != nil {
			if err := scr.Close(); err != nil {
				slog.Warn("scratch directory not removed", "err", err)
			}
		}
	}, nil
}

// tuning overlays on the agent configuration the settings that only the user
// layer of the config file may set: compaction and paid fallback.
func tuning(cfg *config.Config, alias string, ac agent.Config) agent.Config {
	ac.AllowPaidFallback = cfg.Models[alias].AllowPaidFallback
	ac.CompactThreshold = cfg.Compaction.Threshold
	return ac
}

// maxTurnsFor returns the turn limit handed to the agent: the --max-turns flag
// when it was given, else the merged config value.
func maxTurnsFor(flagValue int, cfg *config.Config) int {
	if flagValue != 0 {
		return flagValue
	}
	return cfg.MaxTurns
}

// maxCostFor returns the dollar budget handed to the agent: the --max-cost flag
// when it was given, else the merged config value (0 is unlimited).
func maxCostFor(flagValue float64, cfg *config.Config) float64 {
	if flagValue != 0 {
		return flagValue
	}
	return cfg.MaxCost
}

// checkProjectDefault refuses a default model the project config chose when it
// costs more than the fallback ceiling: an untrusted file must not pick an
// expensive model silently. An explicit --model is the user's choice.
func checkProjectDefault(fromProject bool, alias string, primary agent.ModelRef, primaryID string) error {
	if fromProject && primary.ID == primaryID && primary.Info.CompletionPrice > agent.MaxFallbackCompletionPrice {
		return fmt.Errorf("project config sets default_model %s priced above the $%.2f/M ceiling; choose it explicitly with --model",
			alias, agent.MaxFallbackCompletionPrice*1e6)
	}
	return nil
}

// pickShell chooses the bash implementation: the bwrap sandbox, or plain Local
// when the user config says sandbox = "off". With the sandbox on and unusable
// it is an error: nothing runs unsandboxed unless the user asked for it.
// readDirs are the resolved --add-dir values; the sandbox also keeps the Go
// directories readable inside the hidden $HOME, and runs the go of the resolved
// GOROOT, so a go.mod asking for a newer toolchain still builds.
func pickShell(ctx context.Context, cfg *config.Config, cwd string, readDirs []string, usable func(context.Context) error) (shell.Shell, error) {
	strip := keyEnvs(cfg)
	if cfg.Sandbox == "off" {
		slog.Warn("bash sandbox is off: commands run with all your user's permissions")
		return shell.Local{Strip: strip}, nil
	}
	if err := usable(ctx); err != nil {
		return nil, fmt.Errorf("bash sandbox unavailable: %w\n"+
			"Without it, commands the model runs can read and change anything your user can.\n"+
			"Install bubblewrap, or set sandbox = \"off\" in ~/.config/torno/config.toml to run unsandboxed.", err)
	}
	goDirs := shell.GoDirs(ctx)
	dirs := append(append([]string(nil), readDirs...), goDirs...)
	b := shell.Bwrap{Strip: strip, Root: cwd, Network: cfg.SandboxNetwork, ReadDirs: dirs}
	if len(goDirs) > 0 {
		// GoDirs returns GOROOT first. The sandbox runs with GOTOOLCHAIN=local,
		// so its go must be that toolchain's, not the first one in the
		// inherited PATH, which may be a stub refusing the project's go.mod.
		if s, ok := any(&b).(goRootSettable); ok {
			s.SetGoRoot(goDirs[0])
		}
	}
	return b, nil
}

// withScratch gives a bwrap shell a scratch directory for /tmp and returns it,
// shared by bash and the file tools. Any other shell is returned as it is, with
// no directory: /tmp outside the working directory stays what it is. The caller
// closes the directory.
func withScratch(sh shell.Shell, cwd string, addDirs []string) (shell.Shell, *scratch.Dir, error) {
	b, ok := sh.(shell.Bwrap)
	if !ok {
		return sh, nil, nil
	}
	d, err := scratch.New(append([]string{cwd}, addDirs...)...)
	if err != nil {
		return nil, nil, err
	}
	b.Scratch = d.Host()
	return b, d, nil
}

// wireSandbox applies the permission profile to the shell of a run and
// describes the sandbox to the bash tool (D-030, D-033). In plan a bubblewrap
// root is mounted read-only: without it plan would auto-allow bash that writes
// in the working directory. bash counts as sandboxed only in a bubblewrap shell
// with no direct network: its own network namespace, with no way out or only
// the egress proxy (D-060, D-061), which egress turns on. plan never gets it
// (no network, D-030). The returned info is nil for a Local shell, which has no
// sandbox to explain; for a bubblewrap one it names the paths a command can
// really write to, so the sandbox note never tells the model its writable set is
// smaller than it is. The `torno sandbox` subcommand keeps a writable root and
// does not use this.
func wireSandbox(sh shell.Shell, mode permission.Mode, root string, sandboxNetwork bool, egress *netproxy.Allow) (shell.Shell, bool, *builtin.SandboxInfo) {
	b, ok := sh.(shell.Bwrap)
	if !ok {
		return sh, false, nil
	}
	if mode == permission.ModePlan {
		b.ReadOnlyRoot = true
	} else if !sandboxNetwork {
		b.Egress = egress
	}
	info := &builtin.SandboxInfo{Profile: string(mode), Network: sandboxNetwork, Proxy: b.Egress != nil}
	// The writable set the note names: the working directory except in plan,
	// where the root is mounted read-only, and /tmp in every profile. /tmp is
	// writable because withScratch binds the session scratch directory there and,
	// without one, the sandbox mounts a private tmpfs. Proxy mode adds the
	// module cache it binds writable (D-066).
	if mode != permission.ModePlan {
		info.Writable = append(info.Writable, root)
	}
	info.Writable = append(info.Writable, sandboxTmp)
	if b.Egress != nil {
		if cache := sandboxModCache(); cache != "" {
			info.Writable = append(info.Writable, cache)
		}
	}
	return b, !sandboxNetwork, info
}

// sandboxTmp is /tmp as the sandbox sees it: the session scratch directory when
// the run has one, else a private tmpfs. Both are writable.
const sandboxTmp = "/tmp"

// sandboxModCache is the host path of the torno Go module cache that the egress
// proxy mode binds writable at its own path (D-066), or "" when the user cache
// directory is unknown. internal/shell owns that path and creates it; this is
// only the copy the sandbox note names, so keep the two in step.
func sandboxModCache() string {
	base, err := os.UserCacheDir()
	if err != nil || !filepath.IsAbs(base) {
		return ""
	}
	return filepath.Join(base, "torno", "gomod")
}

// goRootSettable is implemented by the Linux bash sandbox: it takes the
// resolved GOROOT so <GOROOT>/bin comes first in PATH inside the sandbox. The
// other platforms have no sandbox and no use for it.
type goRootSettable interface{ SetGoRoot(string) }

// setupLogging sends JSON logs to a per-session file and warnings to stderr.
func setupLogging(sessionID string, debug bool) (func(), error) {
	level := slog.LevelInfo
	errLevel := slog.LevelWarn
	if debug {
		level, errLevel = slog.LevelDebug, slog.LevelDebug
	}
	h := slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: errLevel})
	dir, err := stateDir()
	if err != nil {
		slog.SetDefault(slog.New(h))
		return func() {}, nil // no home: stderr only
	}
	dir = filepath.Join(dir, "logs")
	if err := mkdirState(dir, 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, sessionID+".jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("log file: %w", err)
	}
	slog.SetDefault(slog.New(slog.NewMultiHandler(h, slog.NewJSONHandler(f, &slog.HandlerOptions{Level: level}))))
	return func() { f.Close() }, nil
}

// keyEnvs lists the API key variables of every provider, to hide them from commands.
func keyEnvs(cfg *config.Config) []string {
	var out []string
	for _, p := range cfg.Providers {
		if p.APIKeyEnv != "" {
			out = append(out, p.APIKeyEnv)
		}
	}
	return out
}
