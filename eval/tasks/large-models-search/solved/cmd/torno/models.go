package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/BurntSushi/toml"

	"github.com/edunavata/torno/internal/config"
	"github.com/edunavata/torno/internal/llm/catalog"
	"github.com/edunavata/torno/internal/llm/openai"
	"github.com/edunavata/torno/internal/ui/headless"
)

// modelsUsage is the usage of the subcommand, printed after a bad command line.
const modelsUsage = `usage:
  torno models [--free] [--max-price X] [--search S] [--cache] [--batch] [--json] [--refresh]
  torno models --config [--json] [--refresh]

The first form lists the models of the provider that support tools, cheapest
input price first, with the config alias that points to each one.
The second form lists the models defined in the merged config instead.

Flags:
  --free            only models priced at $0 or with a ":free" id
  --max-price X     only models at most $X per 1M input tokens
  --search S        only models whose id or alias contains S (case-insensitive)
  --cache           only models with a cache-read price
  --batch           also list ":batch" variants
  --json            print the rows as JSON
  --refresh         download the model list instead of using the cache
`

// ANSI SGR sequences of the models table. They are used only when stdout is a
// terminal and NO_COLOR is unset.
const (
	modelsBold   = "\x1b[1m"
	modelsDim    = "\x1b[2m"
	modelsCyan   = "\x1b[36m"
	modelsYellow = "\x1b[33m"
	modelsReset  = "\x1b[0m"
)

// Layer names of a config alias: the embedded defaults, the user file, or the
// project file.
const (
	layerDefault = "default"
	layerUser    = "user"
	layerProject = "project"
)

// modelsOptions is the parsed command line of `torno models`.
type modelsOptions struct {
	free        bool
	batch       bool
	cache       bool
	json        bool
	configView  bool
	refresh     bool
	search      string
	maxPrice    float64
	maxPriceSet bool
}

// newModelsFlagSet returns the flag set of `torno models`. This is the only
// place its flags are registered, so modelsUsage and the command line cannot
// drift apart.
func newModelsFlagSet(o *modelsOptions) *flag.FlagSet {
	fs := flag.NewFlagSet("torno models", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&o.free, "free", false, "only models priced at $0 or with a :free id")
	fs.Float64Var(&o.maxPrice, "max-price", 0, "only models at most `X` dollars per 1M input tokens")
	fs.StringVar(&o.search, "search", "", "only models whose id or alias contains `S` (case-insensitive)")
	fs.BoolVar(&o.cache, "cache", false, "only models with a cache-read price")
	fs.BoolVar(&o.batch, "batch", false, "also list :batch variants")
	fs.BoolVar(&o.json, "json", false, "print the rows as JSON")
	fs.BoolVar(&o.configView, "config", false, "list the models of the merged config instead of the catalog")
	fs.BoolVar(&o.refresh, "refresh", false, "download the model list instead of using the cache")
	fs.Usage = func() {}
	return fs
}

// parseModels reads the `torno models` command line. A bad command line is an
// error and the caller exits with headless.ExitUsage; flag.ErrHelp is returned
// unchanged. The flag package writes nothing: modelsCmd prints the diagnostics.
func parseModels(args []string) (modelsOptions, error) {
	var o modelsOptions
	fs := newModelsFlagSet(&o)
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() > 0 {
		return o, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "max-price" {
			o.maxPriceSet = true
		}
	})
	switch {
	case o.maxPriceSet && o.maxPrice < 0:
		return o, errors.New("--max-price must be >= 0")
	case o.configView && (o.free || o.cache || o.batch || o.search != "" || o.maxPriceSet):
		return o, errors.New("--config lists every configured model: it cannot be combined with --free, --max-price, --search, --cache or --batch")
	}
	return o, nil
}

