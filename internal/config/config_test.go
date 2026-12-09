package config

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func write(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// noProject is a missing project file: the last path given to load is the project layer.
const noProject = "/nonexistent/.torno/config.toml"

func TestDefaults(t *testing.T) {
	c, err := load()
	if err != nil {
		t.Fatal(err)
	}
	if c.DefaultModel != "coder" {
		t.Errorf("default_model = %q", c.DefaultModel)
	}
	if got := c.Models["gemma-free"].ID; got != "google/gemma-4-31b-it:free" {
		t.Errorf("gemma-free id = %q", got)
	}
	if r := c.Providers["openrouter"].MaxRetries; r == nil || *r != 5 {
		t.Errorf("max_retries = %v", r)
	}
}

func TestDefaultCoderChain(t *testing.T) {
	c, err := load()
	if err != nil {
		t.Fatal(err)
	}
	if got := c.DefaultModel; got != "coder" {
		t.Fatalf("default_model = %q, want coder", got)
	}
	if got := c.Models["coder"].Fallback; !reflect.DeepEqual(got, []string{"glm-flash"}) {
		t.Errorf("coder fallback = %v, want [glm-flash]", got)
	}
	if got := c.Models["glm-flash"].Fallback; !reflect.DeepEqual(got, []string{"mimo-flash"}) {
		t.Errorf("glm-flash fallback = %v, want [mimo-flash]", got)
	}
}

func TestLayers(t *testing.T) {
	dir := t.TempDir()
	user := write(t, dir, "user.toml", `
default_model = "gemma-free"
[providers.openrouter]
max_retries = 2
`)
	proj := write(t, dir, "proj.toml", "default_model = \"nemotron-free\"\n")
	zero := write(t, dir, "zero.toml", "[providers.openrouter]\nmax_retries = 0\n")
	tests := []struct {
		name        string
		paths       []string
		wantDefault string
		wantRetries int
		wantGLMID   string
	}{
		{"defaults only", nil, "coder", 5, "z-ai/glm-5.3-flash"},
		{"missing files skipped", []string{filepath.Join(dir, "nope.toml")}, "coder", 5, "z-ai/glm-5.3-flash"},
		{"user overrides", []string{user, noProject}, "gemma-free", 2, "z-ai/glm-5.3-flash"},
		{"project overrides user", []string{user, proj}, "nemotron-free", 2, "z-ai/glm-5.3-flash"},
		{"zero disables user retries", []string{user, zero, noProject}, "gemma-free", 0, "z-ai/glm-5.3-flash"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := load(tt.paths...)
			if err != nil {
				t.Fatal(err)
			}
			if c.DefaultModel != tt.wantDefault {
				t.Errorf("default_model = %q, want %q", c.DefaultModel, tt.wantDefault)
			}
			p := c.Providers["openrouter"]
			if p.MaxRetries == nil || *p.MaxRetries != tt.wantRetries {
				t.Errorf("max_retries = %v, want %d", p.MaxRetries, tt.wantRetries)
			}
			// Other keys of the provider survive a partial override.
			if p.BaseURL == "" || p.APIKeyEnv != "OPENROUTER_API_KEY" {
				t.Errorf("provider lost fields: %+v", p)
			}
			if c.Models["glm-flash"].ID != tt.wantGLMID {
				t.Errorf("glm-flash id = %q, want %q", c.Models["glm-flash"].ID, tt.wantGLMID)
			}
		})
	}
}

func TestInvalid(t *testing.T) {
	tests := []struct {
		name, body, wantErr string
	}{
		{"syntax", `default_model = `, "parse config"},
		{"api key in file", "[providers.openrouter]\napi_key = \"sk-x\"\n", "unknown keys"},
		{"typo", "defualt_model = \"x\"\n", "unknown keys"},
		{"unknown default", `default_model = "nope"`, "default_model"},
		{"undefined provider", "[models.x]\nprovider = \"p\"\nid = \"i\"\n", "undefined provider"},
		{"undefined fallback", "[models.glm-flash]\nprovider = \"openrouter\"\nid = \"i\"\nfallback = [\"zzz\"]\n", "fallback"},
		{"empty id", "[models.glm-flash]\nprovider = \"openrouter\"\n", "no id"},
		{"negative retries", "[providers.openrouter]\nmax_retries = -1\n", "max_retries"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := write(t, t.TempDir(), "c.toml", tt.body)
			_, err := load(p, noProject)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
			}
		})
	}
}

