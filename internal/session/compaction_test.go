package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/compact"
	"github.com/edunavata/torno/internal/llm"
)

func msg(role llm.Role, content string) llm.Message {
	return llm.Message{Role: role, Content: content}
}

func TestCompactionRoundtrip(t *testing.T) {
	dir := t.TempDir()
	w, err := Create(dir, "sid", Meta{Torno: "dev"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := w.Append(TypeMessage, msg(llm.RoleUser, "hi"))
	if err != nil {
		t.Fatal(err)
	}
	comp := Compaction{Summary: "we said hi", KeepsFrom: first.ID}
	id, err := w.AppendCompaction(comp)
	if err != nil {
		t.Fatal(err)
	}
	if id == "" {
		t.Fatal("AppendCompaction returned an empty id")
	}
	if _, err := w.Append(TypeMessage, msg(llm.RoleAssistant, "yo")); err != nil {
		t.Fatal(err)
	}
	w.Close()

	lines, err := Read(filepath.Join(dir, "sid.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var got Compaction
	found := false
	for _, l := range lines {
		if l.Type != TypeCompaction {
			continue
		}
		found = true
		if l.V != Version || l.ID != id || l.ParentID != first.ID {
			t.Fatalf("bad compaction line: %+v", l)
		}
		if err := json.Unmarshal(l.Data, &got); err != nil {
			t.Fatal(err)
		}
	}
	if !found {
		t.Fatal("no compaction line")
	}
	if got != comp {
		t.Fatalf("got %+v want %+v", got, comp)
	}
}

func TestMessagesAfterCompaction(t *testing.T) {
	dir := t.TempDir()
	w, err := Create(dir, "sid", Meta{})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []llm.Message{msg(llm.RoleUser, "old1"), msg(llm.RoleAssistant, "old2")} {
		if _, err := w.Append(TypeMessage, m); err != nil {
			t.Fatal(err)
		}
	}
	kept, err := w.Append(TypeMessage, msg(llm.RoleUser, "new1"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Append(TypeMessage, msg(llm.RoleAssistant, "new2")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.AppendCompaction(Compaction{Summary: "the summary", KeepsFrom: kept.ID}); err != nil {
		t.Fatal(err)
	}
	w.Close()

	lines, err := Read(filepath.Join(dir, "sid.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	msgs, err := Messages(lines)
	if err != nil {
		t.Fatal(err)
	}
	// Replace puts the summary first and, because the kept tail opens with a
	// user message, a synthetic assistant separator between the two.
	want := []llm.Message{
		msg(llm.RoleUser, compact.SummaryPrefix+"the summary"),
		msg(llm.RoleAssistant, "[ok]"),
		msg(llm.RoleUser, "new1"),
		msg(llm.RoleAssistant, "new2"),
	}
	if len(msgs) != len(want) {
		t.Fatalf("got %d messages: %+v", len(msgs), msgs)
	}
	for i := range want {
		if msgs[i].Role != want[i].Role || msgs[i].Content != want[i].Content {
			t.Fatalf("message %d: got %+v want %+v", i, msgs[i], want[i])
		}
	}
	for _, m := range msgs {
		if strings.Contains(m.Content, "old") {
			t.Fatalf("older message survived: %+v", m)
		}
	}
}

func TestMessagesUsesLastCompaction(t *testing.T) {
	dir := t.TempDir()
	w, err := Create(dir, "sid", Meta{})
	if err != nil {
		t.Fatal(err)
	}
	a, err := w.Append(TypeMessage, msg(llm.RoleUser, "a"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := w.Append(TypeMessage, msg(llm.RoleAssistant, "b"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.AppendCompaction(Compaction{Summary: "first", KeepsFrom: a.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Append(TypeMessage, msg(llm.RoleUser, "c")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.AppendCompaction(Compaction{Summary: "second", KeepsFrom: b.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Append(TypeMessage, msg(llm.RoleAssistant, "d")); err != nil {
		t.Fatal(err)
	}
	w.Close()

	lines, err := Read(filepath.Join(dir, "sid.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	msgs, err := Messages(lines)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{compact.SummaryPrefix + "second", "b", "c", "d"}
	if len(msgs) != len(want) {
		t.Fatalf("got %d messages: %+v", len(msgs), msgs)
	}
	for i, w := range want {
		if msgs[i].Content != w {
			t.Fatalf("message %d: got %q want %q", i, msgs[i].Content, w)
		}
	}
}

func TestMessagesCompactionMissingKeepsFrom(t *testing.T) {
	lines := []Line{
		{V: Version, Type: TypeMeta, ID: "m"},
		{V: Version, Type: TypeCompaction, ID: "c", Data: mustJSON(t, Compaction{Summary: "s", KeepsFrom: "gone"})},
	}
	_, err := Messages(lines)
	if err == nil || !strings.Contains(err.Error(), "gone") {
		t.Fatalf("want an error naming gone, got %v", err)
	}
}

func TestRepairAfterCompaction(t *testing.T) {
	dir := t.TempDir()
	w, err := Create(dir, "sid", Meta{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Append(TypeMessage, msg(llm.RoleUser, "do it")); err != nil {
		t.Fatal(err)
	}
	call := llm.ToolCall{ID: "tc1", Name: "read"}
	if _, err := w.Append(TypeMessage, llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{call}}); err != nil {
		t.Fatal(err)
	}
	res, err := w.Append(TypeMessage, llm.Message{Role: llm.RoleTool, ToolCallID: call.ID, Content: "ok"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.AppendCompaction(Compaction{Summary: "half done", KeepsFrom: res.ID}); err != nil {
		t.Fatal(err)
	}
	lost := llm.ToolCall{ID: "tc2", Name: "read"}
	if _, err := w.Append(TypeMessage, llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{lost}}); err != nil {
		t.Fatal(err)
	}
	w.Close()

	w, lines, err := Open(filepath.Join(dir, "sid.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	msgs, err := Messages(lines)
	if err != nil {
		t.Fatal(err)
	}
	out, _, err := Repair(w, msgs)
	if err != nil {
		t.Fatal(err)
	}
	last := out[len(out)-1]
	if last.Role != llm.RoleTool || last.ToolCallID != lost.ID || !last.IsError {
		t.Fatalf("tool call not repaired: %+v", out)
	}
	if out[0].Content != compact.SummaryPrefix+"half done" {
		t.Fatalf("summary head lost: %+v", out[0])
	}
}

func TestOldReaderSkipsCompaction(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.jsonl")
	content := `{"v":1,"type":"meta","id":"a"}` + "\n" +
		`{"v":1,"type":"message","id":"b","data":{"role":"user","content":"hi"}}` + "\n" +
		`{"v":1,"type":"compaction","id":"c","data":{"summary":"s","keeps_from":"b"}}` + "\n" +
		`{"v":1,"type":"message","id":"d","data":{"role":"assistant","content":"yo"}}` + "\n"
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	lines, err := Read(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 4 {
		t.Fatalf("old reader dropped lines: %+v", lines)
	}
	// A reader that only knows message lines ignores the compaction line.
	msgs, _, err := decodeMessages(lines)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 || msgs[0].Content != "hi" || msgs[1].Content != "yo" {
		t.Fatalf("got %+v", msgs)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestMessagesWithIDs: the IDs come out parallel to the messages, one per
// message line, and a message compaction synthesized has no line and gets "".
func TestMessagesWithIDs(t *testing.T) {
	t.Run("plain", func(t *testing.T) {
		lines := []Line{
			{V: Version, Type: TypeMeta, ID: "m"},
			{V: Version, Type: TypeMessage, ID: "b", Data: mustJSON(t, msg(llm.RoleUser, "hi"))},
			{V: Version, Type: TypeMessage, ID: "c", Data: mustJSON(t, msg(llm.RoleAssistant, "yo"))},
		}
		msgs, ids, err := MessagesWithIDs(lines)
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{"b", "c"}; !reflect.DeepEqual(ids, want) || len(msgs) != len(want) {
			t.Fatalf("ids = %v for %d messages, want %v", ids, len(msgs), want)
		}
		// Every ID is the ID of the line the message came from.
		for i, l := range lines[1:] {
			if ids[i] != l.ID {
				t.Errorf("ids[%d] = %q, want the line ID %q", i, ids[i], l.ID)
			}
		}
		// Messages is the same conversation without the IDs.
		plain, err := Messages(lines)
		if err != nil || !reflect.DeepEqual(plain, msgs) {
			t.Fatalf("Messages = %+v, %v; want %+v", plain, err, msgs)
		}
	})

	t.Run("after compaction", func(t *testing.T) {
		lines := []Line{
			{V: Version, Type: TypeMeta, ID: "m"},
			{V: Version, Type: TypeMessage, ID: "b", Data: mustJSON(t, msg(llm.RoleUser, "old"))},
			{V: Version, Type: TypeMessage, ID: "c", Data: mustJSON(t, msg(llm.RoleAssistant, "older"))},
			{V: Version, Type: TypeMessage, ID: "d", Data: mustJSON(t, msg(llm.RoleUser, "new"))},
			{V: Version, Type: TypeCompaction, ID: "e", Data: mustJSON(t, Compaction{Summary: "the summary", KeepsFrom: "d"})},
		}
		msgs, ids, err := MessagesWithIDs(lines)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"", "", "d"} // the summary and the bridge are synthetic
		if len(msgs) != len(want) || !reflect.DeepEqual(ids, want) {
			t.Fatalf("ids = %v for %d messages, want %v", ids, len(msgs), want)
		}
		if msgs[0].Content != compact.SummaryPrefix+"the summary" || msgs[2].Content != "new" {
			t.Fatalf("messages = %+v", msgs)
		}
		// An error decoding is reported with no IDs handed out.
		bad := append(append([]Line(nil), lines...), Line{V: Version, Type: TypeMessage, ID: "f", Data: []byte("not a message")})
		if _, ids, err := MessagesWithIDs(bad); err == nil || ids != nil {
			t.Errorf("decode error: ids = %v, err = %v", ids, err)
		}
	})
}