// modelsCmd runs the `torno models` subcommand. Everything the listing needs
// comes from the merged config and the catalog cache.
func modelsCmd(args []string, stdout, stderr io.Writer) int {
	opt, err := parseModels(args)
	switch {
	case errors.Is(err, flag.ErrHelp):
		fmt.Fprint(stdout, modelsUsage)
		return headless.ExitOK
	case err != nil:
		fmt.Fprintf(stderr, "torno models: %v\n", err)
		fmt.Fprintln(stderr, "run 'torno models -h' for usage")
		return headless.ExitUsage
	}
	cwd, err := os.Getwd()
	if err != nil {
		return modelsFail(stderr, err)
	}
	cfg, err := config.Load(cwd)
	if err != nil {
		return modelsFail(stderr, fmt.Errorf("load config: %w", err))
	}
	userPath, projectPath := configPaths(cwd)
	layers, err := configLayers(userPath, projectPath)
	if err != nil {
		return modelsFail(stderr, err)
	}
	list, err := catalogList(cfg)
	if err != nil {
		return modelsFail(stderr, err)
	}
	env := modelsEnv{
		stdout: stdout, stderr: stderr,
		tty: isTTYFile(stdout), color: useColor(stdout),
		cfg: cfg, layers: layers, list: list,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := runModels(ctx, env, opt); err != nil {
		return modelsFail(stderr, err)
	}
	return headless.ExitOK
}

// modelsFail reports an error of the subcommand and returns its exit code.
func modelsFail(stderr io.Writer, err error) int {
	fmt.Fprintf(stderr, "torno models: %v\n", err)
	return headless.ExitError
}

// modelsEnv is everything `torno models` reads from outside: the writers, how
// the output may look, the merged config and the catalog. Tests replace the
// pieces that would reach the network or the real config.
type modelsEnv struct {
	stdout io.Writer
	stderr io.Writer
	// tty reports whether stdout is a terminal: there the columns are aligned.
	tty bool
	// color adds ANSI colors: a terminal, and NO_COLOR unset.
	color  bool
	cfg    *config.Config    // merged config, every layer
	layers map[string]string // alias -> layer that defined it
	list   func(ctx context.Context, refresh bool) ([]catalog.Entry, error)
}

// runModels writes the rows the command line selected: the catalog listing, or
// the config view.
func runModels(ctx context.Context, env modelsEnv, opt modelsOptions) error {
	entries, err := env.list(ctx, opt.refresh)
	if err != nil {
		return err
	}
	if opt.configView {
		rows := configRows(env.cfg, env.layers, entries)
		if opt.json {
			return writeJSON(env.stdout, rows)
		}
		return configTable(rows).write(env.stdout, env.tty, env.color)
	}
	rows := modelRows(entries, opt, aliasByID(env.cfg))
	if opt.json {
		return writeJSON(env.stdout, rows)
	}
	return modelTable(rows).write(env.stdout, env.tty, env.color)
}

// catalogList returns the catalog the subcommand reads, built on the provider of
// the default model. The API key is read only when a fetch is actually due, so a
// fresh cache works with no key in the environment.
func catalogList(cfg *config.Config) (func(context.Context, bool) ([]catalog.Entry, error), error) {
	path, err := catalog.DefaultPath()
	if err != nil {
		return nil, fmt.Errorf("cache path: %w", err)
	}
	p := cfg.Providers[cfg.Models[cfg.DefaultModel].Provider]
	fetch := func(ctx context.Context) ([]byte, error) {
		key, err := p.APIKey()
		if err != nil {
			return nil, err
		}
		return openai.New(p.BaseURL, key).ListModels(ctx)
	}
	c := catalog.New(fetch, path)
	return func(ctx context.Context, refresh bool) ([]catalog.Entry, error) {
		if refresh {
			return c.Refresh(ctx)
		}
		return c.List(ctx)
	}, nil
}

// configPaths returns the user and the project config file, the same two that
// config.Load merges.
func configPaths(cwd string) (user, project string) {
	return config.UserPath(), filepath.Join(cwd, ".torno", "config.toml")
}

// configLayers reports the layer that defined each model alias: the project file
// wins over the user file, and an alias in neither comes from the embedded
// defaults. internal/config merges the layers without recording where an alias
// came from, so the two files named by configPaths are read once more here.
func configLayers(userPath, projectPath string) (map[string]string, error) {
	layers := map[string]string{}
	for _, l := range []struct{ path, layer string }{
		{userPath, layerUser},
		{projectPath, layerProject},
	} {
		if l.path == "" {
			continue
		}
		data, err := os.ReadFile(l.path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read config %s: %w", l.path, err)
		}
		var file struct {
			Models map[string]map[string]any `toml:"models"`
		}
		if _, err := toml.Decode(string(data), &file); err != nil {
			return nil, fmt.Errorf("parse config %s: %w", l.path, err)
		}
		for name := range file.Models {
			layers[name] = l.layer
		}
	}
	return layers, nil
}

// modelRow is one line of the catalog listing: a model that supports tools, with
// the config alias that points to it.
type modelRow struct {
	ID                  string   `json:"id"`
	Alias               *string  `json:"alias"`
	InputPerMillion     float64  `json:"input_price_per_million"`
	OutputPerMillion    float64  `json:"output_price_per_million"`
	CacheReadPerMillion *float64 `json:"cache_read_price_per_million"`
	ContextWindow       int      `json:"context_window"`
}

// modelRows filters the catalog for the command line and sorts what is left by
// input price. Only tool-capable models are listed, ":batch" variants stay
// hidden unless asked for.
func modelRows(entries []catalog.Entry, opt modelsOptions, aliases map[string]string) []modelRow {
	rows := make([]modelRow, 0, len(entries))
	for _, e := range entries {
		if !e.SupportsTools {
			continue
		}
		if !opt.batch && strings.HasSuffix(e.ID, ":batch") {
			continue
		}
		if opt.search != "" && !containsFold(e.ID, opt.search) && !containsFold(aliases[e.ID], opt.search) {
			continue
		}
		if opt.cache && e.CacheReadPrice <= 0 {
			continue
		}
		row := modelRow{
			ID:               e.ID,
			InputPerMillion:  perMillion(e.PromptPrice),
			OutputPerMillion: perMillion(e.CompletionPrice),
			ContextWindow:    e.ContextWindow,
		}
		if e.CacheReadPrice > 0 {
			cache := perMillion(e.CacheReadPrice)
			row.CacheReadPerMillion = &cache
		}
		if opt.maxPriceSet && row.InputPerMillion > opt.maxPrice {
			continue
		}
		if opt.free && !isFree(e) {
			continue
		}
		if alias, ok := aliases[e.ID]; ok {
			row.Alias = &alias
		}
		rows = append(rows, row)
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].InputPerMillion != rows[j].InputPerMillion {
			return rows[i].InputPerMillion < rows[j].InputPerMillion
		}
		return rows[i].ID < rows[j].ID
	})
	return rows
}