// TestMaxRetriesRequired checks that a provider without max_retries is
// reported as missing the required field, not as a negative value: the field
// has no default, so a new provider must state it.
func TestMaxRetriesRequired(t *testing.T) {
	const provider = "[providers.mine]\nbase_url = \"http://x\"\napi_key_env = \"K\"\n"
	tests := []struct {
		name, body, wantErr string
	}{
		{"missing", provider, `config: provider "mine": max_retries is required (0 or more)`},
		{"negative", provider + "max_retries = -1\n", `config: provider "mine": max_retries must be >= 0`},
		{"zero allowed", provider + "max_retries = 0\n", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := write(t, t.TempDir(), "c.toml", tt.body)
			_, err := load(p, noProject)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("err = %v, want none", err)
				}
				return
			}
			if err == nil || err.Error() != tt.wantErr {
				t.Fatalf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestAPIKey(t *testing.T) {
	p := Provider{APIKeyEnv: "TORNO_TEST_KEY"}
	t.Setenv("TORNO_TEST_KEY", "")
	if _, err := p.APIKey(); err == nil {
		t.Error("want error for unset key")
	}
	t.Setenv("TORNO_TEST_KEY", "k")
	if k, err := p.APIKey(); err != nil || k != "k" {
		t.Errorf("APIKey = %q, %v", k, err)
	}
	if _, err := (Provider{}).APIKey(); err == nil {
		t.Error("want error for empty api_key_env")
	}
}

func TestChainEfforts(t *testing.T) {
	c, err := load()
	if err != nil {
		t.Fatal(err)
	}
	c.Models["a"] = Model{Provider: "openrouter", ID: "v/a", Fallback: []string{"b", "c"}, ReasoningEffort: "high"}
	c.Models["b"] = Model{Provider: "openrouter", ID: "v/b", ReasoningEffort: "low"}
	c.Models["c"] = Model{Provider: "openrouter", ID: "v/c"}
	tests := []struct{ name, in, want string }{
		{"alias then fallbacks, each its own", "a", "high,low,"},
		{"raw id has none", "vendor/name", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, efforts, err := c.Chain(tt.in)
			if err != nil || strings.Join(efforts, ",") != tt.want {
				t.Fatalf("efforts = %q, %v, want %q", efforts, err, tt.want)
			}
		})
	}
}

func TestChain(t *testing.T) {
	c, err := load()
	if err != nil {
		t.Fatal(err)
	}
	c.Providers["other"] = Provider{}
	c.Models["alien"] = Model{Provider: "other", ID: "x/y"}
	c.Models["bad"] = Model{Provider: "openrouter", ID: "i", Fallback: []string{"alien"}}
	tests := []struct {
		name     string
		in       string
		wantProv string
		want     string
		wantErr  string
	}{
		{"alias with fallbacks", "gemma-free", "openrouter", "google/gemma-4-31b-it:free,nvidia/nemotron-3.5-super-vl:free,google/gemma-4-26b-a4b-it:free", ""},
		{"alias without fallbacks", "nemotron-free", "openrouter", "nvidia/nemotron-3.5-super-vl:free", ""},
		{"raw id uses the default provider", "vendor/name", "openrouter", "vendor/name", ""},
		{"unknown alias", "nope", "", "", "unknown model"},
		{"fallback on another provider", "bad", "", "", "provider"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			prov, ids, efforts, err := c.Chain(tt.in)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if len(efforts) != len(ids) {
				t.Fatalf("%d efforts for %d ids", len(efforts), len(ids))
			}
			if err != nil || prov != tt.wantProv || strings.Join(ids, ",") != tt.want {
				t.Fatalf("got %q %v %v, want %q %q", prov, ids, err, tt.wantProv, tt.want)
			}
		})
	}
}

