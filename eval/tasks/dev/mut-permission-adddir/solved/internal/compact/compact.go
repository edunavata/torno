// Package compact measures how full a model's context window is.
package compact

import (
	"unicode/utf8"

	"github.com/edunavata/torno/internal/llm"
)

// runesPerToken is the character to token ratio used for estimates.
const runesPerToken = 4

// Estimate returns a token estimate for one request: the message content, the
// tool-call arguments, the system prompt and the tool specs, at four runes per
// token. It is a rough figure for material not yet measured by the provider.
func Estimate(msgs []llm.Message, system string, tools []llm.ToolSpec) int {
	runes := utf8.RuneCountInString(system)
	for _, t := range tools {
		runes += utf8.RuneCountInString(t.Name)
		runes += utf8.RuneCountInString(t.Description)
		runes += utf8.RuneCount(t.Schema)
	}
	for _, m := range msgs {
		runes += utf8.RuneCountInString(m.Content)
		for _, c := range m.ToolCalls {
			runes += utf8.RuneCount(c.Input)
		}
	}
	return runes / runesPerToken
}

// Tracker measures the size of a request against the exact prompt_tokens of
// the last response. Everything up to the messages that response was computed
// from is exact; only what was appended afterwards is estimated.
//
// The zero Tracker estimates the whole request.
type Tracker struct {
	base  int  // prompt_tokens of the last response
	seen  int  // messages the last response was computed from
	known bool // a response has been observed
}

// Observe records the usage of a response computed from msgs and resets the
// baseline. Call it as soon as the response is received, with the messages that
// were sent. A response that reports no input tokens measures nothing, so it
// leaves the previous baseline alone instead of replacing it with zero.
func (t *Tracker) Observe(u llm.Usage, msgs []llm.Message) {
	if u.InputTokens == 0 {
		return
	}
	t.base, t.seen, t.known = u.InputTokens, len(msgs), true
}

// Tokens estimates the request built from msgs, system and tools. Before the
// first Observe, and whenever msgs is shorter than the observed baseline (a
// compaction replaced the history), it estimates everything.
func (t *Tracker) Tokens(msgs []llm.Message, system string, tools []llm.ToolSpec) int {
	if !t.known || t.seen > len(msgs) {
		return Estimate(msgs, system, tools)
	}
	// The system prompt and the tool specs are unchanged since the response, so
	// they are already counted in base.
	return t.base + Estimate(msgs[t.seen:], "", nil)
}
