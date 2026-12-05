package compact

import "github.com/edunavata/torno/internal/llm"

// DefaultThreshold is the fraction of the context window at which compaction
// starts.
const DefaultThreshold = 0.80

// KeepTokens is the token budget of the recent window kept whole next to the
// summary.
const KeepTokens = 15000

// ShouldCompact reports whether tokens have reached threshold of the model's
// context window. A non-positive window or threshold never compacts.
func ShouldCompact(tokens, window int, threshold float64) bool {
	if window <= 0 || threshold <= 0 {
		return false
	}
	return tokens >= int(float64(window)*threshold)
}

// Split returns the oldest prefix of msgs to summarize and the recent suffix to
// keep whole. It walks backwards from the newest message, adding messages while
// their estimated total stays within keep, so recent is the longest suffix that
// fits.
//
// A tool group is never split: when the cut would separate an assistant message
// with ToolCalls from the tool messages that answer it, the boundary moves
// earlier to take the whole group. If the newest group alone exceeds keep,
// recent is that group. When everything fits, older is nil.
//
// Both results are subslices of msgs: no copy is made and msgs is never
// modified.
func Split(msgs []llm.Message, keep int) (older, recent []llm.Message) {
	if len(msgs) == 0 {
		return nil, nil
	}

	start := len(msgs)
	tokens := 0
	for i := len(msgs) - 1; i >= 0; i-- {
		t := Estimate(msgs[i:i+1], "", nil)
		if tokens+t > keep {
			break
		}
		tokens += t
		start = i
	}
	if start == len(msgs) {
		// The newest group alone does not fit: it is still what recent keeps.
		start = groupStart(msgs, len(msgs)-1)
	} else {
		start = groupStart(msgs, start)
	}
	if start == 0 {
		return nil, msgs
	}
	return msgs[:start], msgs[start:]
}

// groupStart returns the index of the first message of the tool group that ends
// at i. An assistant message with ToolCalls and the run of tool messages that
// answer it form one group; every other message is a group of its own.
func groupStart(msgs []llm.Message, i int) int {
	if msgs[i].Role != llm.RoleTool {
		return i
	}
	for i > 0 && msgs[i-1].Role == llm.RoleTool {
		i--
	}
	if i > 0 && msgs[i-1].Role == llm.RoleAssistant && len(msgs[i-1].ToolCalls) > 0 {
		i--
	}
	return i
}
