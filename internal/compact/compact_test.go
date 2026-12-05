package compact

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/edunavata/torno/internal/llm"
)

func TestEstimate(t *testing.T) {
	toolInput := json.RawMessage(`{"q":"` + strings.Repeat("x", 32) + `"}`) // 40 runes
	tests := []struct {
		name   string
		msgs   []llm.Message
		system string
		tools  []llm.ToolSpec
		want   int
	}{
		{"empty", nil, "", nil, 0},
		{"ascii content", []llm.Message{{Role: llm.RoleUser, Content: strings.Repeat("a", 400)}}, "", nil, 100},
		{"multi-byte counts runes", []llm.Message{{Content: strings.Repeat("ñ", 400)}}, "", nil, 100},
		{"partial token rounds down", []llm.Message{{Content: "abc"}}, "", nil, 0},
		{"message sum", []llm.Message{
			{Role: llm.RoleAssistant, Content: "abcdefgh"},
			{Role: llm.RoleTool, Content: "ijklmnop"},
		}, "", nil, 4},
		{"tool call arguments", []llm.Message{{
			Role: llm.RoleAssistant,
			ToolCalls: []llm.ToolCall{
				{ID: strings.Repeat("i", 100), Name: strings.Repeat("n", 100), Input: toolInput},
			},
		}}, "", nil, 10},
		{"system and specs", nil,
			strings.Repeat("s", 40),
			[]llm.ToolSpec{{
				Name:        strings.Repeat("n", 4),
				Description: strings.Repeat("d", 16),
				Schema:      json.RawMessage(strings.Repeat("z", 20)),
			}},
			20},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Estimate(tt.msgs, tt.system, tt.tools); got != tt.want {
				t.Fatalf("Estimate = %d, want %d", got, tt.want)
			}
		})
	}
}

// TestObserveIgnoresZeroUsage: a response that reports no prompt tokens carries
// no measurement, so it must not replace a real baseline with zero.
func TestObserveIgnoresZeroUsage(t *testing.T) {
	system := strings.Repeat("s", 40)
	tools := []llm.ToolSpec{{Name: "read", Description: strings.Repeat("d", 36)}}
	first := []llm.Message{{Role: llm.RoleUser, Content: strings.Repeat("a", 400)}}
	tail := append(append([]llm.Message(nil), first...), llm.Message{Role: llm.RoleUser, Content: strings.Repeat("b", 40)})

	var tr Tracker
	// Without a baseline the whole request is estimated.
	tr.Observe(llm.Usage{}, first)
	if got, want := tr.Tokens(first, system, tools), 10+10+100; got != want {
		t.Errorf("Tokens after a zero usage = %d, want the full estimate %d", got, want)
	}

	// A real baseline survives a later response without usage.
	tr.Observe(llm.Usage{InputTokens: 1000}, first)
	tr.Observe(llm.Usage{}, first)
	if got, want := tr.Tokens(tail, system, tools), 1000+10; got != want {
		t.Errorf("Tokens = %d, want %d (a zero usage must not reset the baseline)", got, want)
	}
}

func TestTracker(t *testing.T) {
	msg := func(content string) llm.Message { return llm.Message{Role: llm.RoleUser, Content: content} }
	msgs := func(contents ...string) []llm.Message {
		out := make([]llm.Message, 0, len(contents))
		for _, c := range contents {
			out = append(out, msg(c))
		}
		return out
	}
	// 10 tokens each, so they are distinguishable from the message contents.
	system := strings.Repeat("s", 40)
	tools := []llm.ToolSpec{{Name: "read", Description: strings.Repeat("d", 36)}}

	tests := []struct {
		name string
		want int
		run  func(*Tracker) int
	}{
		{
			name: "no usage yet estimates everything",
			want: 10 + 10 + 100,
			run: func(tr *Tracker) int {
				return tr.Tokens(msgs(strings.Repeat("a", 400)), system, tools)
			},
		},
		{
			name: "usage replaces the baseline",
			want: 1000 + 10,
			run: func(tr *Tracker) int {
				first := msgs(strings.Repeat("a", 400))
				tr.Observe(llm.Usage{InputTokens: 1000}, first)
				all := append(append([]llm.Message(nil), first...), msg(strings.Repeat("b", 40)))
				return tr.Tokens(all, system, tools)
			},
		},
		{
			name: "unchanged history is the baseline",
			want: 800,
			run: func(tr *Tracker) int {
				first := msgs(strings.Repeat("a", 400), strings.Repeat("b", 400))
				tr.Observe(llm.Usage{InputTokens: 800}, first)
				return tr.Tokens(first, system, tools)
			},
		},
		{
			name: "a new usage resets the baseline",
			want: 900 + 10,
			run: func(tr *Tracker) int {
				tr.Observe(llm.Usage{InputTokens: 500}, msgs(strings.Repeat("a", 400)))
				if got := tr.Tokens(msgs(strings.Repeat("a", 400), strings.Repeat("b", 400)), system, tools); got != 500+100 {
					t.Fatalf("before reset Tokens = %d, want %d", got, 500+100)
				}
				second := msgs(strings.Repeat("a", 400), strings.Repeat("b", 400), strings.Repeat("c", 400))
				tr.Observe(llm.Usage{InputTokens: 900}, second)
				all := append(append([]llm.Message(nil), second...), msg(strings.Repeat("d", 40)))
				return tr.Tokens(all, system, tools)
			},
		},
		{
			name: "history shorter than the baseline estimates everything",
			want: 10 + 10 + 10,
			run: func(tr *Tracker) int {
				tr.Observe(llm.Usage{InputTokens: 900}, msgs("a", "b", "c"))
				return tr.Tokens(msgs(strings.Repeat("d", 40)), system, tools)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var tr Tracker
			if got := tt.run(&tr); got != tt.want {
				t.Fatalf("Tokens = %d, want %d", got, tt.want)
			}
		})
	}
}
