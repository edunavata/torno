package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/config"
	"github.com/edunavata/torno/internal/llm/catalog"
	"github.com/edunavata/torno/internal/ui/headless"
)

// price turns the dollars-per-million prices the tests read into the per-token
// prices the catalog stores.
func price(perMillion float64) float64 { return perMillion / 1e6 }

// testEntry builds a catalog entry with prices in dollars per million tokens.
func testEntry(id string, in, out, cache float64, context int, tools bool) catalog.Entry {
	return catalog.Entry{ID: id, Model: catalog.Model{
		PromptPrice:     price(in),
		CompletionPrice: price(out),
		CacheReadPrice:  price(cache),
		ContextWindow:   context,
		SupportsTools:   tools,
		Free:            in == 0 && out == 0,
	}}
}

// testCatalog is the catalog every listing test runs against: free models, paid
// ones, hidden batch variants and models without tool support.
func testCatalog() []catalog.Entry {
	return []catalog.Entry{
		testEntry("google/gemma-4-31b-it:free", 0, 0, 0, 262144, true),
		testEntry("zeta/mid:free", 0, 0, 0, 32000, true),
		testEntry("zeta/paid-small", 0.1, 0.4, 0.025, 128000, true),
		testEntry("zeta/paid-big", 0.3, 1.2, 0.06, 200000, true),
		testEntry("zeta/paid-big:batch", 0.15, 0.6, 0, 200000, true),
		testEntry("zeta/paid-small:batch", 0.05, 0.2, 0, 128000, true),
		testEntry("acme/no-tools", 0.01, 0.02, 0, 64000, false),
		testEntry("acme/free-no-tools:free", 0, 0, 0, 8000, false),
	}
}

// emptyConfig is a merged config with no alias, for the tests that only look at
// the catalog.
func emptyConfig() *config.Config {
	return &config.Config{DefaultModel: "none", Models: map[string]config.Model{}}
}

// runFixture runs the output path of the subcommand against the test catalog,
// piped: tab-separated fields and no colors. It returns what went to stdout.
func runFixture(t *testing.T, opt modelsOptions, cfg *config.Config, layers map[string]string) string {
	t.Helper()
	var out bytes.Buffer
	env := modelsEnv{stdout: &out, stderr: &out, cfg: cfg, layers: layers}
	env.list = func(context.Context, bool) ([]catalog.Entry, error) { return testCatalog(), nil }
	if err := runModels(context.Background(), env, opt); err != nil {
		t.Fatalf("runModels: %v", err)
	}
	return out.String()
}

// listedIDs returns the id column of every row of a tab-separated listing.
func listedIDs(t *testing.T, out string) []string {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) == 0 || lines[0] != "ID\tIN$/M\tOUT$/M\tCACHE$/M\tCONTEXT\tALIAS" {
		t.Fatalf("unexpected header in:\n%s", out)
	}
	got := make([]string, 0, len(lines)-1)
	for _, l := range lines[1:] {
		got = append(got, strings.Split(l, "\t")[0])
	}
	return got
}

func TestModelsFilterFree(t *testing.T) {
	got := listedIDs(t, runFixture(t, modelsOptions{free: true}, emptyConfig(), nil))
	want := []string{"google/gemma-4-31b-it:free", "zeta/mid:free"}
	if !slices.Equal(got, want) {
		t.Errorf("--free listed %v, want %v", got, want)
	}
}

