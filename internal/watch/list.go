package watch

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/edunavata/torno/internal/session"
)

// shortID is how much of a session id the listing shows.
const shortID = 8

// Session is what the listing knows about one session file. It is also the
// shape --json writes, so its field order and tags are the script contract.
type Session struct {
	ID        string    `json:"id"`
	Path      string    `json:"path"`
	Active    bool      `json:"active"`
	Model     string    `json:"model"`
	Cwd       string    `json:"cwd"`
	Turns     int       `json:"turns"`
	CostUSD   float64   `json:"cost_usd"`
	EndReason string    `json:"end_reason"`
	Modified  time.Time `json:"modified"`

	// Known is false when the platform cannot tell whether the session is
	// active; the human listing shows "?" then. Never serialized.
	Known bool `json:"-"`
}

// Scan walks root and returns the sessions modified within since of now,
// newest first. A missing root is no sessions, not an error, and a file that
// cannot be read is skipped: the listing never fails on one bad session.
func Scan(root string, since time.Duration, now time.Time) ([]Session, error) {
	cutoff := now.Add(-since)
	var out []Session
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".jsonl") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if info.ModTime().Before(cutoff) {
			return nil
		}
		s, err := readSession(path)
		if err != nil {
			return nil
		}
		s.Modified = info.ModTime()
		out = append(out, s)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scan sessions: %w", err)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Modified.Equal(out[j].Modified) {
			return out[i].ID < out[j].ID
		}
		return out[i].Modified.After(out[j].Modified)
	})
	return out, nil
}

// readSession reads one session file and summarizes it.
func readSession(path string) (Session, error) {
	lines, err := session.Read(path)
	if err != nil {
		return Session{}, err
	}
	s := Session{
		ID:   shortIDOf(filepath.Base(path)),
		Path: path,
	}
	var meta bool
	for _, l := range lines {
		switch l.Type {
		case session.TypeMeta:
			if !meta {
				var m session.Meta
				if json.Unmarshal(l.Data, &m) == nil {
					s.Model, s.Cwd = m.Model, m.CWD
					meta = true
				}
			}
		case session.TypeUsage:
			s.Turns++
		case session.TypeEnd:
			var e session.End
			if json.Unmarshal(l.Data, &e) == nil {
				s.EndReason = e.Reason
			}
		}
	}
	if totals, err := session.TotalUsage(lines); err == nil {
		s.CostUSD = totals.CostUSD
	}
	active, known, _ := sessionActive(path)
	s.Active, s.Known = active, known
	return s, nil
}

// shortIDOf trims a session file name to its short id.
func shortIDOf(name string) string {
	name = strings.TrimSuffix(name, ".jsonl")
	if len(name) > shortID {
		return name[:shortID]
	}
	return name
}

// List prints the sessions modified within the window, newest first. Without
// --json it writes one human line each; with --json one JSON object each.
func List(w io.Writer, opt Options) error {
	root, err := opt.root()
	if err != nil {
		return fmt.Errorf("sessions directory: %w", err)
	}
	sessions, err := Scan(root, opt.since(), opt.now())
	if err != nil {
		return err
	}
	if opt.JSON {
		enc := json.NewEncoder(w)
		for _, s := range sessions {
			if opt.Active && !s.Active {
				continue
			}
			if err := enc.Encode(s); err != nil {
				return fmt.Errorf("write session json: %w", err)
			}
		}
		return nil
	}
	home, now := opt.home(), opt.now()
	for _, s := range sessions {
		if opt.Active && !s.Active {
			continue
		}
		fmt.Fprintln(w, listLine(s, home, now))
	}
	return nil
}

// listLine is one row of the human listing: state, short id, age, model,
// shortened cwd, turns, cost and, for a done session, the end reason.
func listLine(s Session, home string, now time.Time) string {
	state := "done"
	switch {
	case s.Active:
		state = "ACTIVE"
	case !s.Known:
		state = "?"
	}
	parts := []string{
		state,
		s.ID,
		age(now.Sub(s.Modified)),
		s.Model,
		shortenPath(s.Cwd, home),
		fmt.Sprintf("%d turns", s.Turns),
		fmt.Sprintf("$%.4f", s.CostUSD),
	}
	if s.EndReason != "" {
		parts = append(parts, s.EndReason)
	}
	return strings.Join(parts, "\t")
}

// age renders a duration coarsely: seconds under a minute, then minutes, hours
// and days.
func age(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

// shortenPath replaces a leading home directory with "~", keeping every
// component after it (so a worktree name such as torno-t196 stays visible).
func shortenPath(path, home string) string {
	if path == "" || home == "" {
		return path
	}
	if path == home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(path, home+string(filepath.Separator)); ok {
		return "~" + string(filepath.Separator) + rest
	}
	return path
}

// FindSession resolves ID|PATH to a session file. A path is used as is when it
// exists; otherwise ref is a unique prefix of a session id and the only match
// wins. More than one match, or none, is a runtime error.
func FindSession(root, ref string) (string, error) {
	if ref == "" {
		return "", fmt.Errorf("empty session reference")
	}
	if looksLikePath(ref) {
		if _, err := os.Stat(ref); err != nil {
			return "", fmt.Errorf("session %s: %w", ref, err)
		}
		return ref, nil
	}
	dir, err := Options{Root: root}.root()
	if err != nil {
		return "", fmt.Errorf("sessions directory: %w", err)
	}
	var matches []string
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() || !strings.HasSuffix(path, ".jsonl") {
			return nil
		}
		if strings.HasPrefix(filepath.Base(path), ref) {
			matches = append(matches, path)
		}
		return nil
	})
	sort.Strings(matches)
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("no session matches %q", ref)
	case 1:
		return matches[0], nil
	default:
		return "", fmt.Errorf("session %q is ambiguous: %d matches", ref, len(matches))
	}
}

// looksLikePath reports whether ref names a file rather than a session id.
func looksLikePath(ref string) bool {
	return strings.ContainsAny(ref, `/\`) || strings.HasSuffix(ref, ".jsonl")
}
