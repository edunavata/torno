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
	"github.com/edunavata/torno/internal/permission"
	"github.com/edunavata/torno/internal/session"
	"github.com/edunavata/torno/internal/shell"
	"github.com/edunavata/torno/internal/tool"
	"github.com/edunavata/torno/internal/tool/builtin"
	"github.com/edunavata/torno/internal/ui/headless"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

// run parses args and runs the agent. A bad command line prints one error line
// and a hint to stderr and returns headless.ExitUsage, before anything else is
// touched. The subcommands are "models", which lists the catalog or the
// configured models, and "sandbox", which runs one command in the bash sandbox.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		switch args[0] {
		case "models":
			return modelsCmd(args[1:], stdout, stderr)
		case "sandbox":
			return sandboxCmd(args[1:], stdout, stderr)
		}
	}
	fs := flag.NewFlagSet("torno", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var (
		prompt   = fs.String("p", "", "run `task` non-interactively and print the answer")
		model    = fs.String("model", "", "model alias from config, or a raw id like vendor/name (default: default_model)")
		maxTurns = fs.Int("max-turns", 0, "model calls per run (0: config max_turns)")
		maxCost  = fs.Float64("max-cost", 0, "dollar budget per run (0: config max_cost; unlimited if unset)")
		format   = fs.String("output-format", headless.FormatText, "output format: text, json or stream-json")
		debugLog = fs.Bool("debug", false, "debug logging")
		verbose  = fs.Bool("v", false, "print one line per agent event to stderr")
		quiet    = fs.Bool("quiet", false, "do not print the usage line (text format)")
		permFlag = fs.String("permission-mode", "", "permission mode: default, acceptEdits, plan or bypass (default: config)")
		resume   = fs.String("resume", "", "resume session `id`")
		cont     = fs.Bool("continue", false, "resume the newest session of this directory")
		version  = fs.Bool("version", false, "print the version and exit")
		allow    stringList
		addDir   stringList
	)
	fs.Var(&allow, "allow", "allow `rule` without asking, e.g. \"Bash(go test *)\" (repeatable)")
	fs.Var(&addDir, "add-dir", "also let the read tools and read-only bash commands read `dir` (repeatable)")
	fs.BoolVar(verbose, "verbose", false, "alias of -v")
	fs.BoolVar(version, "V", false, "alias of --version")
	fs.Usage = func() {}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printHelp(stdout)
			return headless.ExitOK
		}
		return usageError(stderr, parseError(err, args))
	}
	if *version {
		info, ok := debug.ReadBuildInfo()
		fmt.Fprintln(stdout, versionLine(info, ok))
		return headless.ExitOK
	}
	if *prompt == "" {
		return usageError(stderr, errors.New("-p TASK is required"))
	}
	// -p takes the next argument as its value, so `torno -p -v "task"` would run
	// "-v" as the prompt and drop "task": refuse a value that looks like a flag,
	// and refuse any argument left over after the prompt.
	if strings.HasPrefix(*prompt, "-") {
		return usageError(stderr, fmt.Errorf("-p value %q looks like a flag; put the prompt right after -p", *prompt))
	}
	if rest := fs.Args(); len(rest) > 0 {
		return usageError(stderr, fmt.Errorf("unexpected argument %q; the task is the value of -p, with nothing after it", rest[0]))
	}
	if *maxCost < 0 {
		return usageError(stderr, fmt.Errorf("invalid --max-cost %v: must be >= 0", *maxCost))
	}
	if !validFormat(*format) {
		return usageError(stderr, fmt.Errorf("invalid --output-format %q: want text, json or stream-json", *format))
	}
	readDirs, err := resolveAddDirs(addDir)
	if err != nil {
		return usageError(stderr, err)
	}

	cwd, err := os.Getwd()
	if err != nil {
		return fail(fmt.Errorf("working directory: %w", err))
	}
	state, err := stateDir()
	if err != nil {
		return fail(fmt.Errorf("state dir: %w", err))
	}
	sessDir := session.Dir(filepath.Join(state, "sessions"), cwd)
	sessionID, err := findSession(sessDir, cwd, *resume, *cont)
	if err != nil {
		return fail(err)
	}
	resumed := sessionID != ""
	if !resumed {
		sessionID = id.New()
	}
	sessionPath := filepath.Join(sessDir, sessionID+".jsonl")
	closeLog, err := setupLogging(sessionID, *debugLog)
	if err != nil {
		return fail(err)
	}
	defer closeLog()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() { // after the first signal, restore default handling: a second one kills us
		<-ctx.Done()
		stop()
	}()

	cfg, err := config.Load(cwd)
	if err != nil {
		return fail(fmt.Errorf("load config: %w", err))
	}

	a, modelID, closeSession, err := build(ctx, buildOpts{
		cfg: cfg, alias: *model, maxTurns: *maxTurns, maxCost: *maxCost, sessionID: sessionID, resumed: resumed, sessDir: sessDir,
		permMode: *permFlag, allow: allow, addDirs: readDirs,
	})
	if err != nil {
		return headless.Fail(stdout, *format, err, *model, sessionID, sessionPath)
	}
	var summary io.Writer = stderr
	if *quiet {
		summary = nil
	}
	var verboseLog *headless.Verbose
	if *verbose {
		verboseLog = headless.NewVerbose(stderr, useColor(stderr))
		verboseLog.Start(modelID, sessionPath)
	}
	defer closeSession()
	info, ok := debug.ReadBuildInfo()
	return headless.Run(ctx, stdout, summary, *format, verboseLog, a.Run, *prompt, headless.Init{
		SessionID: sessionID, SessionPath: sessionPath, Model: modelID,
		PermissionMode: permMode(*permFlag, cfg.Permissions.Mode), Cwd: cwd,
		TornoVersion: buildVersion(info, ok),
	})
}

