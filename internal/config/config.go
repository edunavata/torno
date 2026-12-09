// Package config loads layered TOML configuration: embedded defaults, user file,
// project file. Flags are applied by the caller on top of the result.
package config

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/edunavata/torno/internal/netproxy"
)

//go:embed config.example.toml
var defaults []byte

// Config is the merged configuration.
type Config struct {
	DefaultModel string `toml:"default_model"`
	MaxTurns     int    `toml:"max_turns"` // model calls per run, 1..500; the project layer can only lower it
	// MaxCost is the dollar budget of a run; 0 means unlimited. The user layer
	// sets it freely; the project layer can only lower it.
	MaxCost     float64             `toml:"max_cost"`
	Providers   map[string]Provider `toml:"providers"`
	Models      map[string]Model    `toml:"models"`
	Permissions Permissions         `toml:"permissions"`
	// Sandbox is "on" (default) or "off": whether bash runs in the OS sandbox.
	// SandboxNetwork gives the sandbox network access. User layer only.
	Sandbox        string `toml:"sandbox"`
	SandboxNetwork bool   `toml:"sandbox_network"`
	// NetworkAllow is the user layer's network_allow list, as written: the
	// destinations the sandbox may reach through torno's egress proxy. Empty or
	// absent means no network.
	NetworkAllow []string `toml:"network_allow"`
	// Network is the effective policy for the proxy (T180): the user list
	// narrowed by the project layer with Allow.And, never a union. Zero (allows
	// nothing) when no layer set network_allow.
	Network netproxy.Allow `toml:"-"`
	// NetworkEnabled reports whether network through the proxy is on: the user
	// list is non-empty and the project layer did not empty it with
	// network_allow = []. Whether a given destination passes is Network's job.
	NetworkEnabled bool `toml:"-"`
	// Compaction holds the automatic history compaction settings. User layer only.
	Compaction Compaction `toml:"compaction"`
	// DefaultModelFromProject records that the project layer set default_model.
	DefaultModelFromProject bool `toml:"-"`
}

// Compaction groups the settings of automatic history compaction.
type Compaction struct {
	// Threshold is the fraction of the model's context window at which the
	// history is summarized, or -1 to disable compaction. 0 is invalid: it
	// means no layer set the key.
	Threshold float64 `toml:"threshold"`
}

// Permissions are the raw permission settings; internal/permission interprets
// them. Rule lists of all layers are concatenated, so a deny in any layer wins.
type Permissions struct {
	Mode  string   `toml:"mode"`
	Allow []string `toml:"allow"`
	Ask   []string `toml:"ask"`
	Deny  []string `toml:"deny"`
}

// Provider is an OpenAI-compatible endpoint. The API key is read from the
// environment variable named by APIKeyEnv, never from the file.
type Provider struct {
	BaseURL    string `toml:"base_url"`
	APIKeyEnv  string `toml:"api_key_env"`
	MaxRetries *int   `toml:"max_retries"` // pointer: 0 (no retries) differs from unset
}

// Model is a named alias for a provider model id.
type Model struct {
	Provider string   `toml:"provider"`
	ID       string   `toml:"id"`
	Fallback []string `toml:"fallback"`
	// AllowPaidFallback lets a free model of this alias's chain fall back to a
	// cheap paid one. User layer only.
	AllowPaidFallback bool `toml:"allow_paid_fallback"`
	// ReasoningEffort is sent with every request to this model. Empty means the
	// provider default. User layer only: effort changes cost.
	ReasoningEffort string `toml:"reasoning_effort"`
}

// Chain returns the provider name and the model ids to try, in order: the model
// name (a config alias, or a raw "vendor/name" id on the default model's
// provider) followed by its fallbacks. A fallback must use the same provider.
// efforts holds each id's reasoning effort ("" for a raw id).
func (c *Config) Chain(name string) (provider string, ids, efforts []string, err error) {
	m, ok := c.Models[name]
	if !ok {
		if !strings.Contains(name, "/") {
			return "", nil, nil, fmt.Errorf("unknown model %q (use a config alias or a raw id like vendor/name)", name)
		}
		return c.Models[c.DefaultModel].Provider, []string{name}, []string{""}, nil
	}
	ids, efforts = []string{m.ID}, []string{m.ReasoningEffort}
	for _, f := range m.Fallback {
		fm := c.Models[f]
		if fm.Provider != m.Provider {
			return "", nil, nil, fmt.Errorf("model %q: fallback %q uses provider %q, not %q", name, f, fm.Provider, m.Provider)
		}
		ids, efforts = append(ids, fm.ID), append(efforts, fm.ReasoningEffort)
	}
	return m.Provider, ids, efforts, nil
}

