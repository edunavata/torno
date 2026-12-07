package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/edunavata/torno/internal/config"
	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/permission"
	"github.com/edunavata/torno/internal/session"
	"github.com/edunavata/torno/internal/tool"
)

// stateDir returns $XDG_STATE_HOME/torno, or ~/.local/state/torno.
func stateDir() (string, error) {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(dir, "torno"), nil
}

// mkdirState creates one of the state directory's subdirectories (sessions,
// logs). A failure names the directory, the reason, and the variable that moves
// the whole state directory: nothing else under $HOME may be writable.
func mkdirState(dir string, mode os.FileMode) error {
	if err := os.MkdirAll(dir, mode); err != nil {
		return fmt.Errorf("state dir %s: %w (set XDG_STATE_HOME to move the state directory)", dir, err)
	}
	return nil
}

// sessionMeta returns the meta line of a session's lines.
func sessionMeta(lines []session.Line) (session.Meta, error) {
	var m session.Meta
	if len(lines) == 0 || lines[0].Type != session.TypeMeta {
		return m, errors.New("session has no meta line")
	}
	if err := json.Unmarshal(lines[0].Data, &m); err != nil {
		return m, fmt.Errorf("decode meta: %w", err)
	}
	return m, nil
}

// newChecker builds the permission Checker: config rules plus --allow rules as
// a second layer, the profile resolved from --permission-mode and the config,
// whether bash runs sandboxed without network, and the resolved --add-dir
// directories.
func newChecker(reg *tool.Registry, cwd string, perms config.Permissions, mode permission.Mode, sandboxed bool, allow, readDirs []string) (*permission.Checker, error) {
	c, err := permission.New(mode, sandboxed, reg, cwd,
		permission.Rules{Allow: perms.Allow, Ask: perms.Ask, Deny: perms.Deny},
		permission.Rules{Allow: allow})
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	if err := c.AddReadDirs(readDirs...); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	return c, nil
}

// readMeta reads only the first line of a session file, its meta.
func readMeta(path string) (session.Meta, error) {
	var m session.Meta
	f, err := os.Open(path)
	if err != nil {
		return m, err
	}
	defer f.Close()
	b, err := bufio.NewReader(f).ReadBytes('\n')
	if err != nil {
		return m, fmt.Errorf("read meta line: %w", err)
	}
	var l session.Line
	if err := json.Unmarshal(b, &l); err != nil {
		return m, fmt.Errorf("decode meta line: %w", err)
	}
	return sessionMeta([]session.Line{l})
}

// findSession picks the session to reuse in dir for cwd: the one named by
// resume, or with cont the newest whose meta cwd is cwd (Dir can collide, e.g.
// /a-b and /a/b). It returns "" when neither is set, meaning a new session.
func findSession(dir, cwd, resume string, cont bool) (string, error) {
	switch {
	case resume != "" && cont:
		return "", errors.New("--resume and --continue are mutually exclusive")
	case resume != "":
		if !validSessionID(resume) {
			return "", fmt.Errorf("invalid session id %q", resume)
		}
		lines, err := session.Read(filepath.Join(dir, resume+".jsonl"))
		if err != nil {
			return "", err
		}
		m, err := sessionMeta(lines)
		if err != nil {
			return "", fmt.Errorf("session %s: %w", resume, err)
		}
		if m.CWD != cwd {
			return "", fmt.Errorf("session %s belongs to %s, not %s", resume, m.CWD, cwd)
		}
		return resume, nil
	case cont:
		ents, err := os.ReadDir(dir)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("list sessions: %w", err)
		}
		type cand struct {
			id string
			mt int64
		}
		var cands []cand
		for _, e := range ents {
			if info, err := e.Info(); err == nil && strings.HasSuffix(e.Name(), ".jsonl") && !e.IsDir() {
				cands = append(cands, cand{strings.TrimSuffix(e.Name(), ".jsonl"), info.ModTime().UnixNano()})
			}
		}
		sort.Slice(cands, func(i, j int) bool { return cands[i].mt > cands[j].mt })
		for _, c := range cands {
			m, err := readMeta(filepath.Join(dir, c.id+".jsonl"))
			if err != nil {
				slog.Warn("skipping unreadable session", "id", c.id, "err", err)
				continue
			}
			if m.CWD == cwd {
				return c.id, nil
			}
		}
		return "", fmt.Errorf("no session to continue for %s", cwd)
	}
	return "", nil
}

// validSessionID reports whether id names one session file: a bare file name,
// with no path separator and no "." or "..". Anything else could name a file
// outside the session directory.
func validSessionID(id string) bool {
	return id != "" && id == filepath.Base(id) && !strings.ContainsAny(id, `/\`) && id != "." && id != ".."
}

// checkResumeFlags refuses the two ways --resume and --continue are misused on
// the command line: both together, or a --resume value that is not a session id.
// Both are usage errors, and both are decided before anything is read or
// written, so they exit 64 like any other bad flag.
func checkResumeFlags(resume string, cont bool) error {
	switch {
	case resume != "" && cont:
		return errors.New("--resume and --continue are mutually exclusive")
	case resume != "" && !validSessionID(resume):
		return fmt.Errorf("invalid session id %q", resume)
	}
	return nil
}

// permMode returns the mode from --permission-mode if set, else the config's.
func permMode(flagMode, cfgMode string) string {
	if flagMode != "" {
		return flagMode
	}
	return cfgMode
}

// stringList is a repeatable string flag.
type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

// openSession creates the session file or reopens the resumed one. A new
// session's meta line records the model it starts with, its cwd and the build
// that created it (buildOpts.version). For a resume it returns the repaired
// history and the line ID of each message, in step with it; the model in use is
// the current one, and a difference with the session's is only logged.
func openSession(o buildOpts, cwd, model string) (*session.Writer, []llm.Message, []string, error) {
	if !o.resumed {
		w, err := session.Create(o.sessDir, o.sessionID, session.Meta{Torno: o.version, Model: model, CWD: cwd})
		return w, nil, nil, err
	}
	w, lines, err := session.Open(filepath.Join(o.sessDir, o.sessionID+".jsonl"))
	if err != nil {
		return nil, nil, nil, err
	}
	fail := func(err error) (*session.Writer, []llm.Message, []string, error) {
		w.Close()
		return nil, nil, nil, err
	}
	if m, err := sessionMeta(lines); err != nil {
		return fail(err)
	} else if m.Model != model {
		slog.Info("resuming with a different model", "session_model", m.Model, "model", model)
	}
	msgs, ids, err := session.MessagesWithIDs(lines)
	if err != nil {
		return fail(err)
	}
	added := []string{}
	if msgs, added, err = session.Repair(w, msgs); err != nil {
		return fail(err)
	}
	ids = append(ids, added...)
	return w, msgs, ids, nil
}
