//go:build unix

package watch

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/edunavata/torno/internal/session"
)

// sessionLine marshals one session JSONL line.
func sessionLine(t *testing.T, typ string, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal data: %v", err)
	}
	b, err := json.Marshal(session.Line{V: session.Version, Type: typ, Data: data})
	if err != nil {
		t.Fatalf("marshal line: %v", err)
	}
	return string(b)
}

// writeSessionFile writes a session file under root and returns its path.
func writeSessionFile(t *testing.T, root, project, id string, lines ...string) string {
	t.Helper()
	dir := session.Dir(root, project)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	path := filepath.Join(dir, id+".jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatalf("write session: %v", err)
	}
	return path
}

// setMtime sets a file's modification time.
func setMtime(t *testing.T, path string, mtime time.Time) {
	t.Helper()
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
}

func TestList(t *testing.T) {
	base := time.Date(2026, 1, 2, 15, 0, 0, 0, time.UTC)
	root := t.TempDir()

	done := writeSessionFile(t, root, "/home/u/proj", "11111111-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
		sessionLine(t, session.TypeMeta, session.Meta{Model: "m/done", CWD: "/home/u/proj", Torno: "v1"}),
		sessionLine(t, session.TypeMessage, map[string]any{"role": "user", "content": "hi"}),
		sessionLine(t, session.TypeUsage, session.Usage{Turn: 1, CostUSD: 0.0025}),
		sessionLine(t, session.TypeUsage, session.Usage{Turn: 2, CostUSD: 0.0005}),
		sessionLine(t, session.TypeEnd, session.End{Reason: "stop", Turns: 2, CostUSD: 0.003}),
	)
	setMtime(t, done, base.Add(-1*time.Hour))

	newer := writeSessionFile(t, root, "/home/u/other", "22222222-bbbb-4bbb-8bbb-bbbbbbbbbbbb",
		sessionLine(t, session.TypeMeta, session.Meta{Model: "m/new", CWD: "/home/u/other", Torno: "v1"}),
		sessionLine(t, session.TypeUsage, session.Usage{Turn: 1, CostUSD: 0.01}),
		sessionLine(t, session.TypeEnd, session.End{Reason: "max_turns", Turns: 1, CostUSD: 0.01}),
	)
	setMtime(t, newer, base.Add(-1*time.Minute))

	old := writeSessionFile(t, root, "/home/u/old", "33333333-cccc-4ccc-8ccc-cccccccccccc",
		sessionLine(t, session.TypeMeta, session.Meta{Model: "m/old", CWD: "/home/u/old", Torno: "v1"}),
		sessionLine(t, session.TypeEnd, session.End{Reason: "stop"}),
	)
	setMtime(t, old, base.Add(-30*time.Hour))

	active := writeSessionFile(t, root, "/home/u/proj", "44444444-dddd-4ddd-8ddd-dddddddddddd",
		sessionLine(t, session.TypeMeta, session.Meta{Model: "m/live", CWD: "/home/u/proj", Torno: "v1"}),
		sessionLine(t, session.TypeUsage, session.Usage{Turn: 1, CostUSD: 0.02}),
	)
	setMtime(t, active, base.Add(-2*time.Minute))
	f, err := os.OpenFile(active, os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("open active: %v", err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatalf("flock: %v", err)
	}

	opts := Options{
		Root: root,
		Home: "/home/u",
		Now:  func() time.Time { return base },
	}

	t.Run("default lists the last 24h newest first", func(t *testing.T) {
		var b strings.Builder
		if err := List(&b, opts); err != nil {
			t.Fatalf("List: %v", err)
		}
		got := strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
		want := []string{
			"done\t22222222\t1m\tm/new\t~/other\t1 turns\t$0.0100\tmax_turns",
			"ACTIVE\t44444444\t2m\tm/live\t~/proj\t1 turns\t$0.0200",
			"done\t11111111\t1h\tm/done\t~/proj\t2 turns\t$0.0030\tstop",
		}
		if len(got) != len(want) {
			t.Fatalf("got %d lines %q, want %d", len(got), got, len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("line %d:\n got %q\nwant %q", i, got[i], want[i])
			}
		}
	})

	t.Run("since narrows the window", func(t *testing.T) {
		o := opts
		o.Since = 5 * time.Minute
		var b strings.Builder
		if err := List(&b, o); err != nil {
			t.Fatalf("List: %v", err)
		}
		lines := strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
		if len(lines) != 2 {
			t.Fatalf("got %q, want 2 rows", lines)
		}
		for _, l := range lines {
			if !strings.Contains(l, "m/new") && !strings.Contains(l, "m/live") {
				t.Errorf("unexpected row %q", l)
			}
		}
	})

	t.Run("active shows only active sessions", func(t *testing.T) {
		o := opts
		o.Active = true
		var b strings.Builder
		if err := List(&b, o); err != nil {
			t.Fatalf("List: %v", err)
		}
		if got := b.String(); got != "ACTIVE\t44444444\t2m\tm/live\t~/proj\t1 turns\t$0.0200\n" {
			t.Errorf("got %q", got)
		}
	})

	t.Run("json prints one object per session", func(t *testing.T) {
		o := opts
		o.JSON = true
		var b strings.Builder
		if err := List(&b, o); err != nil {
			t.Fatalf("List: %v", err)
		}
		lines := strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
		if len(lines) != 3 {
			t.Fatalf("got %q", lines)
		}
		var first struct {
			ID        string    `json:"id"`
			Path      string    `json:"path"`
			Active    bool      `json:"active"`
			Model     string    `json:"model"`
			Cwd       string    `json:"cwd"`
			Turns     int       `json:"turns"`
			CostUSD   float64   `json:"cost_usd"`
			EndReason string    `json:"end_reason"`
			Modified  time.Time `json:"modified"`
		}
		if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		want := struct {
			ID        string
			Active    bool
			Model     string
			Turns     int
			CostUSD   float64
			EndReason string
		}{"22222222", false, "m/new", 1, 0.01, "max_turns"}
		if first.ID != want.ID || first.Active != want.Active || first.Model != want.Model ||
			first.Turns != want.Turns || first.CostUSD != want.CostUSD || first.EndReason != want.EndReason {
			t.Errorf("got %+v, want %+v", first, want)
		}
		if first.Path != newer || !first.Modified.Equal(base.Add(-1*time.Minute)) {
			t.Errorf("path/modified: got %q %v", first.Path, first.Modified)
		}
		// The active session carries active=true, the done one its end reason.
		var live, doneSession map[string]any
		json.Unmarshal([]byte(lines[1]), &live)
		json.Unmarshal([]byte(lines[2]), &doneSession)
		if live["id"] != "44444444" || live["active"] != true || live["end_reason"] != "" {
			t.Errorf("active object: %+v", live)
		}
		if doneSession["id"] != "11111111" || doneSession["end_reason"] != "stop" {
			t.Errorf("done object: %+v", doneSession)
		}
	})
}

func TestListMissingRoot(t *testing.T) {
	var b strings.Builder
	err := List(&b, Options{Root: filepath.Join(t.TempDir(), "nope")})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if b.Len() != 0 {
		t.Errorf("got %q, want nothing", b.String())
	}
}

func TestFindSession(t *testing.T) {
	root := t.TempDir()
	path := writeSessionFile(t, root, "/p", "abcdef12-1111-4111-8111-111111111111",
		sessionLine(t, session.TypeMeta, session.Meta{Model: "m"}))

	got, err := FindSession(root, "abcdef")
	if err != nil || got != path {
		t.Fatalf("FindSession prefix: %q, %v", got, err)
	}
	got, err = FindSession(root, path)
	if err != nil || got != path {
		t.Fatalf("FindSession path: %q, %v", got, err)
	}
	if _, err := FindSession(root, "zzz"); err == nil {
		t.Error("want error for no match")
	}
	if _, err := FindSession(root, filepath.Join(root, "missing.jsonl")); err == nil {
		t.Error("want error for a missing path")
	}
}

func TestShortenPath(t *testing.T) {
	cases := []struct {
		path, home, want string
	}{
		{"/home/u/code/torno-t196", "/home/u", "~/code/torno-t196"},
		{"/home/u", "/home/u", "~"},
		{"/other/x", "/home/u", "/other/x"},
		{"", "/home/u", ""},
	}
	for _, c := range cases {
		if got := shortenPath(c.path, c.home); got != c.want {
			t.Errorf("shortenPath(%q): got %q, want %q", c.path, got, c.want)
		}
	}
}

func TestAge(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{5 * time.Second, "5s"},
		{90 * time.Second, "1m"},
		{3 * time.Hour, "3h"},
		{50 * time.Hour, "2d"},
	}
	for _, c := range cases {
		if got := age(c.d); got != c.want {
			t.Errorf("age(%v): got %q, want %q", c.d, got, c.want)
		}
	}
}
