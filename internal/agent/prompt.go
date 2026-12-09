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

// scratchLine is the line of the workspace note about /tmp, chosen by the
// profile and the sandbox flag: it says who may really write the session
// scratch directory, and never claims a write the profile (or a -p run) denies.
// An unknown profile gets the ask line, the most restrictive one.
func scratchLine(profile string, autoBash bool) string {
	switch {
	case profile == "edit" && autoBash:
		return scratchSharedNote
	case profile == "edit":
		return scratchEditNote
	case profile == "plan":
		return scratchPlanNote
	}
	return scratchAskNote
}

// scratchSharedNote is the scratch line of profile edit when the run
// auto-allows bash in its sandbox: the sandbox binds the session scratch
// directory at /tmp and the file tools map into it, so bash and the tools share
// it and both may write there.
const scratchSharedNote = "/tmp is a private scratch directory for this session, shared by the file tools and bash, deleted when the session ends."

// scratchAskNote is the scratch line of profile ask: a write there (or anywhere
// else) needs the user's approval, which a -p run cannot give, so neither the
// file tools nor bash writes it.
const scratchAskNote = "/tmp is a private scratch directory for the file tools (write needs approval in ask); bash cannot write there."

// scratchPlanNote is the scratch line of profile plan: the profile denies the
// file tools' writes, so they cannot write the scratch directory, but it does
// not deny bash a write there: in the plan sandbox /tmp stays a writable tmpfs
// (the read-only mount covers the working directory) while the plan line
// already forbids commands that change state. The line says both, so it claims
// no write that happens and no denial that does not.
const scratchPlanNote = "/tmp is a private scratch directory for this session; in plan bash may write there, the file tools may not, and nothing else is writable."

// scratchEditNote is the scratch line of profile edit when the run does not
// auto-allow bash in its sandbox: the file tools still write the scratch
// directory (it maps inside the working directory), but bash falls back to the
// ask profile's rules, and a -p run denies its writes.
const scratchEditNote = "/tmp is a private scratch directory for the file tools; bash cannot write there."

// processNote is the line of the workspace note of a run whose bash runs in the
// sandbox: bubblewrap unshares the PID namespace (--unshare-all), so the
// processes outside it, the user's other programs and their logs, are invisible
// to bash, and a command that searches for them (pgrep, ps) finds nothing. That
// used to cost the model turns before it asked the user (T269). WorkspaceNote
// adds it with autoBash, the same flag the scratch and network lines read; a run
// without the sandbox adds no line, because there bash sees every process of the
// user.
const processNote = "bash runs in its own process namespace: processes outside the sandbox (the user's other programs, their logs and output) are not visible; ask the user for paths or output instead of searching for them."

// permissionNote is the line of the workspace note that states the permission
// profile (permission.Mode as a string), so the model knows before its first
// tool call what the profile lets it do instead of losing a turn on a denial.
// Each line says only what the profile really does in a headless (-p) run,
// where a call that asks is denied (internal/ui/headless): plan is read-only,
// ask runs read-only calls alone and denies every build, test, write and
// network access, edit runs edits and sandboxed bash when the run auto-allows
// it (see editNoteBashAsks). The plan line is a directive as well as a
// description: the profile denies every call that is not read-only, and its
// bash runs in a read-only sandbox.
var permissionNote = map[string]string{
	"plan": "Permission profile: plan (read-only). Do not write or edit files or run commands that change state; give the result in your reply.",
	"ask": "Permission profile: ask. In -p only read-only calls run: the read, glob and grep tools and read-only commands " +
		"(ls, cat, grep, git log/status/diff and similar). Edits, writes, builds and tests (go test, go vet, make) and network " +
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

// maxNetworkNote is how many network_allow entries networkNote lists.
const maxNetworkNote = 10

// networkNote is the network line a run with the egress proxy adds to the
// workspace note, after the permission line: the network is limited to the
// allowlisted HTTPS hosts. entries are the network_allow entries as the user
// wrote them; at most maxNetworkNote are listed. A project file may narrow the
// list, so the entries are an upper bound; a refused destination gets 403.
// WorkspaceNote adds it only where bash can really use it.
func networkNote(entries []string) string {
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
// "edit"; an unknown one adds no profile line). scratch says the session has
// the private scratch directory /tmp. autoBash is the run's sandbox flag, the
// value internal/permission auto-allows a sandboxed bash call with
// (permission.New's sandboxed): set when bash runs in a sandbox whose network
// is off, and with it bash has its own process namespace (processNote). Together
// with the profile it is permission's own condition, so the scratch, process and
// network lines read it: only profile edit with it lets bash write in the
// sandbox and reach the egress proxy, while plan and ask state the same thing
// either way. network are the network_allow entries when the egress proxy
// is active, nil otherwise: the network line is added only where bash can
// really reach it, so the model is never handed an allowlist the run cannot
// use. readDirs are the --add-dir directories the run may read. An empty cwd
// has no note.
func WorkspaceNote(cwd, profile string, scratch, autoBash bool, network []string, readDirs ...string) string {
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
		note += "\n" + scratchLine(profile, autoBash)
	}
	// The process namespace is a property of the sandbox, not of the profile:
	// wherever bash runs in it, the host processes are invisible to it.
	if autoBash {
		note += "\n" + processNote
	}
	// Plan never gets the egress proxy (D-065) and in ask a -p run denies bash,
	// so only profile edit with the sandbox that auto-allows bash can reach the
	// allowlist; listing it anywhere else would be a promise the run cannot keep.
	if profile == "edit" && autoBash && len(network) > 0 {
		note += networkNote(network)
	}
	if len(readDirs) > 0 {
		note += "\nRead-only directories (read, glob, grep and read-only bash only; no edits): " +
			strings.Join(readDirs, ", ")
	}
	return note
}
