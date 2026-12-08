//go:build linux

package shell

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edunavata/torno/internal/netproxy"
)

func TestBwrapArgsModCache(t *testing.T) {
	home := t.TempDir()
	root := t.TempDir()
	mod := filepath.Join(home, ".cache", "torno", "gomod")
	user := filepath.Join(home, "go", "pkg", "mod")
	if err := os.MkdirAll(mod, 0o700); err != nil {
		t.Fatal(err)
	}
	bind := []string{"--bind", mod, mod}
	has := func(args []string) bool {
		for i := 0; i+2 < len(args); i++ {
			if slices.Equal(args[i:i+3], bind) {
				return true
			}
		}
		return false
	}

	args, err := bwrapArgs(home, root, "", nil, false, "", mod, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if !has(args) {
		t.Fatalf("no bind of the module cache in %v", args)
	}
	// The bind must precede the remount: bwrap creates its mount point inside the home tmpfs.
	if bi, ri := slices.Index(args, mod), slices.Index(args, "--remount-ro"); ri < bi {
		t.Fatalf("module cache bound after --remount-ro: %v", args)
	}
	for _, a := range args {
		if a == user || strings.HasPrefix(a, user+"/") {
			t.Fatalf("the user module cache is in the arguments: %v", args)
		}
	}
	if args, _ = bwrapArgs(home, root, "", nil, false, "", "", "", false); has(args) {
		t.Fatalf("module cache bound without being asked: %v", args)
	}
}

func TestHostModCache(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	want := filepath.Join(cache, "torno", "gomod")
	if got := hostModCache(); got != want {
		t.Fatalf("hostModCache() = %q, want %q", got, want)
	}
	if fi, err := os.Stat(want); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("directory %v, %v: want mode 0700", fi, err)
	}
}

func TestBwrapModCache(t *testing.T) {
	needProxyMode(t)
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	userMod := filepath.Join(home, "go", "pkg", "mod") // the user's own
	t.Setenv("GOMODCACHE", userMod)
	if err := os.MkdirAll(userMod, 0o755); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	want := filepath.Join(home, ".cache", "torno", "gomod")

	a, err := netproxy.ParseAllow([]string{"proxy.golang.org"})
	if err != nil {
		t.Fatal(err)
	}
	run := func(b Bwrap, command string) Result {
		t.Helper()
		res, err := b.Run(context.Background(), Cmd{Command: command, Dir: root, Timeout: 30 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	// Without the proxy the cache is neither created nor exported.
	if res := run(Bwrap{Root: root, ReadDirs: []string{userMod}}, `echo "[$GOMODCACHE]"`); strings.Contains(res.Output, "torno") {
		t.Fatalf("GOMODCACHE set without the proxy: %q", res.Output)
	}
	if _, err := os.Stat(want); err == nil {
		t.Fatal("module cache created without the proxy")
	}

	px := Bwrap{Root: root, Egress: &a, ReadDirs: []string{userMod}}
	if res := run(px, `echo "$GOMODCACHE"`); strings.TrimSpace(res.Output) != want {
		t.Fatalf("GOMODCACHE %q, want %q", res.Output, want)
	}
	if res := run(px, `echo mod > "$GOMODCACHE/probe"`); res.ExitCode != 0 {
		t.Fatalf("write module cache: %+v", res)
	}
	if got, err := os.ReadFile(filepath.Join(want, "probe")); err != nil || string(got) != "mod\n" {
		t.Fatalf("host file %q, %v", got, err)
	}
	if res := run(px, `echo x > `+userMod+`/probe`); res.ExitCode == 0 {
		t.Fatalf("the user module cache is writable: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(userMod, "probe")); err == nil {
		t.Fatal("sandbox wrote the user module cache")
	}
}