// APIKey returns the key from the provider's environment variable.
func (p Provider) APIKey() (string, error) {
	if p.APIKeyEnv == "" {
		return "", errors.New("api_key_env is empty")
	}
	k := os.Getenv(p.APIKeyEnv)
	if k == "" {
		return "", fmt.Errorf("environment variable %s is not set", p.APIKeyEnv)
	}
	return k, nil
}

// Load merges defaults, the user config and the project file, which is
// .torno/config.toml in the project root of cwd (see projectRoot): a run from a
// subdirectory keeps the repository's rules. The project file is untrusted: see
// checkProject for what it may set.
func Load(cwd string) (*Config, error) {
	var paths []string
	if p := UserPath(); p != "" {
		paths = append(paths, p)
	}
	paths = append(paths, ProjectPath(cwd))
	return load(paths...)
}

// ProjectPath is the project config file of cwd: .torno/config.toml in its
// project root.
func ProjectPath(cwd string) string {
	return filepath.Join(projectRoot(cwd), ".torno", "config.toml")
}

// projectRoot is the nearest directory from cwd up that holds .git (a file in a
// worktree), or cwd when there is none. The search stops before $HOME: neither
// it nor anything above is a project root, so a stray ~/.git or ~/.torno does
// not apply to every directory below it.
func projectRoot(cwd string) string {
	var home os.FileInfo
	if h, err := os.UserHomeDir(); err == nil {
		home, _ = os.Stat(h)
	}
	for dir := cwd; ; {
		if fi, err := os.Stat(dir); err != nil || home != nil && os.SameFile(fi, home) {
			return cwd
		}
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return cwd
		}
		dir = parent
	}
}

// UserPath is the user config file: $XDG_CONFIG_HOME/torno/config.toml, or
// ~/.config/torno/config.toml when XDG_CONFIG_HOME is unset. It returns "" when
// neither is set.
func UserPath() string {
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "torno", "config.toml")
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".config", "torno", "config.toml")
	}
	return ""
}

// load applies defaults, then each existing file in order. Missing files are
// skipped. The last path is the project layer and is restricted.
func load(paths ...string) (*Config, error) {
	c := &Config{}
	if err := decode(defaults, c, "embedded defaults", false); err != nil {
		return nil, err
	}
	for i, p := range paths {
		data, err := os.ReadFile(p)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read config %s: %w", p, err)
		}
		if err := decode(data, c, p, i == len(paths)-1); err != nil {
			return nil, err
		}
	}
	if err := c.validate(); err != nil {
		return nil, err
	}
	return c, nil
}

