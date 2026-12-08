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

	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/session"
)

// sessionLine marshals one session JSONL line.
func sessionLine(t *testing.T, typ string, v any) string {
	t.Helper()
	return sessionLineAt(t, time.Time{}, typ, v)
}

// sessionLineAt marshals one session JSONL line stamped at at.
func sessionLineAt(t *testing.T, at time.Time, typ string, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal data: %v", err)
	}
	b, err := json.Marshal(session.Line{V: session.Version, Type: typ, Time: at, Data: data})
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

// writeRun writes one one-turn run in cwd that started at at and ended with
// reason, and returns its path.
func writeRun(t *testing.T, root, cwd, id string, at time.Time, reason string) string {
	t.Helper()
	path := writeSessionFile(t, root, cwd, id,
		sessionLineAt(t, at, session.TypeMeta, session.Meta{Model: "m/x", CWD: cwd, Torno: "v1"}),
		sessionLineAt(t, at, session.TypeUsage, session.Usage{Turn: 1, CostUSD: 0.01}),
		sessionLineAt(t, at, session.TypeEnd, session.End{Reason: reason, Turns: 1, CostUSD: 0.01}),
	)
	setMtime(t, path, at)
	return path
}

// lockSession takes the exclusive lock a running writer holds.
func lockSession(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("open active: %v", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatalf("flock: %v", err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

// listing returns the lines of the human listing.
func listing(t *testing.T, opt Options) []string {
	t.Helper()
	var b strings.Builder
	if err := List(&b, opt); err != nil {
		t.Fatalf("List: %v", err)
	}
	return strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
}

func compareLines(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d lines %q, want %d %q", len(got), got, len(want), want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d:\n got %q\nwant %q", i, got[i], want[i])
		}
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
	lockSession(t, active)

	opts := Options{
		Root: root,
		Home: "/home/u",
		Now:  func() time.Time { return base },
	}

	t.Run("default lists the last 24h, active first, newest then", func(t *testing.T) {
		compareLines(t, listing(t, opts), []string{
			"STATE  ID       AGE MODEL TITLE TURNS COST    END",
			"ACTIVE 44444444 2m  live        1     $0.0200 ",
			"done   22222222 1m  new         1     $0.0100 max_turns",
			"done   11111111 1h  done  hi    2     $0.0030 stop",
			"3 sessions, 1 active, $0.0330",
		})
	})

	t.Run("since narrows the window", func(t *testing.T) {
		o := opts
		o.Since = 5 * time.Minute
		compareLines(t, listing(t, o), []string{
			"STATE  ID       AGE MODEL TITLE TURNS COST    END",
			"ACTIVE 44444444 2m  live        1     $0.0200 ",
			"done   22222222 1m  new         1     $0.0100 max_turns",
			"2 sessions, 1 active, $0.0300",
		})
	})

	t.Run("active shows only active sessions", func(t *testing.T) {
		o := opts
		o.Active = true
		compareLines(t, listing(t, o), []string{
			"STATE  ID       AGE MODEL TITLE TURNS COST    END",
			"ACTIVE 44444444 2m  live        1     $0.0200 ",
			"1 session, 1 active, $0.0200",
		})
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
			Title     string    `json:"title"`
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
			Title     string
			Turns     int
			CostUSD   float64
			EndReason string
		}{"22222222", false, "m/new", "", 1, 0.01, "max_turns"}
		if first.ID != want.ID || first.Active != want.Active || first.Model != want.Model ||
			first.Title != want.Title || first.Turns != want.Turns ||
			first.CostUSD != want.CostUSD || first.EndReason != want.EndReason {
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
		if doneSession["title"] != "hi" {
			t.Errorf("done title: %+v", doneSession["title"])
		}
	})
}

func TestListHeaderAndAlignment(t *testing.T) {
	base := time.Date(2026, 1, 2, 15, 0, 0, 0, time.UTC)

	t.Run("columns are as wide as their widest cell", func(t *testing.T) {
		root := t.TempDir()
		writeRun(t, root, "/home/u/a", "11111111-aaaa-4aaa-8aaa-aaaaaaaaaaaa", base.Add(-1*time.Minute), "stop")
		compareLines(t, listing(t, Options{Root: root, Home: "/home/u", Now: func() time.Time { return base }}), []string{
			"STATE ID       AGE MODEL TITLE TURNS COST    END",
			"done  11111111 1m  x           1     $0.0100 stop",
			"1 session, 0 active, $0.0100",
		})
	})

	t.Run("titles widen every row", func(t *testing.T) {
		root := t.TempDir()
		path := writeSessionFile(t, root, "/home/u/a", "11111111-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
			sessionLine(t, session.TypeMeta, session.Meta{Model: "p/deepseek-v4.1-flash", CWD: "/home/u/a", Torno: "v1"}),
			sessionLine(t, session.TypeMessage, llm.Message{Role: llm.RoleUser, Content: "a longer title"}),
		)
		setMtime(t, path, base.Add(-1*time.Minute))
		compareLines(t, listing(t, Options{Root: root, Home: "/home/u", Now: func() time.Time { return base }}), []string{
			"STATE ID       AGE MODEL               TITLE          TURNS COST    END",
			"done  11111111 1m  deepseek-v4.1-flash a longer title 0     $0.0000 ",
			"1 session, 0 active, $0.0000",
		})
	})
}

func TestListGrouping(t *testing.T) {
	base := time.Date(2026, 1, 2, 15, 0, 0, 0, time.UTC)
	now := func() time.Time { return base }

	t.Run("eval runs within two minutes form one batch", func(t *testing.T) {
		root := t.TempDir()
		writeRun(t, root, "/tmp/torno-eval-1", "11111111-aaaa-4aaa-8aaa-aaaaaaaaaaaa", base.Add(-10*time.Minute), "stop")
		writeRun(t, root, "/tmp/torno-eval-2", "22222222-aaaa-4aaa-8aaa-aaaaaaaaaaaa", base.Add(-9*time.Minute), "stop")
		compareLines(t, listing(t, Options{Root: root, Home: "/home/u", Now: now}), []string{
			"STATE ID       AGE MODEL TITLE TURNS COST    END",
			"eval batch, 2 runs, 2 stop, $0.0200",
			"done  11111111 10m x           1     $0.0100 stop",
			"done  22222222 9m  x           1     $0.0100 stop",
			"2 sessions, 0 active, $0.0200",
		})
	})

	t.Run("a gap longer than two minutes starts a new batch", func(t *testing.T) {
		root := t.TempDir()
		writeRun(t, root, "/tmp/torno-eval-1", "11111111-aaaa-4aaa-8aaa-aaaaaaaaaaaa", base.Add(-10*time.Minute), "stop")
		writeRun(t, root, "/tmp/torno-eval-2", "22222222-aaaa-4aaa-8aaa-aaaaaaaaaaaa", base.Add(-5*time.Minute), "max_turns")
		compareLines(t, listing(t, Options{Root: root, Home: "/home/u", Now: now}), []string{
			"STATE ID       AGE MODEL TITLE TURNS COST    END",
			"eval batch, 1 runs, 1 max_turns, $0.0100",
			"done  22222222 5m  x           1     $0.0100 max_turns",
			"eval batch, 1 runs, 1 stop, $0.0100",
			"done  11111111 10m x           1     $0.0100 stop",
			"2 sessions, 0 active, $0.0200",
		})
	})

	t.Run("task worktrees group by base name", func(t *testing.T) {
		root := t.TempDir()
		writeRun(t, root, "/home/u/code/torno-t196", "11111111-aaaa-4aaa-8aaa-aaaaaaaaaaaa", base.Add(-10*time.Minute), "stop")
		writeRun(t, root, "/home/u/code/torno-t196", "22222222-aaaa-4aaa-8aaa-aaaaaaaaaaaa", base.Add(-5*time.Minute), "stop")
		compareLines(t, listing(t, Options{Root: root, Home: "/home/u", Now: now}), []string{
			"STATE ID       AGE MODEL TITLE TURNS COST    END",
			"task t196",
			"done  11111111 10m x           1     $0.0100 stop",
			"done  22222222 5m  x           1     $0.0100 stop",
			"2 sessions, 0 active, $0.0200",
		})
	})

	t.Run("--flat lists every session once", func(t *testing.T) {
		root := t.TempDir()
		writeRun(t, root, "/tmp/torno-eval-1", "11111111-aaaa-4aaa-8aaa-aaaaaaaaaaaa", base.Add(-10*time.Minute), "stop")
		writeRun(t, root, "/tmp/torno-eval-2", "22222222-aaaa-4aaa-8aaa-aaaaaaaaaaaa", base.Add(-9*time.Minute), "stop")
		compareLines(t, listing(t, Options{Root: root, Home: "/home/u", Now: now, Flat: true}), []string{
			"STATE ID       AGE MODEL TITLE TURNS COST    END",
			"done  22222222 9m  x           1     $0.0100 stop",
			"done  11111111 10m x           1     $0.0100 stop",
			"2 sessions, 0 active, $0.0200",
		})
	})
}

func TestListActiveFirst(t *testing.T) {
	base := time.Date(2026, 1, 2, 15, 0, 0, 0, time.UTC)
	root := t.TempDir()
	// The active session is the older one, so only active-first ordering can
	// put it first.
	active := writeRun(t, root, "/home/u/a", "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", base.Add(-10*time.Minute), "stop")
	lockSession(t, active)
	writeRun(t, root, "/home/u/b", "bbbbbbbb-aaaa-4aaa-8aaa-aaaaaaaaaaaa", base.Add(-1*time.Minute), "stop")

	lines := listing(t, Options{Root: root, Home: "/home/u", Now: func() time.Time { return base }})
	if !strings.HasPrefix(lines[1], "ACTIVE aaaaaaaa") {
		t.Errorf("active session is not first: %q", lines[1])
	}
	if !strings.HasPrefix(lines[2], "done   bbbbbbbb") {
		t.Errorf("done session is not second: %q", lines[2])
	}
}

func TestListActiveHighlight(t *testing.T) {
	base := time.Date(2026, 1, 2, 15, 0, 0, 0, time.UTC)
	root := t.TempDir()
	lockSession(t, writeRun(t, root, "/home/u/a", "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", base.Add(-1*time.Minute), "stop"))

	plain := listing(t, Options{Root: root, Home: "/home/u", Now: func() time.Time { return base }})
	if strings.Contains(plain[1], "\033[") {
		t.Errorf("plain listing carries ANSI codes: %q", plain[1])
	}
	colored := listing(t, Options{Root: root, Home: "/home/u", Now: func() time.Time { return base }, Color: true})
	if !strings.HasPrefix(colored[1], ansiBoldGreen+"ACTIVE"+ansiReset) {
		t.Errorf("active state is not bold green: %q", colored[1])
	}
}

func TestListErrorHint(t *testing.T) {
	base := time.Date(2026, 1, 2, 15, 0, 0, 0, time.UTC)
	cases := []struct {
		name    string
		reason  string
		content string
		want    string
	}{
		{"error ending shows the last failure", "error", "build failed: missing import", "error: build failed: missing import"},
		{"a clean stop keeps no hint", "stop", "build failed: missing import", "stop"},
		{"a long hint is cut to 40 runes", "error", strings.Repeat("x", 60), "error: " + strings.Repeat("x", 40) + "…"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			path := writeSessionFile(t, root, "/home/u/a", "11111111-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
				sessionLine(t, session.TypeMeta, session.Meta{Model: "m/x", CWD: "/home/u/a", Torno: "v1"}),
				sessionLine(t, session.TypeMessage, llm.Message{Role: llm.RoleTool, Content: c.content, IsError: true}),
				sessionLine(t, session.TypeEnd, session.End{Reason: c.reason, Turns: 1}),
			)
			setMtime(t, path, base.Add(-1*time.Minute))
			lines := listing(t, Options{Root: root, Home: "/home/u", Now: func() time.Time { return base }})
			if !strings.HasSuffix(lines[1], c.want) {
				t.Errorf("got %q, want the row to end with %q", lines[1], c.want)
			}
		})
	}
}

