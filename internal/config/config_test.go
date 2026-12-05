package config

import (
	"os"
	"path/filepath"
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

func TestDefaults(t *testing.T) {
	c, err := load()
	if err != nil {
		t.Fatal(err)
	}
	if c.DefaultModel != "glm-flash" {
		t.Errorf("default_model = %q", c.DefaultModel)
	}
	if got := c.Models["gemma-free"].ID; got != "google/gemma-4-31b-it:free" {
		t.Errorf("gemma-free id = %q", got)
	}
	if r := c.Providers["openrouter"].MaxRetries; r == nil || *r != 5 {
		t.Errorf("max_retries = %v", r)
	}
}

func TestLayers(t *testing.T) {
	dir := t.TempDir()
	user := write(t, dir, "user.toml", `
default_model = "gemma-free"
[providers.openrouter]
max_retries = 2
`)
	proj := write(t, dir, "proj.toml", `
[providers.openrouter]
max_retries = 9
[models.glm-flash]
provider = "openrouter"
id = "custom/id"
`)
	zero := write(t, dir, "zero.toml", "[providers.openrouter]\nmax_retries = 0\n")
	tests := []struct {
		name        string
		paths       []string
		wantDefault string
		wantRetries int
		wantGLMID   string
	}{
		{"defaults only", nil, "glm-flash", 5, "z-ai/glm-5.3-flash"},
		{"missing files skipped", []string{filepath.Join(dir, "nope.toml")}, "glm-flash", 5, "z-ai/glm-5.3-flash"},
		{"user overrides", []string{user}, "gemma-free", 2, "z-ai/glm-5.3-flash"},
		{"project overrides user", []string{user, proj}, "gemma-free", 9, "custom/id"},
		{"project zero disables user retries", []string{user, zero}, "gemma-free", 0, "z-ai/glm-5.3-flash"},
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
			_, err := load(p)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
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
			prov, ids, err := c.Chain(tt.in)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || prov != tt.wantProv || strings.Join(ids, ",") != tt.want {
				t.Fatalf("got %q %v %v, want %q %q", prov, ids, err, tt.wantProv, tt.want)
			}
		})
	}
}

func TestPermissionsLayers(t *testing.T) {
	dir := t.TempDir()
	user := write(t, dir, "user.toml", "[permissions]\nmode = \"acceptEdits\"\nallow = [\"Bash(git push *)\"]\n")
	proj := write(t, dir, "proj.toml", "[permissions]\nmode = \"plan\"\nallow = [\"Bash(go test *)\"]\ndeny = [\"Bash(git push *)\"]\nask = [\"Edit\"]\n")
	tests := []struct {
		name     string
		paths    []string
		wantMode string
		allow    int
		ask      int
		deny     int
	}{
		{"defaults", nil, "default", 0, 0, 0},
		{"user", []string{user}, "acceptEdits", 1, 0, 0},
		{"lists concatenate, last mode wins", []string{user, proj}, "plan", 2, 1, 1},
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
