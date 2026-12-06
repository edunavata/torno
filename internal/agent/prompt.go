package agent

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/edunavata/torno/internal/tool"
)

// systemPrompt is fixed text (no date, no working directory, no session id) so
// the provider can cache system+tools byte-for-byte across turns and sessions.
const systemPrompt = `You are torno, a coding agent working in the user's repository from a terminal.

Environment:
- OS: %s
- Tools: %s

Rules:
- Read the relevant code before answering questions about it. Never guess file contents.
- Use the tools to explore: glob to find files, grep to search, read to open them.
- Be concise: answer directly, no preamble or recap.
- If a tool fails, read the error and try a different approach.
- Stop once the task is answered.`

// workspaceSep separates the cacheable prefix of the prompt SystemPrompt
// returns (fixed text, the OS and the tool list) from the workspace note that
// opens the first user message. The agent splits them apart: only the prefix is
// sent as `system`, because the provider caches system+tools and any per-session
// value in it would miss the cache on every turn and every session.
const workspaceSep = "\n\n<!--workspace-->\n\n"

// SystemPrompt returns the prompt of a session in cwd with the given tools: the
// cacheable prefix first, then the workspace note that carries the per-session
// context the prefix must not have (see workspaceSep). instr (AGENTS.md text,
// may be empty) goes last inside the prefix, so the fixed part stays cacheable.
func SystemPrompt(cwd string, tools *tool.Registry, instr string) string {
	var names []string
	for _, s := range tools.Specs() {
		names = append(names, s.Name)
	}
	p := fmt.Sprintf(systemPrompt, runtime.GOOS, strings.Join(names, ", "))
	if instr != "" {
		p += "\n\nProject instructions (the closest file takes precedence; the user's message overrides them):\n\n" + instr
	}
	if cwd == "" {
		return p
	}
	return p + workspaceSep + workspace(cwd)
}

// workspace is the note that opens the first user message of a session. It
// names the working directory, which is per-session data: it must stay out of
// the cacheable prefix so two sessions in the same directory send the very same
// system prompt.
func workspace(cwd string) string {
	return "Working directory: " + cwd
}

// splitWorkspace separates the cacheable prefix of the prompt SystemPrompt
// returned from its workspace note. A prompt without a note is returned as it
// is, so a caller that wrote its own system prompt is sent unchanged.
func splitWorkspace(p string) (prefix, note string) {
	i := strings.LastIndex(p, workspaceSep)
	if i < 0 {
		return p, ""
	}
	return p[:i], p[i+len(workspaceSep):]
}
