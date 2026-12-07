// Package session stores a conversation as an append-only, versioned JSONL file.
package session

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/edunavata/torno/internal/compact"
	"github.com/edunavata/torno/internal/id"
	"github.com/edunavata/torno/internal/llm"
)

// ErrInUse means another writer holds the session file.
var ErrInUse = errors.New("session in use")

// Version is the line format version written by this package.
const Version = 1

// Line types.
const (
	TypeMeta       = "meta"
	TypeMessage    = "message"    // Data is an llm.Message
	TypeCompaction = "compaction" // Data is a Compaction
	TypeUsage      = "usage"      // Data is a Usage
	TypeEnd        = "end"        // Data is an End
)

// Line is one JSONL record. ParentID links it to the line it follows.
type Line struct {
	V        int             `json:"v"`
	Type     string          `json:"type"`
	ID       string          `json:"id"`
	ParentID string          `json:"parent_id,omitempty"`
	Time     time.Time       `json:"time"`
	Data     json.RawMessage `json:"data,omitempty"`
}

// Meta is the data of the first line of a session.
type Meta struct {
	Torno  string `json:"torno"`
	Model  string `json:"model"`
	CWD    string `json:"cwd"`
	Branch string `json:"branch,omitempty"`
}

// Compaction is the data of a compaction line: the summary that replaces the
// history before it, and the ID of the first message line kept whole.
type Compaction struct {
	Summary   string `json:"summary"`
	KeepsFrom string `json:"keeps_from"`
}

// Usage is the data of a usage line: what one model call was billed. Turn is
// the position of that call in its Run, starting at 1; a summarization call is
// billed to the turn whose request it precedes. Model is the id of the model
// that answered.
type Usage struct {
	Turn         int     `json:"turn"`
	Model        string  `json:"model"`
	InputTokens  int     `json:"input_tokens"`
	OutputTokens int     `json:"output_tokens"`
	CachedTokens int     `json:"cached_tokens"`
	CostUSD      float64 `json:"cost_usd"`
}

// End is the data of an end line: why one Run stopped, after how many model
// calls and what it did. The usage totals cover the whole Run, summarization
// calls included. ToolErrors counts every tool result that reported a failure;
// a denied call is one of them, and Denials counts that subset. Resume ignores
// the line.
type End struct {
	Reason       string  `json:"reason"`
	Turns        int     `json:"turns"`
	Model        string  `json:"model"`
	CostUSD      float64 `json:"cost_usd"`
	InputTokens  int     `json:"input_tokens"`
	OutputTokens int     `json:"output_tokens"`
	CachedTokens int     `json:"cached_tokens"`
	Denials      int     `json:"denials"`
	ToolErrors   int     `json:"tool_errors"`
	Compactions  int     `json:"compactions"`
}

// Totals is what a session was billed in all: the sum of its usage lines.
type Totals struct {
	InputTokens  int
	OutputTokens int
	CachedTokens int
	CostUSD      float64
}

// TotalUsage returns the tokens and the cost of every usage line in lines. Every
// other line is ignored, so a session written before usage lines existed totals
// to zero. A usage line that does not decode is an error.
func TotalUsage(lines []Line) (Totals, error) {
	var t Totals
	for _, l := range lines {
		if l.Type != TypeUsage {
			continue
		}
		var u Usage
		if err := json.Unmarshal(l.Data, &u); err != nil {
			return Totals{}, fmt.Errorf("decode usage line %s: %w", l.ID, err)
		}
		t.InputTokens += u.InputTokens
		t.OutputTokens += u.OutputTokens
		t.CachedTokens += u.CachedTokens
		t.CostUSD += u.CostUSD
	}
	return t, nil
}