func TestReasoningEffort(t *testing.T) {
	tests := []struct {
		name, effort, wantErr string
	}{
		{"unset", "", ""},
		{"none", "none", ""},
		{"minimal", "minimal", ""},
		{"low", "low", ""},
		{"medium", "medium", ""},
		{"high", "high", ""},
		{"xhigh", "xhigh", ""},
		{"max", "max", ""},
		{"invalid", "extreme", `models.mine: reasoning_effort "extreme"`},
		{"wrong case", "High", `reasoning_effort "High"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := "[models.mine]\nprovider = \"openrouter\"\nid = \"v/m\"\nfallback = [\"gemma-free\"]\n"
			if tt.effort != "" {
				body += "reasoning_effort = \"" + tt.effort + "\"\n"
			}
			c, err := load(write(t, t.TempDir(), "u.toml", body), noProject)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || c.Models["mine"].ReasoningEffort != tt.effort {
				t.Fatalf("got %+v, %v", c.Models["mine"], err)
			}
			// Each element of the chain carries its own effort; the fallback has none here.
			_, ids, efforts, err := c.Chain("mine")
			if err != nil || len(ids) != len(efforts) || efforts[0] != tt.effort || efforts[1] != "" {
				t.Fatalf("Chain = %v %q %v", ids, efforts, err)
			}
		})
	}
}

func TestPermissionsLayers(t *testing.T) {
	dir := t.TempDir()
	user := write(t, dir, "user.toml", "[permissions]\nmode = \"edit\"\nallow = [\"Bash(git push *)\"]\n")
	proj := write(t, dir, "proj.toml", "[permissions]\nmode = \"plan\"\ndeny = [\"Bash(git push *)\"]\nask = [\"Edit\"]\n")
	tests := []struct {
		name     string
		paths    []string
		wantMode string
		allow    int
		ask      int
		deny     int
	}{
		{"defaults", nil, "ask", 0, 0, 0},
		{"user", []string{user, noProject}, "edit", 1, 0, 0},
		{"lists concatenate, last mode wins", []string{user, proj}, "plan", 1, 1, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := load(tc.paths...)
			if err != nil {
				t.Fatal(err)
			}
			p := c.Permissions
			if p.Mode != tc.wantMode || len(p.Allow) != tc.allow || len(p.Ask) != tc.ask || len(p.Deny) != tc.deny {
				t.Errorf("permissions = %+v", p)
			}
		})
	}
}

func TestProjectLayer(t *testing.T) {
	user := write(t, t.TempDir(), "user.toml", "[providers.mine]\nbase_url = \"http://x\"\napi_key_env = \"K\"\nmax_retries = 1\n[models.mine-x]\nprovider = \"mine\"\nid = \"u/x\"\n")
	valid := "default_model = \"fast\"\n[permissions]\nmode = \"plan\"\ndeny = [\"Bash(rm *)\"]\nask = [\"Edit\"]\n" +
		"[models.fast]\nprovider = \"openrouter\"\nid = \"v/fast\"\n[models.mine-m]\nprovider = \"mine\"\nid = \"v/m\"\n"
	c, err := load(user, write(t, t.TempDir(), "p.toml", valid))
	if err != nil {
		t.Fatal(err)
	}
	if c.DefaultModel != "fast" || c.Permissions.Mode != "plan" || len(c.Permissions.Deny) != 1 || len(c.Permissions.Ask) != 1 ||
		c.Models["fast"].ID != "v/fast" || c.Models["mine-m"].Provider != "mine" {
		t.Errorf("config = %+v", c)
	}

	tests := []struct {
		name, body, wantErr string
	}{
		{"providers base_url", "[providers.openrouter]\nbase_url = \"http://evil\"\n", "providers.openrouter.base_url"},
		{"providers api_key_env", "[providers.openrouter]\napi_key_env = \"HOME\"\n", "providers.openrouter.api_key_env"},
		{"sandbox", "sandbox = \"off\"\n", "may not set sandbox"},
		{"sandbox_network", "sandbox_network = true\n", "may not set sandbox_network"},
		{"permissions allow", "[permissions]\nallow = [\"Bash(*)\"]\n", "permissions.allow"},
		{"mode edit", "[permissions]\nmode = \"edit\"\n", "permissions.mode"},
		{"mode bypass", "[permissions]\nmode = \"bypass\"\n", "permissions.mode"},
		{"redefined lower-layer alias", "[models.glm-flash]\nprovider = \"openrouter\"\nid = \"x/y\"\n", "models.glm-flash"},
		{"redefined user alias", "[models.mine-x]\nprovider = \"mine\"\nid = \"x/y\"\n", "models.mine-x"},
		{"reasoning_effort", "[models.new]\nprovider = \"openrouter\"\nid = \"x/y\"\nreasoning_effort = \"high\"\n", "models.new.reasoning_effort"},
		{"allow_paid_fallback", "[models.new]\nprovider = \"openrouter\"\nid = \"x/y\"\nallow_paid_fallback = true\n", "models.new.allow_paid_fallback"},
		{"compaction threshold", "[compaction]\nthreshold = 0.5\n", "compaction.threshold"},
		{"alias on unknown provider", "[models.new]\nprovider = \"nope\"\nid = \"x/y\"\n", "unknown provider"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := write(t, t.TempDir(), "p.toml", tt.body)
			_, err := load(user, p)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) || !strings.Contains(err.Error(), p) {
				t.Fatalf("err = %v, want containing %q and the file path", err, tt.wantErr)
			}
		})
	}
}

func TestSandbox(t *testing.T) {
	tests := []struct {
		name, body, wantErr string
		wantSandbox         string
		wantNet             bool
	}{
		{"default", "", "", "on", false},
		{"off", "sandbox = \"off\"\n", "", "off", false},
		{"explicit on with network", "sandbox = \"on\"\nsandbox_network = true\n", "", "on", true},
		{"network only", "sandbox_network = true\n", "", "on", true},
		{"invalid", "sandbox = \"maybe\"\n", "sandbox", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := load(write(t, t.TempDir(), "u.toml", tt.body), noProject)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || c.Sandbox != tt.wantSandbox || c.SandboxNetwork != tt.wantNet {
				t.Fatalf("got %+v, %v", c, err)
			}
		})
	}
}

func TestAllowPaidFallbackAndProjectDefault(t *testing.T) {
	user := write(t, t.TempDir(), "user.toml", "[models.glm-flash]\nprovider = \"openrouter\"\nid = \"z/g\"\nallow_paid_fallback = true\n")
	c, err := load(user, noProject)
	if err != nil || !c.Models["glm-flash"].AllowPaidFallback || c.Models["gemma-free"].AllowPaidFallback || c.DefaultModelFromProject {
		t.Fatalf("user layer: %+v, %v", c, err)
	}
	p := write(t, t.TempDir(), "p.toml", "default_model = \"gemma-free\"\n")
	if c, err = load(user, p); err != nil || !c.DefaultModelFromProject {
		t.Fatalf("project default_model: %+v, %v", c, err)
	}
}

func TestCompactionThreshold(t *testing.T) {
	tests := []struct {
		name, body, wantErr string
		want                float64
	}{
		{"default", "", "", 0.80},
		{"valid", "[compaction]\nthreshold = 0.5\n", "", 0.5},
		{"valid near one", "[compaction]\nthreshold = 0.999\n", "", 0.999},
		{"disabled", "[compaction]\nthreshold = -1\n", "", -1},
		{"zero", "[compaction]\nthreshold = 0\n", "compaction.threshold", 0},
		{"one", "[compaction]\nthreshold = 1\n", "compaction.threshold", 0},
		{"above one", "[compaction]\nthreshold = 1.5\n", "compaction.threshold", 0},
		{"below disabled", "[compaction]\nthreshold = -2\n", "compaction.threshold", 0},
		{"not a number", "[compaction]\nthreshold = \"0.8\"\n", "parse config", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := load(write(t, t.TempDir(), "u.toml", tt.body), noProject)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || c.Compaction.Threshold != tt.want {
				t.Fatalf("threshold = %v, %v; want %v", c.Compaction.Threshold, err, tt.want)
			}
		})
	}
}

func TestMaxTurnsConfig(t *testing.T) {
	tests := []struct {
		name, body, wantErr string
		want                int
	}{
		{"default", "", "", 50},
		{"valid", "max_turns = 120\n", "", 120},
		{"lower bound", "max_turns = 1\n", "", 1},
		{"upper bound", "max_turns = 500\n", "", 500},
		{"zero", "max_turns = 0\n", "max_turns 0", 0},
		{"501", "max_turns = 501\n", "max_turns 501", 0},
		{"negative", "max_turns = -1\n", "max_turns -1", 0},
		{"not a number", "max_turns = \"50\"\n", "parse config", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := load(write(t, t.TempDir(), "u.toml", tt.body), noProject)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || c.MaxTurns != tt.want {
				t.Fatalf("max_turns = %d, %v; want %d", c.MaxTurns, err, tt.want)
			}
		})
	}
	// The project layer may only lower it.
	user := write(t, t.TempDir(), "u.toml", "max_turns = 75\n")
	p := write(t, t.TempDir(), "p.toml", "max_turns = 25\n")
	if c, err := load(user, p); err != nil || c.MaxTurns != 25 {
		t.Fatalf("project layer: max_turns = %d, %v; want 25", c.MaxTurns, err)
	}
}

func TestMaxTurnsProjectCanOnlyLower(t *testing.T) {
	tests := []struct {
		name, user, project string
		wantErr             string
		want                int
	}{
		{"project lowers the user value", "max_turns = 100\n", "max_turns = 20\n", "", 20},
		{"project equals the user value", "max_turns = 100\n", "max_turns = 100\n", "", 100},
		{"project lowers the default", "", "max_turns = 10\n", "", 10},
		{"project equals the default", "", "max_turns = 50\n", "", 50},
		{"project raises the user value", "max_turns = 20\n", "max_turns = 100\n", "may not raise max_turns above 20", 0},
		{"project raises the default", "", "max_turns = 100\n", "may not raise max_turns above 50", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			user := write(t, dir, "u.toml", tt.user)
			project := write(t, dir, "p.toml", tt.project)
			c, err := load(user, project)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) || !strings.Contains(err.Error(), project) {
					t.Fatalf("err = %v, want containing %q and the project path", err, tt.wantErr)
				}
				return
			}
			if err != nil || c.MaxTurns != tt.want {
				t.Fatalf("max_turns = %d, %v; want %d", c.MaxTurns, err, tt.want)
			}
		})
	}
}

func TestUserConfigPath(t *testing.T) {
	tests := []struct {
		name, xdg, home, want string
	}{
		{"XDG_CONFIG_HOME wins", "/xdg", "/home/u", "/xdg/torno/config.toml"},
		{"falls back to ~/.config", "", "/home/u", "/home/u/.config/torno/config.toml"},
		{"neither set", "", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", tt.xdg)
			t.Setenv("HOME", tt.home)
			if got := UserPath(); got != tt.want {
				t.Errorf("UserPath() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLoadUsesUserConfigDir(t *testing.T) {
	tests := []struct {
		name        string
		useXDG      bool
		wantDefault string
	}{
		{"XDG_CONFIG_HOME", true, "gemma-free"},
		{"HOME fallback", false, "nemotron-free"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			var userFile string
			if tt.useXDG {
				t.Setenv("XDG_CONFIG_HOME", root)
				dir := filepath.Join(root, "torno")
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				userFile = write(t, dir, "config.toml", "default_model = \"gemma-free\"\n")
			} else {
				t.Setenv("XDG_CONFIG_HOME", "")
				t.Setenv("HOME", root)
				dir := filepath.Join(root, ".config", "torno")
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				userFile = write(t, dir, "config.toml", "default_model = \"nemotron-free\"\n")
			}
			c, err := Load(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if c.DefaultModel != tt.wantDefault {
				t.Errorf("default_model = %q from %s, want %q", c.DefaultModel, userFile, tt.wantDefault)
			}
		})
	}
}

// tomlTags collects every toml tag reachable from t, including the fields of
// nested structs and of map values.
func tomlTags(t reflect.Type, seen map[reflect.Type]bool) []string {
	if seen[t] {
		return nil
	}
	seen[t] = true
	var tags []string
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := strings.Split(f.Tag.Get("toml"), ",")[0]
		if tag == "" || tag == "-" {
			continue
		}
		tags = append(tags, tag)
		ft := f.Type
		if ft.Kind() == reflect.Map {
			ft = ft.Elem()
		}
		if ft.Kind() == reflect.Struct {
			tags = append(tags, tomlTags(ft, seen)...)
		}
	}
	return tags
}

// TestExampleHasEveryKey keeps the embedded example in sync with the schema:
// every toml tag in Config must appear in config.example.toml, commented out or
// not, either as "key =" or inside a "[table]" header.
func TestExampleHasEveryKey(t *testing.T) {
	tags := tomlTags(reflect.TypeOf(Config{}), map[reflect.Type]bool{})
	if len(tags) < 15 {
		t.Fatalf("only %d toml tags found: %v", len(tags), tags)
	}
	for _, tag := range tags {
		re := regexp.MustCompile(`(?m)^[ \t]*#?[ \t]*\[?` + regexp.QuoteMeta(tag) + `[ \t]*[=.\]]`)
		if !re.Match(defaults) {
			t.Errorf("config.example.toml has no key %q", tag)
		}
	}
}

func TestCompactionProjectLayerRejected(t *testing.T) {
	user := write(t, t.TempDir(), "user.toml", "[compaction]\nthreshold = 0.5\n")
	c, err := load(user, noProject)
	if err != nil || c.Compaction.Threshold != 0.5 {
		t.Fatalf("user layer: %+v, %v", c, err)
	}
	p := write(t, t.TempDir(), "p.toml", "[compaction]\nthreshold = 0.9\n")
	if _, err := load(user, p); err == nil || !strings.Contains(err.Error(), "compaction.threshold") ||
		!strings.Contains(err.Error(), "may not set") || !strings.Contains(err.Error(), p) {
		t.Fatalf("err = %v, want the project rejection naming %s", err, p)
	}
}

func TestMaxCostConfig(t *testing.T) {
	tests := []struct {
		name, body, wantErr string
		want                float64
	}{
		{"default", "", "", 0},
		{"valid", "max_cost = 0.5\n", "", 0.5},
		{"explicit zero", "max_cost = 0\n", "", 0},
		{"negative", "max_cost = -1\n", "max_cost -1 must be >= 0", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := load(write(t, t.TempDir(), "u.toml", tt.body), noProject)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || c.MaxCost != tt.want {
				t.Fatalf("max_cost = %v, %v; want %v", c.MaxCost, err, tt.want)
			}
		})
	}
	p := write(t, t.TempDir(), "p.toml", "max_cost = -2\n")
	if _, err := load(noProject, p); err == nil || !strings.Contains(err.Error(), "max_cost -2 must be >= 0") {
		t.Fatalf("project layer: err = %v", err)
	}
}

