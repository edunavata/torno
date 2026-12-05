// Package compact measures the context and summarizes conversation near the limit.
package compact

import "github.com/edunavata/torno/internal/llm"

// TrimmedToolOutput is what a trimmed tool result holds. The marker has no
// information the summarizer needs, so old tool outputs are dropped whole.
const TrimmedToolOutput = "[output trimmed]"

// TrimOldToolOutputs returns the copy of older that is sent to the summarizer:
// every tool result is replaced by exactly TrimmedToolOutput, with role and
// ToolCallID unchanged so each tool call stays paired with its result. All
// other messages are kept as they are.
//
// The input is never modified: older may share its backing array with the
// recent window, which reaches the summarizer untouched.
func TrimOldToolOutputs(older []llm.Message) []llm.Message {
	out := make([]llm.Message, len(older))
	copy(out, older)
	for i := range out {
		if out[i].Role == llm.RoleTool {
			out[i].Content = TrimmedToolOutput
		}
	}
	return out
}
