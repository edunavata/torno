// Command torno is a coding agent.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/edunavata/torno/internal/agent"
	"github.com/edunavata/torno/internal/config"
	"github.com/edunavata/torno/internal/id"
	"github.com/edunavata/torno/internal/instructions"
	"github.com/edunavata/torno/internal/llm/catalog"
	"github.com/edunavata/torno/internal/llm/openai"
	"github.com/edunavata/torno/internal/permission"
	"github.com/edunavata/torno/internal/shell"
	"github.com/edunavata/torno/internal/tool"
	"github.com/edunavata/torno/internal/tool/builtin"
	"github.com/edunavata/torno/internal/ui/headless"
)

func main() { os.Exit(run()) }

func run() int {
	var (
		prompt   = flag.String("p", "", "run `task` non-interactively and print the answer")
		model    = flag.String("model", "", "model alias from config, or a raw id like vendor/name (default: default_model)")
		maxTurns = flag.Int("max-turns", 0, "model calls per run (0: default)")
		format   = flag.String("output-format", headless.FormatText, "output format: text or json")
		debug    = flag.Bool("debug", false, "debug logging")
		quiet    = flag.Bool("quiet", false, "do not print the usage line (text format)")
	)
	flag.Parse()
	if *prompt == "" || (*format != headless.FormatText && *format != headless.FormatJSON) {
		fmt.Fprintln(os.Stderr, "usage: torno -p task [--model alias] [--max-turns n] [--output-format text|json] [--debug] [--quiet]")
		return 2
	}

	sessionID := id.New()
	closeLog, err := setupLogging(sessionID, *debug)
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

	a, modelID, err := build(ctx, *model, *maxTurns, sessionID)
	if err != nil {
		return headless.Fail(os.Stdout, *format, err, *model, sessionID)
	}
	var summary io.Writer = os.Stderr
	if *quiet {
		summary = nil
	}
	return headless.Run(ctx, os.Stdout, summary, *format, a.Run, *prompt, modelID, sessionID)
}

func fail(err error) int {
	slog.Error(err.Error())
	return 1
}

// build wires config, provider, catalog check and tools into an Agent.
func build(ctx context.Context, alias string, maxTurns int, sessionID string) (*agent.Agent, string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, "", fmt.Errorf("working directory: %w", err)
	}
	cfg, err := config.Load(cwd)
	if err != nil {
		return nil, "", fmt.Errorf("load config: %w", err)
	}
	if alias == "" {
		alias = cfg.DefaultModel
	}
	provider, ids, err := cfg.Chain(alias)
	if err != nil {
		return nil, "", err
	}
	p := cfg.Providers[provider]
	key, err := p.APIKey()
	if err != nil {
		return nil, "", err
	}
	retries := 0
	if p.MaxRetries != nil {
		retries = *p.MaxRetries
	}
	client := openai.New(p.BaseURL, key)

	cachePath, err := catalog.DefaultPath()
	if err != nil {
		return nil, "", err
	}
	chain, err := agent.ResolveModels(ctx, ids, catalog.New(client.ListModels, cachePath).Get)
	if err != nil {
		return nil, "", err
	}

	reg := tool.NewRegistry()
	files := builtin.NewFileState() // per agent, so reads never leak across sessions
	for _, t := range []tool.Tool{
		builtin.NewRead(cwd, files), builtin.NewGlob(cwd), builtin.NewGrep(cwd),
		builtin.NewEdit(cwd, files, nil), builtin.NewWrite(cwd, files, nil), // nil Snapshotter until sessions exist
		builtin.NewBash(cwd, shell.Local{}),
	} {
		if err := reg.Register(t); err != nil {
			return nil, "", err
		}
	}
	mode, err := permission.ParseMode(cfg.Permissions.Mode)
	if err != nil {
		return nil, "", fmt.Errorf("config: %w", err)
	}
	checker, err := permission.New(mode, reg, cwd, permission.Rules{
		Allow: cfg.Permissions.Allow, Ask: cfg.Permissions.Ask, Deny: cfg.Permissions.Deny,
	})
	if err != nil {
		return nil, "", fmt.Errorf("config: %w", err)
	}
	var global string
	if home, err := os.UserHomeDir(); err == nil {
		global = filepath.Join(home, ".config", "torno", "AGENTS.md")
	}
	instr, err := instructions.Load(ctx, cwd, global)
	if err != nil {
		return nil, "", err
	}
	return agent.New(agent.Config{
		Before:   permission.Before(checker),
		Provider: client, Tools: reg, Model: chain[0], Fallbacks: chain[1:], SessionID: sessionID,
		System: agent.SystemPrompt(cwd, reg, instr), MaxRetries: retries, MaxTurns: maxTurns,
	}), chain[0].ID, nil
}

// setupLogging sends JSON logs to a per-session file and warnings to stderr.
func setupLogging(sessionID string, debug bool) (func(), error) {
	level := slog.LevelInfo
	errLevel := slog.LevelWarn
	if debug {
		level, errLevel = slog.LevelDebug, slog.LevelDebug
	}
	h := slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: errLevel})
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			slog.SetDefault(slog.New(h))
			return func() {}, nil // no home: stderr only
		}
		dir = filepath.Join(home, ".local", "state")
	}
	dir = filepath.Join(dir, "torno", "logs")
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