func TestListWide(t *testing.T) {
	base := time.Date(2026, 1, 2, 15, 0, 0, 0, time.UTC)
	root := t.TempDir()
	path := writeSessionFile(t, root, "/home/u/code/proj", "11111111-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
		sessionLine(t, session.TypeMeta, session.Meta{Model: "m/x", CWD: "/home/u/code/proj", Torno: "v1"}),
		sessionLine(t, session.TypeMessage, llm.Message{Role: llm.RoleUser, Content: "hi"}),
		sessionLine(t, session.TypeUsage, session.Usage{Turn: 1, CostUSD: 0.01}),
		sessionLine(t, session.TypeEnd, session.End{Reason: "stop", Turns: 1, CostUSD: 0.01}),
	)
	setMtime(t, path, base.Add(-1*time.Minute))

	compareLines(t, listing(t, Options{Root: root, Home: "/home/u", Now: func() time.Time { return base }, Wide: true}), []string{
		"STATE ID       AGE MODEL CWD         TITLE TURNS COST    END",
		"done  11111111 1m  x     ~/code/proj hi    1     $0.0100 stop",
		"1 session, 0 active, $0.0100",
	})
}

func TestTitleOf(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    string
	}{
		{"first non-empty line", "\n\nhello\nworld", "hello"},
		{"heading markers", "## Fix the bug\nmore", "Fix the bug"},
		{"spaces before the marker", "   # hello", "hello"},
		{"empty", "\n\n", ""},
		{"cut to 50 runes", strings.Repeat("x", 60), strings.Repeat("x", 50) + "…"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := titleOf(c.content); got != c.want {
				t.Errorf("titleOf(%q): got %q, want %q", c.content, got, c.want)
			}
		})
	}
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

func TestShortModel(t *testing.T) {
	cases := []struct{ model, want string }{
		{"deepseek/deepseek-v4.1-flash", "deepseek-v4.1-flash"},
		{"m/x", "x"},
		{"plain", "plain"},
		{"", ""},
	}
	for _, c := range cases {
		if got := shortModel(c.model); got != c.want {
			t.Errorf("shortModel(%q): got %q, want %q", c.model, got, c.want)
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
