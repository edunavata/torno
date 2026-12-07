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
- Use the tools to explore: glob to find files, grep to search. For files over ~150 lines or unfamiliar packages, call outline first and then read with symbol (or offset/limit) instead of reading the whole file.
- Change files only with the edit and write tools; bash cannot write files (no redirects, sed -i, python, cat > f).
- Read a file with the read tool before editing it; reading it through bash does not count.
- Be concise: answer directly, no preamble or recap.
- If a tool fails, read the error and try a different approach.
- Stop once the task is answered.`

// SystemPrompt returns the prompt of a session that uses the given tools: the
// fixed text, the OS and the tool list, with instr (AGENTS.md text, may be
// empty) last. It carries no per-session value, so the provider caches
// system+tools byte-for-byte across turns and sessions; the working directory
// opens the first user message instead (see WorkspaceNote).
func SystemPrompt(tools *tool.Registry, instr string) string {
	var names []string
	for _, s := range tools.Specs() {
		names = append(names, s.Name)
	}
	p := fmt.Sprintf(systemPrompt, runtime.GOOS, strings.Join(names, ", "))
	if instr != "" {
		p += "\n\nProject instructions (the closest file takes precedence; the user's message overrides them):\n\n" + instr
	}
	return p
}

// scratchNote is the line of the workspace note about /tmp when it is the
// session's scratch directory.
const scratchNote = "/tmp is a private scratch directory for this session, shared by the file tools and bash, deleted when the session ends."

// WorkspaceNote is the note that opens the first user message of a session in
// cwd. It names the working directory, which is per-session data: it must stay
// out of the system prompt the provider caches, or two sessions in the same
// directory would not send the very same one. scratch says /tmp is the private
// scratch directory of the session. readDirs are the --add-dir directories the
// run may read. An empty cwd has no note.
func WorkspaceNote(cwd string, scratch bool, readDirs ...string) string {
	if cwd == "" {
		return ""
	}
	note := "Working directory: " + cwd
	if scratch {
		note += "\n" + scratchNote
	}
	if len(readDirs) > 0 {
		note += "\nRead-only directories (read, glob, grep and read-only bash only; no edits): " +
			strings.Join(readDirs, ", ")
	}
	return note
}