// Dir returns the per-project session directory under root for cwd.
func Dir(root, cwd string) string {
	return filepath.Join(root, strings.NewReplacer("/", "-", `\`, "-", ":", "-").Replace(cwd))
}

// Writer appends lines to a session file. It is safe for concurrent use.
type Writer struct {
	mu   sync.Mutex
	f    *os.File
	last string
}

// Create starts a new session file <dir>/<id>.jsonl with a meta line.
func Create(dir, id string, m Meta) (*Writer, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create session dir: %w", err)
	}
	f, err := os.OpenFile(filepath.Join(dir, id+".jsonl"), os.O_WRONLY|os.O_CREATE|os.O_EXCL|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create session file: %w", err)
	}
	if err := lock(f); err != nil {
		f.Close()
		return nil, fmt.Errorf("lock session file: %w", err)
	}
	w := &Writer{f: f}
	if _, err := w.Append(TypeMeta, m); err != nil {
		f.Close()
		return nil, err
	}
	return w, nil
}

// Open reopens an existing session for appending and returns its lines.
// A partial last line left by a crash is cut off.
func Open(path string) (*Writer, []Line, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("open session: %w", err)
	}
	if err := lock(f); err != nil { // before read/truncate: the other writer may be mid-line
		f.Close()
		return nil, nil, fmt.Errorf("lock session %s: %w", path, err)
	}
	lines, good, err := read(f)
	if err == nil {
		err = f.Truncate(good)
	}
	if err != nil {
		f.Close()
		return nil, nil, fmt.Errorf("open session %s: %w", path, err)
	}
	w := &Writer{f: f}
	if n := len(lines); n > 0 {
		w.last = lines[n-1].ID
	}
	return w, lines, nil
}

// Append writes one line of the given type, chained to the previous line, and syncs it.
func (w *Writer) Append(typ string, v any) (Line, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return Line{}, fmt.Errorf("marshal %s: %w", typ, err)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	l := Line{V: Version, Type: typ, ID: id.New(), ParentID: w.last, Time: time.Now().UTC(), Data: data}
	b, err := json.Marshal(l)
	if err != nil {
		return Line{}, fmt.Errorf("marshal line: %w", err)
	}
	if _, err := w.f.Write(append(b, '\n')); err != nil {
		return Line{}, fmt.Errorf("write session: %w", err)
	}
	if err := w.f.Sync(); err != nil {
		return Line{}, fmt.Errorf("sync session: %w", err)
	}
	w.last = l.ID
	return l, nil
}

// AppendCompaction writes a compaction line and returns its line ID. It has the
// same durability and chaining as Append.
func (w *Writer) AppendCompaction(c Compaction) (string, error) {
	l, err := w.Append(TypeCompaction, c)
	return l.ID, err
}

// Close closes the file and releases the lock.
func (w *Writer) Close() error { return w.f.Close() }

// Read returns the lines of a session file. Lines from a newer format version
// are skipped, a partial last line is ignored, and a corrupt line elsewhere is an error.
func Read(path string) ([]Line, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("read session: %w", err)
	}
	defer f.Close()
	lines, _, err := read(f)
	if err != nil {
		return nil, fmt.Errorf("read session %s: %w", path, err)
	}
	return lines, nil
}

// read parses r and returns the lines plus the byte length of the valid prefix.
func read(r io.Reader) ([]Line, int64, error) {
	br := bufio.NewReader(r)
	var lines []Line
	var good int64
	for n := 1; ; n++ {
		b, err := br.ReadBytes('\n')
		if err != nil {
			if errors.Is(err, io.EOF) { // no trailing newline: partial write
				return lines, good, nil
			}
			return nil, 0, err
		}
		good += int64(len(b))
		if len(bytes.TrimSpace(b)) == 0 {
			continue
		}
		var l Line
		if err := json.Unmarshal(b, &l); err != nil {
			return nil, 0, fmt.Errorf("line %d: %w", n, err)
		}
		if l.V > Version {
			slog.Warn("skipping session line from newer version", "line", n, "v", l.V)
			continue
		}
		lines = append(lines, l)
	}
}

// Recorder adapts a Writer to the agent's Recorder: it returns the line ID.
type Recorder struct{ w *Writer }

// Recorder returns an adapter that persists agent messages in w.
func (w *Writer) Recorder() Recorder { return Recorder{w} }

// Append writes one line and returns its ID.
func (r Recorder) Append(typ string, v any) (string, error) {
	l, err := r.w.Append(typ, v)
	return l.ID, err
}

// Messages returns the conversation stored in lines, without the line IDs.
// It is MessagesWithIDs without the IDs.
func Messages(lines []Line) ([]llm.Message, error) {
	msgs, _, err := MessagesWithIDs(lines)
	return msgs, err
}

// MessagesWithIDs returns the conversation stored in lines and, in parallel,
// the line ID of each message. A message synthesized by compact.Replace (the
// summary and the assistant bridge that may follow it) has no line of its own
// and gets "".
//
// Usage and other non-message lines carry no conversation and are ignored: they
// never reach the model.
//
// When the file has a compaction line, the last one wins: the result is the
// summary as a user message followed by the messages whose line comes at or
// after KeepsFrom, and everything before that line is dropped. Without a
// compaction line the whole history is returned.
func MessagesWithIDs(lines []Line) ([]llm.Message, []string, error) {
	i := lastCompaction(lines)
	if i < 0 {
		return decodeMessages(lines)
	}
	var c Compaction
	if err := json.Unmarshal(lines[i].Data, &c); err != nil {
		return nil, nil, fmt.Errorf("decode compaction line %s: %w", lines[i].ID, err)
	}
	j := -1
	if c.KeepsFrom != "" {
		for k := range lines {
			if lines[k].ID == c.KeepsFrom {
				j = k
				break
			}
		}
	}
	if j < 0 {
		return nil, nil, fmt.Errorf("compaction line %s: keeps_from %q not found", lines[i].ID, c.KeepsFrom)
	}
	recent, recentIDs, err := decodeMessages(lines[j:])
	if err != nil {
		return nil, nil, err
	}
	msgs := compact.Replace(c.Summary, recent)
	ids := make([]string, len(msgs))
	copy(ids[len(msgs)-len(recent):], recentIDs)
	return msgs, ids, nil
}

// lastCompaction returns the index of the newest compaction line, or -1.
func lastCompaction(lines []Line) int {
	for i := len(lines) - 1; i >= 0; i-- {
		if lines[i].Type == TypeCompaction {
			return i
		}
	}
	return -1
}

// decodeMessages returns the messages of the message lines in lines, in order,
// with the ID of the line each one came from.
func decodeMessages(lines []Line) ([]llm.Message, []string, error) {
	var (
		msgs []llm.Message
		ids  []string
	)
	for _, l := range lines {
		if l.Type != TypeMessage {
			continue
		}
		var m llm.Message
		if err := json.Unmarshal(l.Data, &m); err != nil {
			return nil, nil, fmt.Errorf("decode message line %s: %w", l.ID, err)
		}
		msgs = append(msgs, m)
		ids = append(ids, l.ID)
	}
	return msgs, ids, nil
}

// Repair makes a conversation valid: every tool call that has no result among
// the tool messages right after its assistant message gets an error result,
// placed just after that group. It checks all assistant messages, so a session
// edited by hand or damaged still resumes. A result that belongs at the end of
// the history is also appended to w; one in the middle only exists in the
// returned slice, because the file is append-only. A user message that follows
// another user message, or that ends the history, is closed with a synthetic
// assistant "[interrupted]" message the same way. Repair is deterministic, so
// repairing the same file again gives the same history without growing it.
//
// The returned IDs are the line IDs of the messages it appended, in order, so
// the caller can extend the IDs of the history it read in step with it: they
// are parallel to the appended tail of the returned history.
func Repair(w *Writer, msgs []llm.Message) ([]llm.Message, []string, error) {
	out := make([]llm.Message, 0, len(msgs))
	var ids []string
	calls := map[string]bool{}
	for _, m := range msgs {
		for _, c := range m.ToolCalls {
			calls[c.ID] = true
		}
	}
	for i := 0; i < len(msgs); {
		m := msgs[i]
		if m.Role == llm.RoleTool && !calls[m.ToolCallID] {
			i++
			continue
		}
		if m.Role == llm.RoleUser && len(out) > 0 && out[len(out)-1].Role == llm.RoleUser {
			out = append(out, interrupted())
		}
		out = append(out, m)
		i++
		if m.Role != llm.RoleAssistant || len(m.ToolCalls) == 0 {
			continue
		}
		have := map[string]bool{}
		for ; i < len(msgs) && msgs[i].Role == llm.RoleTool; i++ {
			have[msgs[i].ToolCallID] = true
			out = append(out, msgs[i])
		}
		for _, c := range m.ToolCalls {
			if have[c.ID] {
				continue
			}
			r := llm.Message{Role: llm.RoleTool, ToolCallID: c.ID, Content: "interrupted: the session ended before this tool call finished", IsError: true}
			if i == len(msgs) {
				l, err := w.Append(TypeMessage, r)
				if err != nil {
					return nil, nil, fmt.Errorf("repair session: %w", err)
				}
				ids = append(ids, l.ID)
			}
			out = append(out, r)
		}
	}
	if n := len(out); n > 0 && out[n-1].Role == llm.RoleUser {
		r := interrupted()
		l, err := w.Append(TypeMessage, r)
		if err != nil {
			return nil, nil, fmt.Errorf("repair session: %w", err)
		}
		ids = append(ids, l.ID)
		out = append(out, r)
	}
	return out, ids, nil
}

func interrupted() llm.Message {
	return llm.Message{Role: llm.RoleAssistant, Content: llm.InterruptedText}
}