func TestModelsFilterMaxPrice(t *testing.T) {
	tests := []struct {
		name     string
		maxPrice float64
		batch    bool
		cache    bool
		search   string
		want     []string
	}{
		{name: "0.3 keeps everything priced up to it", maxPrice: 0.3,
			want: []string{"google/gemma-4-31b-it:free", "zeta/mid:free", "zeta/paid-small", "zeta/paid-big"}},
		{name: "0.1 is inclusive", maxPrice: 0.1,
			want: []string{"google/gemma-4-31b-it:free", "zeta/mid:free", "zeta/paid-small"}},
		{name: "0 keeps the free models", maxPrice: 0,
			want: []string{"google/gemma-4-31b-it:free", "zeta/mid:free"}},
		{name: "batch variants are listed when asked for", maxPrice: 0.05, batch: true,
			want: []string{"google/gemma-4-31b-it:free", "zeta/mid:free", "zeta/paid-small:batch"}},
		{name: "cheapest first", maxPrice: 1, batch: true,
			want: []string{"google/gemma-4-31b-it:free", "zeta/mid:free", "zeta/paid-small:batch",
				"zeta/paid-small", "zeta/paid-big:batch", "zeta/paid-big"}},
		{name: "only models with a cache read price", maxPrice: 1, cache: true,
			want: []string{"zeta/paid-small", "zeta/paid-big"}},
		{name: "search is a substring of the id, ignoring case", maxPrice: 1, search: "Zeta/Paid",
			want: []string{"zeta/paid-small", "zeta/paid-big"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opt := modelsOptions{maxPrice: tt.maxPrice, maxPriceSet: true, batch: tt.batch, cache: tt.cache, search: tt.search}
			got := listedIDs(t, runFixture(t, opt, emptyConfig(), nil))
			if !slices.Equal(got, tt.want) {
				t.Errorf("listed %v, want %v", got, tt.want)
			}
		})
	}
}

