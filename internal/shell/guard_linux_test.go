//go:build linux

package shell

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/permission"
)

func denies(t *testing.T, root string, rules ...string) PathDenies {
	t.Helper()
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	d, err := permission.NewPathDenies(root, real, rules)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func guardRun(t *testing.T, root, command string, d PathDenies, readOnly bool) Result {
	t.Helper()
	res, err := Bwrap{Root: root, Denies: d, ReadOnlyRoot: readOnly}.Run(context.Background(), Cmd{Command: command, Dir: root})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A Read deny rule hides the path inside the sandbox: the file reads empty, a
// directory lists empty, and the host copy is never touched.
func TestGuardReadDenyHides(t *testing.T) {
	needBwrap(t)
	tests := []struct {
		name     string
		rules    []string
		files    map[string]string
		command  string
		out      string // the command's output, trimmed
		readOnly bool
	}{
		{"cat of a denied file", []string{"Read(.env)"}, map[string]string{".env": "SECRET=1\n", "ok.txt": "ok\n"},
			"cat .env 2>&1; cat ok.txt", "cat: .env: Permission denied\nok", false},
		{"denied file deep in the tree", []string{"Read(**/.env)"}, map[string]string{"a/b/.env": "SECRET=1\n"},
			"cat a/b/.env 2>&1; echo end", "cat: a/b/.env: Permission denied\nend", false},
		{"denied directory by a trailing wildcard", []string{"Read(secrets/**)"}, map[string]string{"secrets/k": "key\n", "secrets/d/j": "j\n"},
			"ls -A secrets | wc -l; cat secrets/k 2>&1; cat secrets/d/j 2>&1; echo end", "0\ncat: secrets/k: No such file or directory\ncat: secrets/d/j: No such file or directory\nend", false},
		{"a rule that is not a read rule hides nothing", []string{"Edit(.env)", "Bash(cat *)"}, map[string]string{".env": "SECRET=1\n"},
			"cat .env", "SECRET=1", false},
		{"read-only root: still hidden", []string{"Read(.env)"}, map[string]string{".env": "SECRET=1\n"},
			"cat .env 2>&1; echo end", "cat: .env: Permission denied\nend", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			for p, c := range tt.files {
				writeFile(t, filepath.Join(root, p), c)
			}
			res := guardRun(t, root, tt.command, denies(t, root, tt.rules...), tt.readOnly)
			if got := strings.TrimSpace(res.Output); got != tt.out {
				t.Errorf("output = %q, want %q", got, tt.out)
			}
			if len(res.Removed) != 0 {
				t.Errorf("Removed = %q, want none", res.Removed)
			}
			for p, c := range tt.files {
				if got := readFile(t, filepath.Join(root, p)); got != c {
					t.Errorf("%s changed on the host: %q", p, got)
				}
			}
		})
	}
}

// An Edit or Write deny rule makes what exists read-only, whatever way the
// command tries: a write, sed -i (a rename over it), rm, mv.
func TestGuardEditDenyKeepsExistingIntact(t *testing.T) {
	needBwrap(t)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "locked.txt"), "orig\n")
	writeFile(t, filepath.Join(root, "conf", "app.toml"), "orig\n")
	writeFile(t, filepath.Join(root, "generated", "old.go"), "orig\n")
	writeFile(t, filepath.Join(root, "free.txt"), "orig\n")
	if err := os.Symlink("locked.txt", filepath.Join(root, "link.txt")); err != nil {
		t.Fatal(err)
	}
	d := denies(t, root, "Edit(locked.txt)", "Write(**/app.toml)", "Edit(generated/**)", "Edit(link.txt)")
	for _, command := range []string{
		"sed -i s/orig/x/ locked.txt",
		"echo x > locked.txt",
		"rm -f locked.txt",
		"mv locked.txt gone.txt",
		"sed -i s/orig/x/ conf/app.toml",
		"echo x >> conf/app.toml",
		"echo x > generated/old.go",
		"rm -rf generated",
		"echo x > link.txt",
	} {
		res := guardRun(t, root, command, d, false)
		if res.ExitCode == 0 {
			t.Errorf("%q succeeded", command)
		}
		if len(res.Removed) != 0 {
			t.Errorf("%q: Removed = %q, want none", command, res.Removed)
		}
	}
	for _, p := range []string{"locked.txt", "conf/app.toml", "generated/old.go"} {
		if got := readFile(t, filepath.Join(root, p)); got != "orig\n" {
			t.Errorf("%s = %q, want it intact", p, got)
		}
	}
	// sed -i on a link replaces the link: it is put back, and the target is intact.
	res := guardRun(t, root, "sed -i s/orig/x/ link.txt", d, false)
	if len(res.Removed) != 1 || !strings.Contains(res.Removed[0], "link to locked.txt was restored") {
		t.Errorf("sed -i on a link: Removed = %q", res.Removed)
	}
	if target, err := os.Readlink(filepath.Join(root, "link.txt")); err != nil || target != "locked.txt" {
		t.Errorf("link.txt = %q, %v: want the link back", target, err)
	}
	// What no rule names stays writable.
	if res := guardRun(t, root, "echo y > free.txt", d, false); res.ExitCode != 0 || readFile(t, filepath.Join(root, "free.txt")) != "y\n" {
		t.Errorf("free.txt: %+v", res)
	}
}