// decode overlays data onto c. Unknown keys (typos, or an api_key) are errors.
// A project layer must also pass checkProject.
func decode(data []byte, c *Config, name string, project bool) error {
	var l Config
	md, err := toml.Decode(string(data), &l)
	if err != nil {
		return fmt.Errorf("parse config %s: %w", name, err)
	}
	if un := md.Undecoded(); len(un) > 0 {
		keys := make([]string, len(un))
		for i, k := range un {
			keys[i] = k.String()
		}
		return fmt.Errorf("config %s: unknown keys: %s", name, strings.Join(keys, ", "))
	}
	if project {
		if err := c.checkProject(l, md, name); err != nil {
			return err
		}
	}
	// compaction.threshold is checked per layer, not in validate: 0 is invalid,
	// and only the metadata tells it apart from a layer that omits the key.
	if md.IsDefined("compaction", "threshold") {
		if t := l.Compaction.Threshold; t != -1 && !(t > 0 && t < 1) {
			return fmt.Errorf("config %s: compaction.threshold %v must be -1 (disabled) or between 0 and 1", name, t)
		}
	}
	// max_turns is checked per layer too, so a layer cannot set an out-of-range
	// value that merge would drop anyway.
	if md.IsDefined("max_turns") {
		if n := l.MaxTurns; n < 1 || n > 500 {
			return fmt.Errorf("config %s: max_turns %d must be between 1 and 500", name, n)
		}
	}
	if l.MaxCost < 0 {
		return fmt.Errorf("config %s: max_cost %v must be >= 0", name, l.MaxCost)
	}
	// network_allow is parsed per layer, so a bad entry names its file. The
	// project layer may only narrow: the two lists are ANDed, never concatenated.
	if md.IsDefined("network_allow") {
		allow, err := parseAllow(l.NetworkAllow, name)
		if err != nil {
			return err
		}
		if project {
			// An empty project list turns the network off; with no user list it
			// changes nothing (the zero Allow allows nothing either way).
			c.Network = c.Network.And(allow)
			c.NetworkEnabled = len(c.NetworkAllow) > 0 && len(l.NetworkAllow) > 0
		} else {
			c.NetworkAllow = l.NetworkAllow
			c.Network = allow
			c.NetworkEnabled = len(l.NetworkAllow) > 0
		}
	}
	c.merge(l)
	// merge leaves max_cost alone. The user layer sets it as is; an untrusted
	// project layer applies only when it lowers the budget (or there is none).
	if !project {
		if md.IsDefined("max_cost") {
			c.MaxCost = l.MaxCost
		}
	} else if l.MaxCost > 0 && (c.MaxCost == 0 || l.MaxCost < c.MaxCost) {
		c.MaxCost = l.MaxCost
	}
	if project && l.DefaultModel != "" {
		c.DefaultModelFromProject = true
	}
	return nil
}

// parseAllow parses one layer's network_allow list. The error names the file and
// the offending entry (netproxy.ParseAllow's text).
func parseAllow(entries []string, name string) (netproxy.Allow, error) {
	a, err := netproxy.ParseAllow(entries)
	if err != nil {
		return netproxy.Allow{}, fmt.Errorf("config %s: %w", name, err)
	}
	return a, nil
}

// checkProject rejects what an untrusted project file must not set. c holds the
// layers below it. Allowed: permissions.deny, permissions.ask, permissions.mode
// "plan" or "ask", default_model, new model aliases on known providers, and
// lowering max_turns or max_cost.
func (c *Config) checkProject(l Config, md toml.MetaData, name string) error {
	var pk toml.Key // deepest providers key, to name the offending setting
	for _, k := range md.Keys() {
		if k[0] == "providers" && len(k) > len(pk) {
			pk = k
		}
	}
	if pk != nil {
		return fmt.Errorf("config %s: project config may not set %s", name, pk)
	}
	for _, k := range []string{"sandbox", "sandbox_network"} {
		if md.IsDefined(k) {
			return fmt.Errorf("config %s: project config may not set %s", name, k)
		}
	}
	if md.IsDefined("permissions", "allow") {
		return fmt.Errorf("config %s: project config may not set permissions.allow", name)
	}
	// max_turns may be lowered, never raised: c holds the layers below it.
	if md.IsDefined("max_turns") && l.MaxTurns > c.MaxTurns {
		return fmt.Errorf("config %s: project config may not raise max_turns above %d", name, c.MaxTurns)
	}
	if md.IsDefined("compaction", "threshold") {
		return fmt.Errorf("config %s: compaction.threshold: project config may not set it", name)
	}
	if m := l.Permissions.Mode; m != "" && m != "plan" && m != "ask" {
		return fmt.Errorf("config %s: permissions.mode %q not allowed in project config (only plan or ask)", name, m)
	}
	for _, n := range sortedKeys(l.Models) {
		if md.IsDefined("models", n, "allow_paid_fallback") {
			return fmt.Errorf("config %s: models.%s.allow_paid_fallback: project config may not set it", name, n)
		}
		if md.IsDefined("models", n, "reasoning_effort") {
			return fmt.Errorf("config %s: models.%s.reasoning_effort: project config may not set it", name, n)
		}
		if _, ok := c.Models[n]; ok {
			return fmt.Errorf("config %s: models.%s: project config may not redefine an existing alias", name, n)
		}
		if _, ok := c.Providers[l.Models[n].Provider]; !ok {
			return fmt.Errorf("config %s: models.%s: unknown provider %q (project config cannot define providers)", name, n, l.Models[n].Provider)
		}
	}
	return nil
}