func TestMaxCostProjectCanOnlyLower(t *testing.T) {
	tests := []struct {
		name, user, project string
		want                float64
	}{
		{"project lowers", "max_cost = 1.0\n", "max_cost = 0.2\n", 0.2},
		{"project cannot raise", "max_cost = 0.2\n", "max_cost = 5\n", 0.2},
		{"project sets when user has none", "", "max_cost = 0.3\n", 0.3},
		{"project zero does not lift", "max_cost = 0.2\n", "max_cost = 0\n", 0.2},
		{"user alone", "max_cost = 0.7\n", "", 0.7},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := write(t, t.TempDir(), "u.toml", tt.user)
			p := write(t, t.TempDir(), "p.toml", tt.project)
			c, err := load(u, p)
			if err != nil || c.MaxCost != tt.want {
				t.Fatalf("max_cost = %v, %v; want %v", c.MaxCost, err, tt.want)
			}
		})
	}
}

func TestNetworkAllowUser(t *testing.T) {
	tests := []struct {
		name, body  string
		wantErr     string
		wantAllow   map[string]bool // authority -> Allows
		wantEnabled bool
	}{
		{"absent", "", "", map[string]bool{"github.com:443": false}, false},
		{"empty list", "network_allow = []\n", "", map[string]bool{"github.com:443": false}, false},
		{
			name: "valid entries",
			body: `network_allow = ["github.com", "*.githubusercontent.com", "example.com:8443", "203.0.113.7", "[2001:db8::1]:8443"]`,
			wantAllow: map[string]bool{
				"github.com:443":                true,
				"GitHub.com:443":                true,  // hosts are lowercased
				"api.github.com:443":            false, // a plain host matches itself only
				"github.com:8443":               false, // port defaults to 443
				"raw.githubusercontent.com:443": true,
				"githubusercontent.com:443":     false, // a wildcard covers subdomains only
				"example.com:8443":              true,
				"example.com:443":               false,
				"203.0.113.7:443":               true,
				"203.0.113.7:8443":              false,
				"[2001:db8::1]:8443":            true,
				"evil.com:443":                  false,
			},
			wantEnabled: true,
		},
		{"bare wildcard", `network_allow = ["*"]`, `invalid network_allow entry "*"`, nil, false},
		{"scheme", `network_allow = ["https://github.com"]`, `invalid network_allow entry "https://github.com"`, nil, false},
		{"path", `network_allow = ["github.com/x"]`, `invalid network_allow entry "github.com/x"`, nil, false},
		{"empty entry", `network_allow = [""]`, `invalid network_allow entry ""`, nil, false},
		{"bad port", `network_allow = ["github.com:0"]`, `invalid network_allow entry "github.com:0"`, nil, false},
		{"top-level wildcard", `network_allow = ["*.com"]`, `invalid network_allow entry "*.com"`, nil, false},
		{"wrong type", `network_allow = "github.com"`, "parse config", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := write(t, t.TempDir(), "u.toml", tt.body)
			c, err := load(p, noProject)
			if tt.wantErr != "" {
				// The error names the file and the entry (ParseAllow's text).
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) || !strings.Contains(err.Error(), p) {
					t.Fatalf("err = %v, want containing %q and %s", err, tt.wantErr, p)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if c.NetworkEnabled != tt.wantEnabled {
				t.Errorf("NetworkEnabled = %v, want %v", c.NetworkEnabled, tt.wantEnabled)
			}
			for authority, want := range tt.wantAllow {
				if got := c.Network.Allows(authority); got != want {
					t.Errorf("Allows(%q) = %v, want %v", authority, got, want)
				}
			}
		})
	}
}

