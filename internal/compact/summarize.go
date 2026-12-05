package compact

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/edunavata/torno/internal/llm"
)

// SummaryPrefix starts the user message that replaces a summarized part of the
// history, so the model can tell a summary from a normal user turn.
const SummaryPrefix = "Summary of the conversation so far:\n\n"

// summaryPrompt asks for the five sections the replacement message must carry.
// The conversation is summarized, not continued: no new facts are wanted.
const summaryPrompt = `Summarize the conversation above for another agent that will continue the work without reading it.

Use exactly these sections, in this order, and leave out only the ones with nothing to say:

## Goal
What the user is trying to achieve, in one or two sentences.

## Decisions
Choices made so far and the reason for each.

## Done
Work already completed.

## Remaining
Work still pending.

## Files touched
Paths of the files read, created or modified.

Be concise and factual: use only what the conversation contains, and add no new facts, plans or opinions.`

// Summarize asks the model for a summary of older, the part of the history
// that is being dropped. The history is sent through TrimOldToolOutputs, so
// old tool results are markers, followed by one user message with
// summaryPrompt; the request carries no tools.
//
// It reads the stream to EOF, adds up the text of every chunk and returns the
// last usage reported. An empty summary is an error, and a provider failure is
// returned as it came: this call has no retries of its own.
func Summarize(ctx context.Context, p llm.Provider, model string, older []llm.Message) (string, llm.Usage, error) {
	msgs := append(TrimOldToolOutputs(older), llm.Message{Role: llm.RoleUser, Content: summaryPrompt})

	s, err := p.Stream(ctx, llm.Request{Model: model, Messages: msgs})
	if err != nil {
		return "", llm.Usage{}, err
	}
	defer s.Close()

	var (
		text  string
		usage llm.Usage
	)
	for {
		c, err := s.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", usage, err
		}
		text += c.Text
		if c.Usage != nil {
			usage = *c.Usage
		}
	}
	if strings.TrimSpace(text) == "" {
		return "", usage, errors.New("compact: model returned an empty summary")
	}
	return text, usage, nil
}

// Replace builds the history that follows a compaction: one user message with
// SummaryPrefix and the summary, then recent. When recent opens with a user
// message, a synthetic assistant message is inserted between them so roles
// alternate and no two user turns are adjacent.
//
// The result is a new slice; recent is never modified.
func Replace(summary string, recent []llm.Message) []llm.Message {
	out := make([]llm.Message, 0, len(recent)+2)
	out = append(out, llm.Message{Role: llm.RoleUser, Content: SummaryPrefix + summary})
	if len(recent) > 0 && recent[0].Role == llm.RoleUser {
		out = append(out, llm.Message{Role: llm.RoleAssistant, Content: "[ok]"})
	}
	return append(out, recent...)
}
