// Package watch reads torno sessions and stream-json runs and renders them for
// a human. It is strictly read-only: it never writes, locks for writing,
// deletes or renames anything, never calls a model and never runs torno. It
// reads only the public formats — session JSONL and stream-json — and ignores
// unknown fields and unknown line or event types.
package watch

import (
	"os"
	"path/filepath"
	"time"
)

// DefaultSince is the listing window when --since is not given.
const DefaultSince = 24 * time.Hour

// defaultPoll is how often Show looks for appended session lines.
const defaultPoll = 500 * time.Millisecond

// ThinkingMode selects how much of a model's reasoning is shown.
type ThinkingMode string

// Thinking modes, as --thinking takes them.
const (
	ThinkingOff   ThinkingMode = "off"
	ThinkingShort ThinkingMode = "short"
	ThinkingFull  ThinkingMode = "full"
)

// Options carries what all the viewer's commands share: the listing window,
// the filters, the rendering style and, for tests, the directories and the
// clock.
type Options struct {
	Since    time.Duration // listing window; <= 0 means DefaultSince
	Active   bool          // list only active sessions
	JSON     bool          // list one JSON object per session
	Wide     bool          // listing shows a CWD column too
	Flat     bool          // listing shows no groups, one row per session
	NoFollow bool          // show a session and exit, never follow it
	Thinking ThinkingMode  // reasoning shown; empty means ThinkingShort
	Color    bool          // wrap the output in ANSI colors
	TTY      bool          // stdout is a terminal (status line redrawn in place)

	Poll time.Duration // follow poll interval; <= 0 means defaultPoll
	Home string        // home directory for "~" shortening; "" means the user's
	Root string        // sessions root; "" means SessionsDir()
	Now  func() time.Time
}

func (o Options) since() time.Duration {
	if o.Since <= 0 {
		return DefaultSince
	}
	return o.Since
}

func (o Options) thinking() ThinkingMode {
	if o.Thinking == "" || o.Thinking == ThinkingShort {
		return ThinkingShort
	}
	return o.Thinking
}

func (o Options) poll() time.Duration {
	if o.Poll <= 0 {
		return defaultPoll
	}
	return o.Poll
}

func (o Options) home() string {
	if o.Home != "" {
		return o.Home
	}
	home, _ := os.UserHomeDir()
	return home
}

func (o Options) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now()
}

// root returns the sessions root, from Options.Root or the state directory.
func (o Options) root() (string, error) {
	if o.Root != "" {
		return o.Root, nil
	}
	return SessionsDir()
}

// SessionsDir returns $XDG_STATE_HOME/torno/sessions, or
// ~/.local/state/torno/sessions, the same resolution torno uses.
func SessionsDir() (string, error) {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(dir, "torno", "sessions"), nil
}