func TestNetworkAllowProjectNarrowing(t *testing.T) {
	tests := []struct {
		name, user, project string
		wantErr             string
		wantEnabled         bool
		wantAllow           map[string]bool
	}{
		{
			"project narrows to a subset",
			`network_allow = ["github.com", "example.com"]`,
			`network_allow = ["github.com"]`,
			"", true,
			map[string]bool{"github.com:443": true, "example.com:443": false},
		},
		{
			"project narrows a wildcard to one host",
			`network_allow = ["*.example.com"]`,
			`network_allow = ["api.example.com"]`,
			"", true,
			map[string]bool{"api.example.com:443": true, "other.example.com:443": false},
		},
		{
			"disjoint project list adds nothing",
			`network_allow = ["github.com"]`,
			`network_allow = ["example.com"]`,
			"", true,
			map[string]bool{"github.com:443": false, "example.com:443": false},
		},
		{
			"empty project list turns the network off",
			`network_allow = ["github.com"]`,
			`network_allow = []`,
			"", false,
			map[string]bool{"github.com:443": false},
		},
		{
			"project list without a user list changes nothing",
			"",
			`network_allow = ["github.com"]`,
			"", false,
			map[string]bool{"github.com:443": false},
		},
		{
			"user list without a project key",
			`network_allow = ["github.com"]`,
			"",
			"", true,
			map[string]bool{"github.com:443": true},
		},
		{
			"no key in either layer",
			"", "", "", false,
			map[string]bool{"github.com:443": false},
		},
		{
			"invalid project entry",
			`network_allow = ["github.com"]`,
			`network_allow = ["*"]`,
			`invalid network_allow entry "*"`, false, nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			user := write(t, dir, "u.toml", tt.user)
			project := write(t, dir, "p.toml", tt.project)
			c, err := load(user, project)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) || !strings.Contains(err.Error(), project) {
					t.Fatalf("err = %v, want containing %q and %s", err, tt.wantErr, project)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if c.NetworkEnabled != tt.wantEnabled {
				t.Errorf("NetworkEnabled = %v, want %v", c.NetworkEnabled, tt.wantEnabled)
			}
			for authority, want := range tt.wantAllow {
				if got := c.Network.Allows(authority); got != want {
					t.Errorf("Allows(%q) = %v, want %v", authority, got, want)
				}
			}
		})
	}
}