// A new file an Edit or Write rule matches is removed after the call, with the
// error for the model; one made in a directory that was bound read-only never
// exists.
func TestGuardEditDenyNewFile(t *testing.T) {
	needBwrap(t)
	t.Run("directory absent: the file is made and removed", func(t *testing.T) {
		root := t.TempDir()
		res := guardRun(t, root, "mkdir -p generated/sub && echo x > generated/new.go && echo y > generated/sub/z.go && echo z > keep.txt", denies(t, root, "Edit(generated/**)"), false)
		if want := []string{"generated/new.go", "generated/sub"}; !slices.Equal(sorted(res.Removed), want) {
			t.Errorf("Removed = %q, want %q", res.Removed, want)
		}
		if exists(filepath.Join(root, "generated/new.go")) || exists(filepath.Join(root, "generated/sub")) {
			t.Error("a denied path was left on the host")
		}
		if readFile(t, filepath.Join(root, "keep.txt")) != "z\n" {
			t.Error("a file no rule names was touched")
		}
		if RemovedNote(res.Removed) == "" {
			t.Error("no note for the model")
		}
	})
	t.Run("directory present: the write fails", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, filepath.Join(root, "generated", "old.go"), "orig\n")
		res := guardRun(t, root, "echo x > generated/new.go", denies(t, root, "Edit(generated/**)"), false)
		if res.ExitCode == 0 || exists(filepath.Join(root, "generated/new.go")) {
			t.Errorf("exit %d, new.go present = %v", res.ExitCode, exists(filepath.Join(root, "generated/new.go")))
		}
	})
	t.Run("a file by suffix at any depth", func(t *testing.T) {
		root := t.TempDir()
		res := guardRun(t, root, "mkdir -p a/b && echo x > a/b/x.lock && echo x > y.lock && echo x > z.txt", denies(t, root, "Write(*.lock)"), false)
		if want := []string{"a/b/x.lock", "y.lock"}; !slices.Equal(sorted(res.Removed), want) {
			t.Errorf("Removed = %q, want %q", res.Removed, want)
		}
		if !exists(filepath.Join(root, "z.txt")) {
			t.Error("z.txt was removed")
		}
	})
	t.Run("the whole root under an Edit rule with no pattern", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, filepath.Join(root, "a.txt"), "orig\n")
		res := guardRun(t, root, "echo x > a.txt; echo x > b.txt", denies(t, root, "Edit"), false)
		if res.ExitCode != 0 && exists(filepath.Join(root, "b.txt")) || readFile(t, filepath.Join(root, "a.txt")) != "orig\n" {
			t.Errorf("res %+v", res)
		}
		if exists(filepath.Join(root, "b.txt")) {
			t.Error("b.txt was created in a read-only root")
		}
	})
}

func sorted(s []string) []string {
	s = slices.Clone(s)
	slices.Sort(s)
	return s
}