// modelTable lays the catalog rows out as a table.
func modelTable(rows []modelRow) table {
	t := table{
		header: []string{"ID", "IN$/M", "OUT$/M", "CACHE$/M", "CONTEXT", "ALIAS"},
		right:  []bool{false, true, true, true, true, false},
	}
	for _, r := range rows {
		t.rows = append(t.rows, []cell{
			{text: r.ID},
			{text: money(r.InputPerMillion)},
			{text: money(r.OutputPerMillion)},
			priceCell(r.CacheReadPerMillion),
			{text: strconv.Itoa(r.ContextWindow)},
			{text: aliasText(r.Alias), color: modelsCyan},
		})
	}
	return t
}

// configRow is one line of `torno models --config`: an alias of the merged config
// with its definition and the catalog prices of the model it points to.
type configRow struct {
	Alias               string   `json:"alias"`
	ID                  string   `json:"id"`
	Layer               string   `json:"layer"`
	DefaultModel        bool     `json:"default_model"`
	ReasoningEffort     string   `json:"reasoning_effort"`
	Fallback            []string `json:"fallback"`
	InputPerMillion     *float64 `json:"input_price_per_million"`
	OutputPerMillion    *float64 `json:"output_price_per_million"`
	CacheReadPerMillion *float64 `json:"cache_read_price_per_million"`
	Warning             string   `json:"warning"`
}