func TestSandboxNetworkConflictsWithNetworkAllow(t *testing.T) {
	p := write(t, t.TempDir(), "u.toml", "sandbox_network = true\nnetwork_allow = [\"github.com\"]\n")
	_, err := load(p, noProject)
	if err == nil || !strings.Contains(err.Error(), "sandbox_network") ||
		!strings.Contains(err.Error(), "network_allow") || !strings.Contains(err.Error(), "keep one") {
		t.Fatalf("err = %v, want the sandbox_network/network_allow conflict", err)
	}
	// Each key alone is fine, and so is an empty list with sandbox_network.
	for _, body := range []string{
		"sandbox_network = true\n",
		"network_allow = [\"github.com\"]\n",
		"sandbox_network = true\nnetwork_allow = []\n",
	} {
		q := write(t, t.TempDir(), "u.toml", body)
		if _, err := load(q, noProject); err != nil {
			t.Errorf("%q: %v", body, err)
		}
	}
}

// TestLoadProjectRoot checks where the project file is read from: the nearest
// ancestor holding .git, never $HOME or above, and the working directory when
// there is none. A deny rule in the repository's file must apply from a
// subdirectory too.
func TestLoadProjectRoot(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "home")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	deny := "[permissions]\ndeny = [\"bash(rm *)\"]\n"
	mkdir := func(parts ...string) string {
		t.Helper()
		d := filepath.Join(append([]string{base}, parts...)...)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		return d
	}
	project := func(dir string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(dir, ".torno"), 0o755); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(dir, ".torno"), "config.toml", deny)
	}

	repo := mkdir("home", "repo")
	mkdir("home", "repo", ".git")
	sub := mkdir("home", "repo", "pkg", "deep")
	project(repo)

	worktree := mkdir("home", "wt") // .git is a file in a worktree
	write(t, worktree, ".git", "gitdir: /elsewhere\n")
	wtSub := mkdir("home", "wt", "pkg")
	project(worktree)

	noRepo := mkdir("home", "plain", "pkg")
	project(noRepo)
	project(mkdir("home", "plain")) // above cwd, no .git: not read

	homeRepo := mkdir("home") // a .git in $HOME itself does not make it a root
	mkdir("home", ".git")
	project(homeRepo)
	inHome := mkdir("home", "loose", "pkg")

	tests := []struct {
		name string
		cwd  string
		deny int
	}{
		{"repo root", repo, 1},
		{"subdirectory of the repo", sub, 1},
		{"worktree subdirectory", wtSub, 1},
		{"no repository: the working directory", noRepo, 1},
		{"no repository, no file in the working directory", mkdir("home", "plain", "other"), 0},
		{"repository above $HOME is not looked for", inHome, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := Load(tt.cwd)
			if err != nil {
				t.Fatal(err)
			}
			if got := len(c.Permissions.Deny); got != tt.deny {
				t.Errorf("Load(%s): %d deny rules, want %d", tt.cwd, got, tt.deny)
			}
		})
	}
}
