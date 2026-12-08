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
- Use the tools to explore: glob to find files, grep to search. For files over 200 lines or unfamiliar packages, call outline first and then read with symbol (or offset/limit) instead of reading the whole file.
- Change files with the edit and write tools, not with bash redirects, sed -i or scripts, even where bash is allowed to write. If a bash call is denied or hits the sandbox, do not retry the same change through another command.
- Read a file with the read tool before editing it; reading it through bash does not count.
- Be concise: answer directly, no preamble or recap.
- If a tool fails, read the error and try a different approach. If the call was denied or hit the sandbox, do not retry the same intent through another command: adapt the plan or say in your answer what you could not do.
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

// permissionNote is the line of the workspace note that states the permission
// profile (permission.Mode as a string), so the model knows before its first
// tool call what the profile lets it do instead of losing a turn on a denial.
// Each line says only what the profile really does in a headless (-p) run,
// where a call that asks is denied (internal/ui/headless): plan is read-only,
// ask needs an approval nobody can give, edit runs edits and sandboxed bash
// when the run auto-allows it (see editNoteBashAsks). The plan line is a
// directive as well as a description: the profile denies every call that is not
// read-only, and its bash runs in a read-only sandbox.
var permissionNote = map[string]string{
	"plan": "Permission profile: plan (read-only). Do not write or edit files or run commands that change state; give the result in your reply.",
	"ask": "Permission profile: ask. Read-only calls inside the working directory run; edits, writes and other bash commands " +
		"need your user's approval, which a -p run cannot give, so they are denied: put the intended change in your reply instead.",
	"edit": editNote,
}

// editNote is the line of profile edit when the run auto-allows bash in its
// sandbox: the sandbox is the barrier, so a bash call runs without asking
// unless a deny or ask rule matches it, and the working directory and the
// scratch /tmp are writable from it.
const editNote = "Permission profile: edit. File edits in the working directory are allowed (protected paths such as .git/ ask); " +
	"bash runs in the sandbox without asking and may write inside the working directory and /tmp."

// editNoteBashAsks is the line of profile edit when the run does not
// auto-allow bash in its sandbox (sandbox off, or sandbox_network = true):
// internal/permission then decides a bash call with the ask profile's rules,
// and in a -p run an ask is a denial.
const editNoteBashAsks = "Permission profile: edit. File edits in the working directory are allowed (protected paths such as .git/ ask); " +
	"bash commands other than read-only ones need approval, which a -p run cannot give, so they are denied."

// maxNetworkNote is how many network_allow entries NetworkNote lists.
const maxNetworkNote = 10

// NetworkNote is the line a run with the egress proxy adds to the workspace
// note, after the permission line: the network is limited to the allowlisted
// HTTPS hosts. entries are the network_allow entries as the user wrote them; at
// most maxNetworkNote are listed. A project file may narrow the list, so the
// entries are an upper bound; a refused destination gets 403.
func NetworkNote(entries []string) string {
	shown := entries[:min(len(entries), maxNetworkNote)]
	note := "\nNetwork: limited to allowlisted HTTPS hosts through a proxy (HTTPS_PROXY is set); other destinations are refused with 403. Allowed: " +
		strings.Join(shown, ", ")
	if n := len(entries) - len(shown); n > 0 {
		note += fmt.Sprintf(" (and %d more)", n)
	}
	return note
}

// WorkspaceNote is the note that opens the first user message of a session in
// cwd. It names the working directory and the permission profile, which are
// per-session data: they must stay out of the system prompt the provider
// caches, or two sessions in the same directory would not send the very same
// one. profile is the permission profile the run resolved ("plan", "ask" or
// "edit"; an unknown one adds no line). scratch says /tmp is the private
// scratch directory of the session. autoBash is the run's sandbox flag, the
// value internal/permission auto-allows a sandboxed bash call with
// (permission.New's sandboxed): set when bash runs in a sandbox whose network
// is off. Together with the profile it is permission's own condition, so only
// the edit line reads it: bash runs without asking there only when it is set,
// and plan and ask state the same thing either way. readDirs are the --add-dir
// directories the run may read. An empty cwd has no note.
func WorkspaceNote(cwd, profile string, scratch, autoBash bool, readDirs ...string) string {
	if cwd == "" {
		return ""
	}
	line := permissionNote[profile]
	if profile == "edit" && !autoBash {
		line = editNoteBashAsks
	}
	note := "Working directory: " + cwd
	if line != "" {
		note += "\n" + line
	}
	if scratch {
		note += "\n" + scratchNote
	}
	if len(readDirs) > 0 {
		note += "\nRead-only directories (read, glob, grep and read-only bash only; no edits): " +
			strings.Join(readDirs, ", ")
	}
	return note
}
