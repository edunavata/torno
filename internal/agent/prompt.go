package agent

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/edunavata/torno/internal/tool"
)

// systemPrompt is fixed text (no date or time) so the provider can cache the prefix.
const systemPrompt = `You are torno, a coding agent working in the user's repository from a terminal.

Environment:
- Working directory: %s
- OS: %s
- Tools: %s

Rules:
- Read the relevant code before answering questions about it. Never guess file contents.
- Use the tools to explore: glob to find files, grep to search, read to open them.
- Be concise: answer directly, no preamble or recap.
- If a tool fails, read the error and try a different approach.
- Stop once the task is answered.`

// SystemPrompt returns the system prompt for a session in cwd with the given tools.
// instr (AGENTS.md text, may be empty) goes last so the fixed prefix stays cacheable.
func SystemPrompt(cwd string, tools *tool.Registry, instr string) string {
	var names []string
	for _, s := range tools.Specs() {
		names = append(names, s.Name)
	}
	p := fmt.Sprintf(systemPrompt, cwd, runtime.GOOS, strings.Join(names, ", "))
	if instr != "" {
		p += "\n\nProject instructions (the closest file takes precedence; the user's message overrides them):\n\n" + instr
	}
	return p
}
