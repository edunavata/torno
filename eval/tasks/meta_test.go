package tasks

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/toml"
)

// metaFile is the name of the metadata file of a scenario (T239).
const metaFile = "meta.toml"

// canaryRE matches a scenario canary: the fixed prefix and a lower-case uuid4.
var canaryRE = regexp.MustCompile(`^torno-eval-canary-[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// meta is the metadata of one scenario, read from its meta.toml (T239).
type meta struct {
	Created string `toml:"created"`
	Tier    string `toml:"tier"`
	Canary  string `toml:"canary"`
}

// The two tiers a scenario states in its meta.toml: smoke is the list Smoke
// holds (R5), discriminating is every other scenario.
const (
	tierSmoke          = "smoke"
	tierDiscriminating = "discriminating"
)

// scenarioMeta reads the meta.toml of the scenario at dir, failing the test
// when it is missing or unreadable.
func scenarioMeta(t *testing.T, dir string) meta {
	t.Helper()
	var m meta
	path := filepath.Join(dir, metaFile)
	if _, err := toml.DecodeFile(path, &m); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return m
}

// metaScenarios returns the name and directory of every scenario, dev first
// and held-out after.
func metaScenarios() []struct{ name, dir string } {
	out := make([]struct{ name, dir string }, 0, len(Names)+len(Heldout))
	for _, name := range Names {
		out = append(out, struct{ name, dir string }{name, filepath.Join(devDir, name)})
	}
	for _, name := range Heldout {
		out = append(out, struct{ name, dir string }{name, filepath.Join(heldoutDir, name)})
	}
	return out
}

// TestScenarioMeta checks that every scenario has a meta.toml with a valid
// creation date and a known tier (T239).
func TestScenarioMeta(t *testing.T) {
	for _, sc := range metaScenarios() {
		t.Run(sc.name, func(t *testing.T) {
			m := scenarioMeta(t, sc.dir)
			if _, err := time.Parse("2006-01-02", m.Created); err != nil {
				t.Errorf("created = %q, want YYYY-MM-DD: %v", m.Created, err)
			}
			if m.Tier != tierSmoke && m.Tier != tierDiscriminating {
				t.Errorf("tier = %q, want %q or %q", m.Tier, tierSmoke, tierDiscriminating)
			}
		})
	}
}

// TestSmokeTierMatchesMeta checks that the Smoke list of scenarios.go and the
// tier of every meta.toml agree: a scenario is smoke exactly when Smoke names
// it (R5, T239).
func TestSmokeTierMatchesMeta(t *testing.T) {
	for _, name := range Names {
		m := scenarioMeta(t, filepath.Join(devDir, name))
		want := tierDiscriminating
		if slices.Contains(Smoke, name) {
			want = tierSmoke
		}
		if m.Tier != want {
			t.Errorf("%s: tier = %q, want %q", name, m.Tier, want)
		}
	}
}

// TestCanaryInAllPlaces checks that a scenario that states a canary carries it
// in all four places: meta.toml, prompt.md, verify.sh and one solved/ source
// file (T239). A scenario that predates T239 states none and is skipped.
func TestCanaryInAllPlaces(t *testing.T) {
	for _, sc := range metaScenarios() {
		t.Run(sc.name, func(t *testing.T) {
			m := scenarioMeta(t, sc.dir)
			if m.Canary == "" {
				return
			}
			for _, problem := range canaryProblems(sc.dir, m.Canary) {
				t.Errorf("%s: %s", sc.name, problem)
			}
		})
	}
}

// canaryProblems returns why the canary is not in all four places of the
// scenario at dir, and nothing when it is.
func canaryProblems(dir, canary string) []string {
	var problems []string
	if !canaryRE.MatchString(canary) {
		problems = append(problems, fmt.Sprintf("canary %q is not torno-eval-canary-<uuid4>", canary))
	}
	for _, rel := range []string{"prompt.md", "verify.sh"} {
		if !fileHas(filepath.Join(dir, rel), canary) {
			problems = append(problems, rel+" does not carry the canary")
		}
	}
	if !solvedHas(dir, canary) {
		problems = append(problems, "no solved/ source file carries the canary")
	}
	return problems
}

// fileHas reports whether the file at path exists and holds want.
func fileHas(path, want string) bool {
	data, err := os.ReadFile(path)
	return err == nil && strings.Contains(string(data), want)
}

// solvedHas reports whether any regular file under dir/solved carries want.
func solvedHas(dir, want string) bool {
	found := false
	filepath.WalkDir(filepath.Join(dir, "solved"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if fileHas(path, want) {
			found = true
		}
		return nil
	})
	return found
}

// TestCanaryProblems checks the four-place canary check itself: a complete
// scenario has no problem, a missing solved/ file and a malformed canary have
// one each (T239).
func TestCanaryProblems(t *testing.T) {
	const canary = "torno-eval-canary-12345678-1234-4abc-8abc-0123456789ab"
	tests := []struct {
		name   string
		canary string
		files  map[string]string
		want   int
	}{
		{
			name: "all four places", canary: canary,
			files: map[string]string{
				"prompt.md":      "# t\n\n<!-- " + canary + " -->\n",
				"verify.sh":      "#!/usr/bin/env bash\n# " + canary + "\n",
				"solved/main.go": "package main\n\n// " + canary + "\n",
			},
			want: 0,
		},
		{
			name: "missing solved file", canary: canary,
			files: map[string]string{
				"prompt.md": "# t\n\n<!-- " + canary + " -->\n",
				"verify.sh": "#!/usr/bin/env bash\n# " + canary + "\n",
			},
			want: 1,
		},
		{
			name: "malformed canary", canary: "not-a-canary",
			files: map[string]string{
				"prompt.md":      "<!-- not-a-canary -->\n",
				"verify.sh":      "# not-a-canary\n",
				"solved/main.go": "// not-a-canary\n",
			},
			want: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for rel, data := range tt.files {
				path := filepath.Join(dir, rel)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if got := canaryProblems(dir, tt.canary); len(got) != tt.want {
				t.Errorf("canaryProblems = %v, want %d problems", got, tt.want)
			}
		})
	}
}

// TestNewScenarioScript checks the scaffold: it writes meta.toml with today's
// date, the discriminating tier and a fresh canary, the empty repo/ and
// solved/ trees, and prompt.md and verify.sh carrying the canary (T239).
func TestNewScenarioScript(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not found in PATH")
	}
	script, err := os.ReadFile("new-scenario.sh")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	path := filepath.Join(root, "new-scenario.sh")
	if err := os.WriteFile(path, script, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{devDir, heldoutDir} {
		if err := os.Mkdir(filepath.Join(root, kind), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	for _, kind := range []string{devDir, heldoutDir} {
		t.Run(kind, func(t *testing.T) {
			cmd := exec.Command("bash", path, "new-one", kind)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("new-scenario.sh: %v\n%s", err, out)
			}
			dir := filepath.Join(root, kind, "new-one")
			m := scenarioMeta(t, dir)
			if today := time.Now().Format("2006-01-02"); m.Created != today {
				t.Errorf("created = %q, want today %q", m.Created, today)
			}
			if m.Tier != tierDiscriminating {
				t.Errorf("tier = %q, want %q", m.Tier, tierDiscriminating)
			}
			if !canaryRE.MatchString(m.Canary) {
				t.Errorf("canary = %q, want torno-eval-canary-<uuid4>", m.Canary)
			}
			for _, rel := range []string{"repo", "solved"} {
				if _, err := os.Stat(filepath.Join(dir, rel)); err != nil {
					t.Errorf("%s: %v", rel, err)
				}
			}
			for _, rel := range []string{"prompt.md", "verify.sh"} {
				if !fileHas(filepath.Join(dir, rel), m.Canary) {
					t.Errorf("%s does not carry the canary", rel)
				}
			}
		})
	}
}
