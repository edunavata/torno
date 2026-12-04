// Command torno is a coding agent.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/edunavata/torno/internal/agent"
	"github.com/edunavata/torno/internal/config"
	"github.com/edunavata/torno/internal/llm/catalog"
	"github.com/edunavata/torno/internal/llm/openai"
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
	)
	flag.Parse()
	if *prompt == "" || (*format != headless.FormatText && *format != headless.FormatJSON) {
		fmt.Fprintln(os.Stderr, "usage: torno -p task [--model alias] [--max-turns n] [--output-format text|json] [--debug]")
		return 2
	}

	sessionID, err := newUUID()
	if err != nil {
		return fail(err)
	}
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
		return fail(err)
	}
	return headless.Run(ctx, os.Stdout, *format, a.Run, *prompt, modelID, sessionID)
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
	m, ok := cfg.Models[alias]
	if !ok {
		if !strings.Contains(alias, "/") {
			return nil, "", fmt.Errorf("unknown model %q (use a config alias or a raw id like vendor/name)", alias)
		}
		// Raw provider id: use the default model's provider.
		m = config.Model{Provider: cfg.Models[cfg.DefaultModel].Provider, ID: alias}
	}
	p, ok := cfg.Providers[m.Provider]
	if !ok {
		return nil, "", fmt.Errorf("model %q: unknown provider %q", alias, m.Provider)
	}
	key, err := p.APIKey()
	if err != nil {
		return nil, "", err
	}
	retries := 0
	if p.MaxRetries != nil {
		retries = *p.MaxRetries
	}
	client := openai.New(p.BaseURL, key, retries)

	cachePath, err := catalog.DefaultPath()
	if err != nil {
		return nil, "", err
	}
	info, err := catalog.New(client.ListModels, cachePath).Get(ctx, m.ID)
	if err != nil {
		// Without catalog data we cannot verify tool support: fatal.
		return nil, "", fmt.Errorf("model catalog: %w", err)
	}
	if !info.SupportsTools {
		return nil, "", fmt.Errorf("model %q does not support tools", m.ID)
	}

	reg := tool.NewRegistry()
	for _, t := range []tool.Tool{builtin.NewRead(cwd), builtin.NewGlob(cwd), builtin.NewGrep(cwd)} {
		if err := reg.Register(t); err != nil {
			return nil, "", err
		}
	}
	return agent.New(agent.Config{
		Provider: client, Tools: reg, Model: m.ID, SessionID: sessionID,
		System: agent.SystemPrompt(cwd, reg), Cost: info.Cost,
		MaxRetries: retries, MaxTurns: maxTurns,
	}), m.ID, nil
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
