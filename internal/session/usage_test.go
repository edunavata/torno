package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/edunavata/torno/internal/agent"
	"github.com/edunavata/torno/internal/llm"
	"github.com/edunavata/torno/internal/tool"
)

// usageAgent builds an agent that records into r and bills its calls to model.
// The session tests only need the recorder and the model id, not a real catalog.
func usageAgent(t *testing.T, p llm.Provider, model string, r agent.Recorder) *agent.Agent {
	t.Helper()
	reg := tool.NewRegistry()
	if err := reg.Register(echoTool{}); err != nil {
		t.Fatal(err)
	}
	a, err := agent.New(agent.Config{Provider: p, Tools: reg, Model: agent.ModelRef{ID: model}, Recorder: r, AllowAllTools: true})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// usageLines returns the usage data of every usage line in lines.
func usageLines(t *testing.T, lines []Line) []Usage {
	t.Helper()
	var out []Usage
	for _, l := range lines {
		if l.Type != TypeUsage {
			continue
		}
		var u Usage
		if err := json.Unmarshal(l.Data, &u); err != nil {
			t.Fatalf("decode usage line %s: %v", l.ID, err)
		}
		out = append(out, u)
	}
	return out
}

// TestSessionWritesUsage: one usage line per model call, carrying the turn, the
// model and what was billed; the line never joins the conversation, so the
// model is never sent it.
func TestSessionWritesUsage(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s.jsonl")
	w, err := Create(dir, "s", Meta{CWD: "/p"})
	if err != nil {
		t.Fatal(err)
	}
	p := &script{turns: [][]llm.Chunk{
		{toolCall("c1"), {Usage: &llm.Usage{InputTokens: 10, OutputTokens: 5, CachedTokens: 2, CostUSD: 0.001}}},
		{{Text: "done", Usage: &llm.Usage{InputTokens: 20, OutputTokens: 3, CostUSD: 0.002}}},
	}}
	run(t, usageAgent(t, p, "test-model", w.Recorder()), "go")
	w.Close()

	lines, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	got := usageLines(t, lines)
	want := []Usage{
		{Turn: 1, Model: "test-model", InputTokens: 10, OutputTokens: 5, CachedTokens: 2, CostUSD: 0.001},
		{Turn: 2, Model: "test-model", InputTokens: 20, OutputTokens: 3, CostUSD: 0.002},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("usage lines = %+v, want %+v", got, want)
	}

	// The usage lines stay out of the conversation: the model is sent the
	// messages alone, which is what Messages returns.
	msgs, err := Messages(lines)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 4 {
		t.Fatalf("messages = %+v, want the four of the two turns", msgs)
	}
	for _, m := range msgs {
		if m.Role != llm.RoleUser && m.Role != llm.RoleAssistant && m.Role != llm.RoleTool {
			t.Fatalf("usage line reached the conversation: %+v", m)
		}
	}
	if n := len(p.reqs[1].Messages); n != 3 {
		t.Errorf("second request carried %d messages, want 3 (no usage lines)", n)
	}
}

// TestSessionOldFilesStillLoad: a file written before usage lines existed holds
// the same conversation as one that has them, and its totals are zero, not an
// error.
func TestSessionOldFilesStillLoad(t *testing.T) {
	old := `{"v":1,"type":"meta","id":"a","data":{"torno":"dev","model":"m","cwd":"/p"}}` + "\n" +
		`{"v":1,"type":"message","id":"b","data":{"role":"user","content":"hi"}}` + "\n" +
		`{"v":1,"type":"message","id":"c","data":{"role":"assistant","content":"yo"}}` + "\n"
	usage := `{"v":1,"type":"usage","id":"d","data":{"turn":1,"model":"m","input_tokens":1,"output_tokens":1,"cached_tokens":0,"cost_usd":0.001}}` + "\n"

	dir := t.TempDir()
	oldPath := filepath.Join(dir, "old.jsonl")
	if err := os.WriteFile(oldPath, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	newPath := filepath.Join(dir, "new.jsonl")
	if err := os.WriteFile(newPath, []byte(old+usage), 0o600); err != nil {
		t.Fatal(err)
	}

	oldLines, err := Read(oldPath)
	if err != nil {
		t.Fatal(err)
	}
	newLines, err := Read(newPath)
	if err != nil {
		t.Fatal(err)
	}
	oldMsgs, err := Messages(oldLines)
	if err != nil {
		t.Fatal(err)
	}
	newMsgs, err := Messages(newLines)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(oldMsgs, newMsgs) {
		t.Fatalf("conversation changed by the usage line: %+v vs %+v", oldMsgs, newMsgs)
	}
	if len(oldMsgs) != 2 || oldMsgs[0].Content != "hi" || oldMsgs[1].Content != "yo" {
		t.Fatalf("old file loaded %+v", oldMsgs)
	}

	// An old file totals to zero without a usage line to decode.
	tot, err := TotalUsage(oldLines)
	if err != nil {
		t.Fatal(err)
	}
	if tot != (Totals{}) {
		t.Errorf("totals of an old file = %+v, want zero", tot)
	}
}

// TestSessionTotalCost: the helper sums every usage line of a session, and a
// resume appends to the same file, so the totals stay cumulative.
func TestSessionTotalCost(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s.jsonl")
	w, err := Create(dir, "s", Meta{})
	if err != nil {
		t.Fatal(err)
	}
	// A first run bills two calls; a message line in between must not count.
	if _, err := w.Append(TypeMessage, llm.Message{Role: llm.RoleUser, Content: "go"}); err != nil {
		t.Fatal(err)
	}
	for _, u := range []Usage{
		{Turn: 1, Model: "m", InputTokens: 100, OutputTokens: 20, CachedTokens: 10, CostUSD: 0.002},
		{Turn: 2, Model: "m", InputTokens: 200, OutputTokens: 30, CostUSD: 0.003},
	} {
		if _, err := w.Append(TypeUsage, u); err != nil {
			t.Fatal(err)
		}
	}
	w.Close()

	lines, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := mustTotals(t, lines), (Totals{300, 50, 10, 0.005}); got != want {
		t.Fatalf("totals = %+v, want %+v", got, want)
	}

	// The resumed run appends to the same file: the sums add up.
	w, _, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Append(TypeUsage, Usage{Turn: 1, Model: "m", InputTokens: 10, OutputTokens: 1, CostUSD: 0.001}); err != nil {
		t.Fatal(err)
	}
	w.Close()

	lines, err = Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := mustTotals(t, lines), (Totals{310, 51, 10, 0.006}); got != want {
		t.Fatalf("cumulative totals = %+v, want %+v", got, want)
	}
}

func mustTotals(t *testing.T, lines []Line) Totals {
	t.Helper()
	tot, err := TotalUsage(lines)
	if err != nil {
		t.Fatal(err)
	}
	return tot
}