func TestModelsJSON(t *testing.T) {
	out := runFixture(t, modelsOptions{maxPrice: 0.1, maxPriceSet: true, json: true}, emptyConfig(), nil)
	if strings.Contains(out, "\x1b[") {
		t.Errorf("JSON output carries ANSI colors:\n%s", out)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("unmarshal %q: %v", out, err)
	}
	if len(rows) != 3 {
		t.Fatalf("got %d rows, want 3: %s", len(rows), out)
	}
	wantKeys := []string{"alias", "cache_read_price_per_million", "context_window",
		"id", "input_price_per_million", "output_price_per_million"}
	for i, row := range rows {
		keys := make([]string, 0, len(row))
		for k := range row {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		if !slices.Equal(keys, wantKeys) {
			t.Errorf("row %d has fields %v, want %v", i, keys, wantKeys)
		}
	}
	// The prices are dollars per million, and a missing one is null, not 0.
	if got := rows[2]; got["id"] != "zeta/paid-small" || got["input_price_per_million"] != 0.1 ||
		got["output_price_per_million"] != 0.4 || got["cache_read_price_per_million"] != 0.025 ||
		got["context_window"] != float64(128000) || got["alias"] != nil {
		t.Errorf("zeta/paid-small row = %v", got)
	}
	if got := rows[0]; got["cache_read_price_per_million"] != nil || got["alias"] != nil {
		t.Errorf("free model row = %v, want no cache price and no alias", got)
	}
	// No match is an empty array, so a script always decodes a list.
	empty := runFixture(t, modelsOptions{search: "nothing", json: true}, emptyConfig(), nil)
	if got := strings.TrimSpace(empty); got != "[]" {
		t.Errorf("empty listing = %q, want []", got)
	}
}

func TestModelsShowsAliases(t *testing.T) {
	cfg := &config.Config{
		DefaultModel: "coder",
		Models: map[string]config.Model{
			"coder":   {Provider: "openrouter", ID: "zeta/paid-big"},
			"cheap":   {Provider: "openrouter", ID: "zeta/paid-small"},
			"dupe":    {Provider: "openrouter", ID: "zeta/paid-small"},
			"missing": {Provider: "openrouter", ID: "acme/gone"},
		},
	}
	out := runFixture(t, modelsOptions{}, cfg, nil)
	got := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	want := []string{
		"ID\tIN$/M\tOUT$/M\tCACHE$/M\tCONTEXT\tALIAS",
		"google/gemma-4-31b-it:free\t0\t0\t-\t262144\t-",
		"zeta/mid:free\t0\t0\t-\t32000\t-",
		"zeta/paid-small\t0.1\t0.4\t0.025\t128000\tcheap",
		"zeta/paid-big\t0.3\t1.2\t0.06\t200000\tcoder",
	}
	if !slices.Equal(got, want) {
		t.Errorf("listing =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestModelsConfigView(t *testing.T) {
	cfg := &config.Config{
		DefaultModel: "coder",
		Models: map[string]config.Model{
			"coder":   {Provider: "openrouter", ID: "zeta/paid-big", ReasoningEffort: "high", Fallback: []string{"backup"}},
			"backup":  {Provider: "openrouter", ID: "zeta/paid-small"},
			"batch":   {Provider: "openrouter", ID: "zeta/paid-big:batch", ReasoningEffort: "low"},
			"gone":    {Provider: "openrouter", ID: "acme/gone"},
			"notools": {Provider: "openrouter", ID: "acme/no-tools", ReasoningEffort: "minimal"},
		},
	}
	layers := map[string]string{"coder": "user", "batch": "project", "notools": "project"}
	out := runFixture(t, modelsOptions{configView: true}, cfg, layers)
	got := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	want := []string{
		"ALIAS\tLAYER\tDEFAULT\tID\tEFFORT\tFALLBACK\tIN$/M\tOUT$/M\tCACHE$/M\tWARNING",
		"backup\tdefault\t-\tzeta/paid-small\t-\t-\t0.1\t0.4\t0.025\t",
		"batch\tproject\t-\tzeta/paid-big:batch\tlow\t-\t0.15\t0.6\t-\t",
		"coder\tuser\tyes\tzeta/paid-big\thigh\tbackup\t0.3\t1.2\t0.06\t",
		"gone\tdefault\t-\tacme/gone\t-\t-\t-\t-\t-\tnot in catalog",
		"notools\tproject\t-\tacme/no-tools\tminimal\t-\t0.01\t0.02\t-\tno tool support",
	}
	if !slices.Equal(got, want) {
		t.Errorf("config view =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// The same rows as JSON, with the prices of the catalog and the warnings.
	jsonOut := runFixture(t, modelsOptions{configView: true, json: true}, cfg, layers)
	var rows []configRow
	if err := json.Unmarshal([]byte(jsonOut), &rows); err != nil {
		t.Fatalf("unmarshal %q: %v", jsonOut, err)
	}
	if len(rows) != 5 || rows[2].Alias != "coder" || rows[2].Layer != "user" || !rows[2].DefaultModel ||
		rows[2].ReasoningEffort != "high" || !slices.Equal(rows[2].Fallback, []string{"backup"}) ||
		rows[2].InputPerMillion == nil || *rows[2].InputPerMillion != 0.3 {
		t.Errorf("coder row = %+v", rows[2])
	}
	if rows[3].Warning != "not in catalog" || rows[3].InputPerMillion != nil {
		t.Errorf("gone row = %+v", rows[3])
	}
	if rows[4].Warning != "no tool support" {
		t.Errorf("notools row = %+v", rows[4])
	}
}

// TestModelsTTY checks the aligned, colored layout of both views, and that a
// terminal with NO_COLOR still aligns the columns without any ANSI escape.
func TestModelsTTY(t *testing.T) {
	cfg := &config.Config{
		DefaultModel: "coder",
		Models:       map[string]config.Model{"coder": {Provider: "openrouter", ID: "zeta/paid-big"}},
	}
	list := func(ctx context.Context, refresh bool) ([]catalog.Entry, error) { return testCatalog(), nil }
	var out bytes.Buffer
	env := modelsEnv{stdout: &out, stderr: &out, tty: true, color: true, cfg: cfg, list: list}
	if err := runModels(context.Background(), env, modelsOptions{free: true}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("got %d lines, want 3:\n%s", len(lines), out.String())
	}
	// Columns: the widest id, then the numbers right-aligned in a column as wide
	// as its header. The last column is not padded.
	padRight := func(s string, w int) string { return s + strings.Repeat(" ", w-len(s)) }
	padLeft := func(s string, w int) string { return strings.Repeat(" ", w-len(s)) + s }
	want := []string{
		padRight("ID", 26) + "  " + padLeft("IN$/M", 5) + "  " + padLeft("OUT$/M", 6) + "  " +
			padLeft("CACHE$/M", 8) + "  " + padLeft("CONTEXT", 7) + "  ALIAS",
		padRight("google/gemma-4-31b-it:free", 26) + "  " + padLeft("0", 5) + "  " + padLeft("0", 6) + "  " +
			padLeft("-", 8) + "  " + padLeft("262144", 7) + "  -",
		padRight("zeta/mid:free", 26) + "  " + padLeft("0", 5) + "  " + padLeft("0", 6) + "  " +
			padLeft("-", 8) + "  " + padLeft("32000", 7) + "  -",
	}
	for i, l := range lines {
		if got := stripANSI(l); got != want[i] {
			t.Errorf("line %d = %q\nwant %q", i, got, want[i])
		}
	}
	if !strings.Contains(lines[0], modelsBold) || !strings.Contains(lines[1], modelsDim) {
		t.Errorf("no colors on a terminal:\n%s", out.String())
	}

	// NO_COLOR keeps the alignment and drops the escapes.
	out.Reset()
	env.color = false
	if err := runModels(context.Background(), env, modelsOptions{free: true}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "\x1b[") {
		t.Errorf("NO_COLOR output has escapes:\n%s", out.String())
	}
	if got := strings.Split(out.String(), "\n")[0]; got != want[0] {
		t.Errorf("header = %q, want %q", got, want[0])
	}
}

// stripANSI removes the SGR sequences of a colored line.
func stripANSI(s string) string {
	for {
		i := strings.Index(s, "\x1b[")
		if i < 0 {
			return s
		}
		j := strings.Index(s[i:], "m")
		if j < 0 {
			return s
		}
		s = s[:i] + s[i+j+1:]
	}
}

func TestModelsUsageExit64(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want int
	}{
		{"bad price", []string{"models", "--max-price", "cheap"}, headless.ExitUsage},
		{"negative price", []string{"models", "--max-price", "-1"}, headless.ExitUsage},
		{"unknown flag", []string{"models", "--nope"}, headless.ExitUsage},
		{"unexpected argument", []string{"models", "extra"}, headless.ExitUsage},
		{"config with a filter", []string{"models", "--config", "--free"}, headless.ExitUsage},
		{"help", []string{"models", "-h"}, headless.ExitOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr strings.Builder
			if got := run(tt.args, &stdout, &stderr); got != tt.want {
				t.Fatalf("run(%q) = %d, want %d; stderr: %s", tt.args, got, tt.want, stderr.String())
			}
			if tt.want == headless.ExitUsage && !strings.Contains(stderr.String(), "run 'torno models -h' for usage") {
				t.Errorf("usage error printed no hint: %q", stderr.String())
			}
			if tt.want == headless.ExitOK && !strings.Contains(stdout.String(), "usage:") {
				t.Errorf("models -h printed no usage to stdout: %q", stdout.String())
			}
		})
	}
}

// TestModelsBadFlagPrintsOnce checks that a bad `torno models` command line
// prints exactly one error line and the hint, with no flag dump.
func TestModelsBadFlagPrintsOnce(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{"unknown flag", []string{"models", "--nope"}, "flag provided but not defined: -nope"},
		{"bad price", []string{"models", "--max-price", "cheap"}, `invalid value "cheap" for flag -max-price`},
		{"unexpected argument", []string{"models", "extra"}, `unexpected argument "extra"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr strings.Builder
			if got := run(tt.args, &stdout, &stderr); got != headless.ExitUsage {
				t.Fatalf("run(%q) = %d, want %d", tt.args, got, headless.ExitUsage)
			}
			lines := strings.Split(strings.TrimSuffix(stderr.String(), "\n"), "\n")
			if len(lines) != 2 {
				t.Fatalf("stderr lines = %d, want 2:\n%s", len(lines), stderr.String())
			}
			if !strings.Contains(lines[0], tt.wantErr) {
				t.Errorf("stderr line 1 = %q, want it to contain %q", lines[0], tt.wantErr)
			}
			if strings.Contains(stderr.String(), "--refresh") {
				t.Errorf("stderr repeats the flag dump:\n%s", stderr.String())
			}
		})
	}
}

func TestModelsConfigLayers(t *testing.T) {
	home := t.TempDir()
	project := t.TempDir()
	setHome(t, home)
	writeTestFile(t, filepath.Join(home, ".config", "torno", "config.toml"),
		"[models.from-user]\nprovider = \"openrouter\"\nid = \"a/b\"\n")
	writeTestFile(t, filepath.Join(project, ".torno", "config.toml"),
		"[models.from-project]\nprovider = \"openrouter\"\nid = \"c/d\"\n[models.shared]\nprovider = \"openrouter\"\nid = \"e/f\"\n")

	user, proj := configPaths(project)
	if user != filepath.Join(home, ".config", "torno", "config.toml") || proj != filepath.Join(project, ".torno", "config.toml") {
		t.Fatalf("configPaths = %q, %q", user, proj)
	}
	layers, err := configLayers(user, proj)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"from-user": layerUser, "from-project": layerProject, "shared": layerProject}
	for name, layer := range want {
		if layers[name] != layer {
			t.Errorf("layers[%q] = %q, want %q", name, layers[name], layer)
		}
	}
	// No files at all: every alias comes from the embedded defaults.
	if l, err := configLayers(filepath.Join(home, "nope.toml"), filepath.Join(home, "also-nope.toml")); err != nil || len(l) != 0 {
		t.Errorf("configLayers with no file = %v, %v; want an empty map", l, err)
	}
}

// TestModelsUsesCache runs the whole subcommand, config loading and catalog
// included, with a user config and a warm cache: no network is needed, and the
// alias of the config shows up in the row of the model it points to.
func TestModelsUsesCache(t *testing.T) {
	home, cache := t.TempDir(), t.TempDir()
	setHome(t, home)
	t.Setenv("XDG_CACHE_HOME", cache)
	writeTestFile(t, filepath.Join(home, ".config", "torno", "config.toml"),
		"[models.mine]\nprovider = \"openrouter\"\nid = \"acme/only-mine\"\n")
	writeTestFile(t, filepath.Join(cache, "torno", "models.json"),
		`{"data":[`+
			`{"id":"z-ai/glm-5.3-flash","context_length":200000,"pricing":{"prompt":"0.0000003","completion":"0.0000012","input_cache_read":"0.00000006"},"supported_parameters":["tools"]},`+
			`{"id":"acme/only-mine","context_length":100000,"pricing":{"prompt":"0.0000005","completion":"0.000002","input_cache_read":"0.0000001"},"supported_parameters":["tools"]}]}`)

	var out, stderr bytes.Buffer
	if got := modelsCmd([]string{"--search", "only-mine", "--json"}, &out, &stderr); got != headless.ExitOK {
		t.Fatalf("modelsCmd = %d; stderr: %s", got, stderr.String())
	}
	var rows []modelRow
	if err := json.Unmarshal(out.Bytes(), &rows); err != nil {
		t.Fatalf("unmarshal %q: %v", out.String(), err)
	}
	if len(rows) != 1 || rows[0].ID != "acme/only-mine" || rows[0].Alias == nil || *rows[0].Alias != "mine" ||
		rows[0].InputPerMillion != 0.5 || rows[0].OutputPerMillion != 2 ||
		rows[0].CacheReadPerMillion == nil || *rows[0].CacheReadPerMillion != 0.1 {
		t.Fatalf("rows = %+v", rows)
	}

	// The alias of the user file is not the only one: the aliases of the embedded
	// defaults are listed too, and named as such.
	out.Reset()
	if got := modelsCmd([]string{"--config", "--json"}, &out, &stderr); got != headless.ExitOK {
		t.Fatalf("modelsCmd --config = %d; stderr: %s", got, stderr.String())
	}
	var cfgRows []configRow
	if err := json.Unmarshal(out.Bytes(), &cfgRows); err != nil {
		t.Fatalf("unmarshal %q: %v", out.String(), err)
	}
	layers := map[string]string{}
	for _, r := range cfgRows {
		layers[r.Alias] = r.Layer
	}
	if layers["mine"] != layerUser || layers["coder"] != layerDefault || layers["gemma-free"] != layerDefault {
		t.Errorf("layers = %v", layers)
	}
}

// setHome points HOME at home and clears XDG_CONFIG_HOME, so the user config is
// read from home/.config whatever the environment of the test run.
func setHome(t *testing.T, home string) {
	t.Helper()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
}

// writeTestFile writes a file, creating its directory.
func writeTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}