// helpText is the usage of torno. Its two %s are the default model and the
// user config path.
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
  --permission-mode MODE  default, acceptEdits, plan or bypass (default: from config)
  --allow RULE            allow RULE without asking, e.g. "Bash(go test *)" (repeatable)
  --add-dir DIR          also let read, glob, grep and read-only bash commands read DIR (repeatable)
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

User config: %s
`

// printHelp writes the usage of torno to w.
func printHelp(w io.Writer) {
	cwd, _ := os.Getwd()
	user, _ := configPaths(cwd)
	if user == "" {
		user = "~/.config/torno/config.toml"
	}
	fmt.Fprintf(w, helpText, defaultModelText(cwd), user)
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

func fail(err error) int {
	slog.Error(err.Error())
	return 1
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

	// Open the session first: it takes the lock before Snapshots touches the backups.
	w, history, historyIDs, err := openSession(o, cwd, chain[0].ID)
	if err != nil {
		return nil, "", nil, err
	}
	ok := false
	defer func() {
		if !ok {
			w.Close()
		}
	}()
	reg := tool.NewRegistry()
	files := builtin.NewFileState() // per agent, so reads never leak across sessions
	snaps, err := session.NewSnapshots(filepath.Join(o.sessDir, sessionID+".backups"))
	if err != nil {
		return nil, "", nil, err
	}
	snap := snaps.Tool()
	for _, t := range []tool.Tool{
		builtin.NewRead(cwd, files), builtin.NewGlob(cwd), builtin.NewGrep(cwd),
		builtin.NewOutline(cwd),
		builtin.NewEdit(cwd, files, snap), builtin.NewWrite(cwd, files, snap),
		builtin.NewBash(cwd, sh),
	} {
		if err := reg.Register(t); err != nil {
			return nil, "", nil, err
		}
	}
	checker, err := newChecker(reg, cwd, cfg.Permissions, o.permMode, o.allow, o.addDirs)
	if err != nil {
		return nil, "", nil, err
	}
	var global string
	if home, err := os.UserHomeDir(); err == nil {
		global = filepath.Join(home, ".config", "torno", "AGENTS.md")
	}
	instr, err := instructions.Load(ctx, cwd, global)
	if err != nil {
		return nil, "", nil, err
	}
	a, err := agent.New(tuning(cfg, alias, agent.Config{
		Before:   permission.Before(checker),
		Provider: client, Tools: reg, Model: chain[0], Fallbacks: chain[1:], SessionID: sessionID,
		System: agent.SystemPrompt(reg, instr), WorkspaceNote: agent.WorkspaceNote(cwd, o.addDirs...),
		MaxRetries: retries, MaxTurns: maxTurnsFor(o.maxTurns, cfg),
		MaxCostUSD: maxCostFor(o.maxCost, cfg),
		History:    history, HistoryIDs: historyIDs, Recorder: w.Recorder(), Checkpoints: snaps,
	}))
	if err != nil {
		return nil, "", nil, err
	}
	ok = true
	return a, chain[0].ID, func() { w.Close() }, nil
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
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("log dir: %w", err)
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