// merge overlays l: set scalars win, providers merge per field, models replace
// whole, permission rule lists concatenate.
func (c *Config) merge(l Config) {
	if l.DefaultModel != "" {
		c.DefaultModel = l.DefaultModel
	}
	// 0 means no layer set it: the embedded default stands.
	if l.MaxTurns != 0 {
		c.MaxTurns = l.MaxTurns
	}
	if l.Permissions.Mode != "" {
		c.Permissions.Mode = l.Permissions.Mode
	}
	if l.Sandbox != "" {
		c.Sandbox = l.Sandbox
	}
	c.SandboxNetwork = c.SandboxNetwork || l.SandboxNetwork // only the user layer can set it
	// Only the user layer can set the threshold; 0 means no layer did.
	if l.Compaction.Threshold != 0 {
		c.Compaction.Threshold = l.Compaction.Threshold
	}
	c.Permissions.Allow = append(c.Permissions.Allow, l.Permissions.Allow...)
	c.Permissions.Ask = append(c.Permissions.Ask, l.Permissions.Ask...)
	c.Permissions.Deny = append(c.Permissions.Deny, l.Permissions.Deny...)
	for n, lp := range l.Providers {
		if c.Providers == nil {
			c.Providers = map[string]Provider{}
		}
		p := c.Providers[n]
		if lp.BaseURL != "" {
			p.BaseURL = lp.BaseURL
		}
		if lp.APIKeyEnv != "" {
			p.APIKeyEnv = lp.APIKeyEnv
		}
		if lp.MaxRetries != nil {
			p.MaxRetries = lp.MaxRetries
		}
		c.Providers[n] = p
	}
	for n, m := range l.Models {
		if c.Models == nil {
			c.Models = map[string]Model{}
		}
		c.Models[n] = m
	}
}

func (c *Config) validate() error {
	switch c.Sandbox {
	case "":
		c.Sandbox = "on"
	case "on", "off":
	default:
		return fmt.Errorf(`config: sandbox %q must be "on" or "off"`, c.Sandbox)
	}
	if _, ok := c.Models[c.DefaultModel]; !ok {
		return fmt.Errorf("config: default_model %q is not defined in [models]", c.DefaultModel)
	}
	// sandbox_network hands the sandbox the whole host network; network_allow
	// routes it through the proxy. Asking for both is ambiguous.
	if c.SandboxNetwork && len(c.NetworkAllow) > 0 {
		return errors.New("config: sandbox_network = true and network_allow cannot be combined: keep one (network_allow for the egress proxy, sandbox_network for the full host network)")
	}
	for _, name := range sortedKeys(c.Providers) {
		p := c.Providers[name]
		if p.BaseURL == "" || p.APIKeyEnv == "" {
			return fmt.Errorf("config: provider %q needs base_url and api_key_env", name)
		}
		if p.MaxRetries == nil {
			return fmt.Errorf("config: provider %q: max_retries is required (0 or more)", name)
		}
		if *p.MaxRetries < 0 {
			return fmt.Errorf("config: provider %q: max_retries must be >= 0", name)
		}
	}
	for _, name := range sortedKeys(c.Models) {
		m := c.Models[name]
		if _, ok := c.Providers[m.Provider]; !ok {
			return fmt.Errorf("config: model %q uses undefined provider %q", name, m.Provider)
		}
		if m.ID == "" {
			return fmt.Errorf("config: model %q has no id", name)
		}
		switch m.ReasoningEffort {
		case "", "none", "minimal", "low", "medium", "high", "xhigh", "max":
		default:
			return fmt.Errorf(`config: models.%s: reasoning_effort %q must be one of none, minimal, low, medium, high, xhigh, max`, name, m.ReasoningEffort)
		}
		for _, f := range m.Fallback {
			if _, ok := c.Models[f]; !ok {
				return fmt.Errorf("config: model %q: fallback %q is not defined", name, f)
			}
		}
	}
	return nil
}

func sortedKeys[V any](m map[string]V) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