// configRows turns the merged config into one row per alias, alphabetically,
// adding the prices of the model the alias points to. An alias whose model is
// missing from the catalog, or which does not support tools, is marked with a
// warning instead of prices.
func configRows(cfg *config.Config, layers map[string]string, entries []catalog.Entry) []configRow {
	byID := make(map[string]catalog.Model, len(entries))
	for _, e := range entries {
		byID[e.ID] = e.Model
	}
	names := sortedAliases(cfg)
	rows := make([]configRow, 0, len(names))
	for _, name := range names {
		m := cfg.Models[name]
		row := configRow{
			Alias:           name,
			ID:              m.ID,
			Layer:           layers[name],
			DefaultModel:    name == cfg.DefaultModel,
			ReasoningEffort: m.ReasoningEffort,
			Fallback:        append([]string{}, m.Fallback...),
		}
		if row.Layer == "" {
			row.Layer = layerDefault
		}
		info, ok := byID[m.ID]
		switch {
		case !ok:
			row.Warning = "not in catalog"
		default:
			in, out := perMillion(info.PromptPrice), perMillion(info.CompletionPrice)
			row.InputPerMillion, row.OutputPerMillion = &in, &out
			if info.CacheReadPrice > 0 {
				cache := perMillion(info.CacheReadPrice)
				row.CacheReadPerMillion = &cache
			}
			if !info.SupportsTools {
				row.Warning = "no tool support"
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// configTable lays the config rows out as a table.
func configTable(rows []configRow) table {
	t := table{
		header: []string{"ALIAS", "LAYER", "DEFAULT", "ID", "EFFORT", "FALLBACK", "IN$/M", "OUT$/M", "CACHE$/M", "WARNING"},
		right:  []bool{false, false, false, false, false, false, true, true, true, false},
	}
	for _, r := range rows {
		t.rows = append(t.rows, []cell{
			{text: r.Alias, color: modelsBold},
			{text: r.Layer},
			{text: yesNo(r.DefaultModel)},
			{text: r.ID},
			{text: orDash(r.ReasoningEffort)},
			{text: chainText(r.Fallback)},
			priceCell(r.InputPerMillion),
			priceCell(r.OutputPerMillion),
			priceCell(r.CacheReadPerMillion),
			{text: r.Warning, color: modelsYellow},
		})
	}
	return t
}

// writeJSON prints v as one JSON document, indented two spaces, for scripts.
func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// aliasByID maps a model id to the config alias that points to it, for the alias
// column of the listing. Several aliases may share an id: the first
// alphabetically wins.
func aliasByID(cfg *config.Config) map[string]string {
	out := map[string]string{}
	for _, name := range sortedAliases(cfg) {
		if id := cfg.Models[name].ID; out[id] == "" {
			out[id] = name
		}
	}
	return out
}

// sortedAliases returns the alias names of the config, alphabetically.
func sortedAliases(cfg *config.Config) []string {
	names := make([]string, 0, len(cfg.Models))
	for name := range cfg.Models {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// isFree reports whether a model is free: the provider prices it at $0, or the
// id marks the free variant with a ":free" suffix.
func isFree(e catalog.Entry) bool {
	return e.Free || strings.HasSuffix(e.ID, ":free")
}

// perMillion turns a per-token price into dollars per million tokens, rounded to
// a millionth so the numbers a table or a script shows are clean: 3e-7 per token
// must read as 0.3 and not 0.30000000000000004.
func perMillion(price float64) float64 {
	return math.Round(price*1e12) / 1e6
}

// money formats a dollars-per-million price with no trailing zeros.
func money(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// priceCell renders an optional price: "-" when the catalog has none.
func priceCell(v *float64) cell {
	if v == nil {
		return cell{text: "-", color: modelsDim}
	}
	return cell{text: money(*v)}
}

// aliasText renders the alias column of the listing.
func aliasText(alias *string) string {
	if alias == nil {
		return "-"
	}
	return *alias
}

// chainText renders a fallback chain as a list of alias names.
func chainText(chain []string) string {
	if len(chain) == 0 {
		return "-"
	}
	return strings.Join(chain, " -> ")
}

// yesNo renders a boolean column.
func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "-"
}

// orDash renders an empty value as "-".
func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// containsFold reports whether s contains sub, ignoring case.
func containsFold(s, sub string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(sub))
}

// isTTYFile reports whether w is a terminal.
func isTTYFile(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && isTTY(f)
}

// useColor reports whether w may be written with ANSI colors: it must be a
// terminal and NO_COLOR must be unset.
func useColor(w io.Writer) bool {
	if _, ok := os.LookupEnv("NO_COLOR"); ok {
		return false
	}
	return isTTYFile(w)
}

// cell is one table cell: its text and the ANSI color to paint it with when
// colors are on.
type cell struct {
	text  string
	color string
}

// table is a header and its rows, ready to be printed either as aligned columns
// or as plain TSV.
type table struct {
	header []string
	rows   [][]cell
	right  []bool // columns to right-align: the numbers
}

// write prints t to w. On a terminal the columns are padded and aligned and the
// colors are used; through a pipe or into a file the cells are plain,
// tab-separated, so cut and awk work on them.
func (t table) write(w io.Writer, tty, color bool) error {
	var b strings.Builder
	if tty {
		t.aligned(&b, color)
	} else {
		t.tsv(&b)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// tsv writes the header and the rows as tab-separated fields.
func (t table) tsv(b *strings.Builder) {
	writeRow := func(texts []string) {
		b.WriteString(strings.Join(texts, "\t"))
		b.WriteByte('\n')
	}
	writeRow(t.header)
	for _, row := range t.rows {
		texts := make([]string, len(row))
		for i, c := range row {
			texts[i] = c.text
		}
		writeRow(texts)
	}
}

// aligned writes the header and the rows in columns padded to the widest cell.
func (t table) aligned(b *strings.Builder, color bool) {
	widths := make([]int, len(t.header))
	for i, h := range t.header {
		widths[i] = utf8.RuneCountInString(h)
	}
	for _, row := range t.rows {
		for i, c := range row {
			if n := utf8.RuneCountInString(c.text); n > widths[i] {
				widths[i] = n
			}
		}
	}
	writeRow := func(texts []string, colors []string) {
		for i, s := range texts {
			if i > 0 {
				b.WriteString("  ")
			}
			pad := strings.Repeat(" ", widths[i]-utf8.RuneCountInString(s))
			if t.right[i] {
				b.WriteString(pad)
			}
			if color && colors[i] != "" {
				b.WriteString(colors[i])
			}
			b.WriteString(s)
			if color && colors[i] != "" {
				b.WriteString(modelsReset)
			}
			if !t.right[i] && i < len(texts)-1 {
				b.WriteString(pad)
			}
		}
		b.WriteByte('\n')
	}
	colors := make([]string, len(t.header))
	if color {
		for i := range colors {
			colors[i] = modelsBold
		}
	}
	writeRow(t.header, colors)
	for _, row := range t.rows {
		texts, cellColors := make([]string, len(row)), make([]string, len(row))
		for i, c := range row {
			texts[i], cellColors[i] = c.text, c.color
		}
		writeRow(texts, cellColors)
	}
}