// A protected name is guarded at any depth: an existing one cannot be changed,
// moved over or deleted, and one the command creates is removed.
func TestGuardNestedProtected(t *testing.T) {
	needBwrap(t)
	t.Run("existing nested paths are read-only", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, filepath.Join(root, "sub", "CLAUDE.md"), "orig\n")
		writeFile(t, filepath.Join(root, "pkg", ".vscode", "tasks.json"), "orig\n")
		writeFile(t, filepath.Join(root, "a", ".github", "workflows", "ci.yml"), "orig\n")
		writeFile(t, filepath.Join(root, "sub", "other.md"), "orig\n")
		for _, command := range []string{
			"echo x > sub/CLAUDE.md", "echo x >> sub/CLAUDE.md", "sed -i s/orig/x/ sub/CLAUDE.md", "rm -f sub/CLAUDE.md",
			"mv sub/CLAUDE.md sub/old.md", "echo x > pkg/.vscode/tasks.json", "echo x > pkg/.vscode/new.json", "rm -rf pkg/.vscode",
			"echo x > a/.github/workflows/ci.yml", "echo x > a/.github/workflows/new.yml", "rm -rf a/.github/workflows",
		} {
			res := guardRun(t, root, command, nil, false)
			if res.ExitCode == 0 {
				t.Errorf("%q succeeded", command)
			}
			if len(res.Removed) != 0 {
				t.Errorf("%q: Removed = %q", command, res.Removed)
			}
		}
		for _, p := range []string{"sub/CLAUDE.md", "pkg/.vscode/tasks.json", "a/.github/workflows/ci.yml"} {
			if got := readFile(t, filepath.Join(root, p)); got != "orig\n" {
				t.Errorf("%s = %q, want it intact", p, got)
			}
		}
		for _, p := range []string{"pkg/.vscode/new.json", "a/.github/workflows/new.yml", "sub/old.md"} {
			if exists(filepath.Join(root, p)) {
				t.Errorf("%s was created", p)
			}
		}
		if res := guardRun(t, root, "echo x > sub/other.md", nil, false); res.ExitCode != 0 || readFile(t, filepath.Join(root, "sub/other.md")) != "x\n" {
			t.Errorf("an ordinary neighbour is not writable: %+v", res)
		}
	})
	t.Run("a nested protected name the command creates is removed", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, filepath.Join(root, "sub", "keep.md"), "keep\n")
		res := guardRun(t, root, "mkdir -p a/b sub/.githooks && echo x > a/b/CLAUDE.md && echo x > sub/.envrc && echo x > sub/.githooks/pre-push && mkdir -p a/.github/workflows && echo x > a/.github/workflows/x.yml && echo x > ok.md", nil, false)
		want := []string{"a/.github/workflows", "a/b/CLAUDE.md", "sub/.envrc", "sub/.githooks"}
		if !slices.Equal(sorted(res.Removed), want) {
			t.Errorf("Removed = %q, want %q", sorted(res.Removed), want)
		}
		for _, p := range want {
			if exists(filepath.Join(root, p)) {
				t.Errorf("%s was left on the host", p)
			}
		}
		for _, p := range []string{"sub/keep.md", "ok.md"} {
			if !exists(filepath.Join(root, p)) {
				t.Errorf("%s was removed", p)
			}
		}
	})
	t.Run("a nested protected path the command made through a symlink name is removed, its target stays", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, filepath.Join(root, "real.txt"), "real\n")
		res := guardRun(t, root, "mkdir sub && ln -s ../real.txt sub/CLAUDE.md", nil, false)
		if !slices.Equal(res.Removed, []string{"sub/CLAUDE.md"}) || exists(filepath.Join(root, "sub/CLAUDE.md")) {
			t.Errorf("Removed = %q", res.Removed)
		}
		if readFile(t, filepath.Join(root, "real.txt")) != "real\n" {
			t.Error("the link's target changed")
		}
	})
	t.Run("an existing protected path moved with its parent is reported, not removed", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, filepath.Join(root, "sub", "CLAUDE.md"), "orig\n")
		res := guardRun(t, root, "mv sub sub2", nil, false)
		if len(res.Removed) != 1 || !strings.HasPrefix(res.Removed[0], "sub2/CLAUDE.md (an existing protected path moved here from sub/CLAUDE.md") {
			t.Errorf("Removed = %q", res.Removed)
		}
		if readFile(t, filepath.Join(root, "sub2/CLAUDE.md")) != "orig\n" {
			t.Error("the moved file changed")
		}
	})
}

// The sweep after a call never follows a symlink: a link to a directory outside
// the root, or to another one inside it, is not entered, and a protected name
// that is itself a link is removed as a link.
func TestGuardSweepNeverFollowsSymlinks(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(outside, "CLAUDE.md"), "keep\n")
	writeFile(t, filepath.Join(outside, "x", ".envrc"), "keep\n")
	writeFile(t, filepath.Join(root, "real", "CLAUDE.md"), "keep\n")
	d := denies(t, root, "Edit(*.lock)")
	g, err := scanGuard(context.Background(), root, d, false)
	if err != nil {
		t.Fatal(err)
	}
	// The command: a link to the outside, a link to a directory with a protected
	// name in the root, a protected name that is a link out, a deny match that is one.
	for name, target := range map[string]string{"out": outside, "in": filepath.Join(root, "real"), "w/CLAUDE.md": filepath.Join(outside, "x"), "w/a.lock": outside} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	got := sorted(g.sweep(root, false))
	if want := []string{"w/CLAUDE.md", "w/a.lock"}; !slices.Equal(got, want) {
		t.Errorf("removed = %q, want %q", got, want)
	}
	for _, p := range []string{filepath.Join(outside, "CLAUDE.md"), filepath.Join(outside, "x", ".envrc"), filepath.Join(root, "real", "CLAUDE.md")} {
		if readFile(t, p) != "keep\n" {
			t.Errorf("%s was touched", p)
		}
	}
	for _, p := range []string{"out", "in"} {
		if !exists(filepath.Join(root, p)) {
			t.Errorf("the link %s was removed", p)
		}
	}
}

// A parent swapped for a symlink between the scan and the removal does not take
// the removal out of the root.
func TestGuardRemoveNeverLeavesTheRoot(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(outside, "CLAUDE.md"), "keep\n")
	if err := os.Symlink(outside, filepath.Join(root, "sub")); err != nil {
		t.Fatal(err)
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := removeAt(r, "sub/CLAUDE.md"); err == nil {
		t.Error("removeAt went through a symlinked parent")
	}
	if readFile(t, filepath.Join(outside, "CLAUDE.md")) != "keep\n" {
		t.Error("a file outside the root was removed")
	}
}

// Above the bound a call fails before it runs, with a message that says why.
func TestGuardTooManyMounts(t *testing.T) {
	root := t.TempDir()
	for i := range maxGuardMounts + 1 {
		writeFile(t, filepath.Join(root, fmt.Sprintf("d%d", i), "CLAUDE.md"), "x\n")
	}
	_, err := scanGuard(context.Background(), root, nil, false)
	if err == nil || !strings.Contains(err.Error(), "over the limit") {
		t.Fatalf("err = %v, want the mount limit", err)
	}
	// With a read-only root and no Read rule nothing is scanned at all.
	if g, err := scanGuard(context.Background(), root, nil, true); err != nil || len(g.args) != 0 {
		t.Errorf("read-only root: %v, %v", g, err)
	}
}

// A directory a rule covers whole is one mount, however many files it holds.
func TestGuardWholeDirectoryIsOneMount(t *testing.T) {
	root := t.TempDir()
	for i := range 3 * maxGuardMounts {
		writeFile(t, filepath.Join(root, "gen", fmt.Sprintf("f%d.go", i)), "x\n")
	}
	g, err := scanGuard(context.Background(), root, denies(t, root, "Edit(gen/**)", "Read(gen/**)"), false)
	if err != nil {
		t.Fatal(err)
	}
	gen := filepath.Join(root, "gen")
	if want := []string{"--tmpfs", gen, "--remount-ro", gen}; !slices.Equal(g.args, want) { // hidden wins over read-only
		t.Errorf("args = %q, want %q", g.args, want)
	}
	g, err = scanGuard(context.Background(), root, denies(t, root, "Edit(gen/**)"), false)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"--ro-bind", gen, gen}; !slices.Equal(g.args, want) {
		t.Errorf("args = %q, want %q", g.args, want)
	}
}

// BenchmarkGuardScan measures the scan and the sweep of a tree of 50000 files
// with one protected path, one Read rule and one Edit rule.
func BenchmarkGuardScan(b *testing.B) {
	root := b.TempDir()
	for i := range 50 {
		for j := range 50 {
			dir := filepath.Join(root, fmt.Sprintf("d%d", i), fmt.Sprintf("s%d", j))
			if err := os.MkdirAll(dir, 0o755); err != nil {
				b.Fatal(err)
			}
			for k := range 20 {
				if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%d.go", k)), nil, 0o644); err != nil {
					b.Fatal(err)
				}
			}
		}
	}
	real, _ := filepath.EvalSymlinks(root)
	d, err := permission.NewPathDenies(root, real, []string{"Read(**/.env)", "Edit(generated/**)", "Write(*.lock)"})
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for range b.N {
		g, err := scanGuard(context.Background(), real, d, false)
		if err != nil {
			b.Fatal(err)
		}
		g.sweep(real, false)
	}
}
