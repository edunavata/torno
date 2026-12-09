# Prompt audit (T227)

Read-only audit of every text the model sees, at main 3e5db3f. Nothing in the code was changed. Line numbers are of that commit.

Sources of truth: the code first, then docs/decisions.md (D-030, D-032, D-036, D-052, D-057, D-059, D-060 to D-065, D-069). Outside guidance:
- Anthropic, "Writing effective tools for agents": https://www.anthropic.com/engineering/writing-tools-for-agents (describe tools like onboarding a new hire; unambiguous parameter names; high-signal output; truncation that points to a narrower call; actionable errors, not opaque ones; measure description changes with evals).
- OpenAI, Codex prompting guide: https://developers.openai.com/cookbook/examples/gpt-5/codex_prompting_guide (steer to dedicated tools over raw shell; tool output about 10k tokens, head and tail; batch reads in parallel; over-prompting makes the model stop early; match wrapper tools to familiar names).

Classes: FALSE (the text states something the code does not do), CONTRADICTION (two texts disagree), IMPROVEMENT (true but weak; to be measured later, no replacement proposed). Counts: 7 FALSE, 8 CONTRADICTION, 19 IMPROVEMENT.

## Findings

| id | file:line | quote | class | evidence |
| --- | --- | --- | --- | --- |
| F1 | internal/agent/prompt.go:22 | "bash cannot write files (no redirects, sed -i, python, cat > f)" | FALSE | In `edit` with the sandbox on and network off, `autoBash` (internal/permission/permission.go:316) is true and `checkBashSandboxed` allows every subcommand unless a deny/ask rule matches; the cwd is bind-mounted writable. D-030 table: edit bash "runs without asking", cwd writable. Edu's `touch x.txt` test with glm-5.3-flash. Only true with sandbox off or `sandbox_network = true` (editNoteBashAsks, prompt.go:75), in plan (read-only root) and in ask. The same prompt carries editNote (prompt.go:68) saying "bash runs in the sandbox without asking", so the model reads both. fixed (T228). |
| F2 | scripts/run-task.sh:372 (preamble) | "bash cannot write files (no cat >, printf >, sed -i, python3, cp), so those calls are denied" | FALSE | run-task passes `--permission-mode edit` and no `--allow` (run-task.sh:225, comment at 222-224 cites D-030): with bwrap those calls are auto-allowed and succeed. "Denied" is only true without the sandbox. Same root cause as F1. fixed (T228). |
| F3 | scripts/run-task.sh:372 | "`go run`, `go generate` and `go tool` are not allowed" | FALSE | That held under D-029-era per-subcommand allow rules (D-044 text: "`go run`, `go generate` and `go tool` ask and -p denies them"). D-030 deleted those rules; there is no default deny/ask rule in cmd/ or internal/config, so in edit+sandbox they run. The sentence is now a policy wish stated as a fact. fixed (T228). |
| F4 | internal/ui/headless/headless.go:65 | "use the read, glob and grep tools to look at files and the edit and write tools to change them." (hint for every non-plan profile) | FALSE | In profile `ask` edit and write ask (D-030 table), so in -p they are denied; the hint sends the model to tools that are denied too. The code comment at headless.go:68-70 says ask shares the hint. D-032 requires "names only the tools that work in that profile". fixed (T228). |
| F5 | cmd/torno/main.go:694 -> internal/tool/builtin/bash.go:129 | "sandbox: this command hit the edit sandbox limit (writable: /repo; network: off)" | FALSE | `info.Writable = []string{root}` only. The per-session scratch /tmp is also writable (D-052, scratchNote prompt.go:47) and so is the torno Go module cache in proxy mode (D-066). In plan the list is empty: "(writable: ; network: off)", although /tmp is writable (D-030 table). The note tells the model the writable set is smaller than it is. fixed (T228). |
| F6 | internal/agent/prompt.go:47,60,88 | scratch "/tmp is a private scratch directory for this session, shared by the file tools and bash"; ask "Read-only calls inside the working directory run"; NetworkNote "Allowed: github.com, ..." | FALSE | An `ask -p` run: a write to /tmp needs approval and -p denies it, so the scratch directory is not shared with bash (the model was told elsewhere that `go test` and `go vet` are read-only and ran them, and ask denies those too); the allowlist is unreachable because ask denies bash as well, and plan never gets the egress proxy (D-065). Now the scratch line depends on the profile and autoBash (plan gets its own, saying the profile denies writes; it does not claim bash cannot write, because the plan sandbox keeps /tmp a writable tmpfs), the network line appears only for edit with auto-allowed bash and the proxy active, and the ask line names the read-only commands that run and the builds, tests, writes and network that -p denies. fixed (T235). |
| F7 | internal/agent/prompt.go:182 (WorkspaceNote) | (absent) | FALSE | The note described the sandbox through its scratch, permission and network lines and said nothing about its PID namespace, so the model assumed the host processes were visible: asked where the log of a running torno-eval was, Codex read `ps aux`; pgrep found nothing and ps failed, and two turns went on discovering that (Edu, 2026-12-09). The isolation is intended (`--unshare-all`, internal/shell/bwrap_linux.go:168) and stays. The note now adds one line wherever bash runs in the sandbox, that is when `autoBash` is true, and no line when there is no sandbox: "bash runs in its own process namespace: processes outside the sandbox (the user's other programs, their logs and output) are not visible; ask the user for paths or output instead of searching for them." fixed (T269). |
| C1 | prompt.go:21 vs run-task.sh:372 | "files over ~150 lines" vs "files longer than 200 lines" | CONTRADICTION | Two thresholds for the same rule reach the model together in every run-task run (the preamble is the first user text, the system prompt is first). No data picks either number. fixed (T228). |
| C2 | internal/tool/builtin/filestate.go:58,60 | "has not been read in this session; read it before changing it\nCurrent content (now marked as read; retry the change without reading it again):" | CONTRADICTION | One message tells the model to read first and, two lines later, not to read again. The code does mark the file read (filestate.go:55) so the second sentence is the true one. fixed (T228). |
| C3 | prompt.go:25 vs headless.go:61, bash.go:131 | "If a tool fails, read the error and try a different approach." | CONTRADICTION | Denials say "do not retry it or an equivalent bash command" and the sandbox note says "Do not retry the same intent through another command" (D-032: do not route around the block). The generic rule invites exactly that. fixed (T228). |
| C4 | headless.go:65 vs permission.go:570 | `protected path (.git/x): only a human can change it; allow rules do not apply` + " ... use ... the edit and write tools to change them." | CONTRADICTION | A denied edit/write on a protected path is followed by a hint to use edit/write. Protected paths: .git, .torno, .claude, AGENTS.md, CLAUDE.md, .envrc, .github/workflows, .vscode (permission.go:641). fixed (T228). |
| C5 | permission.go:620 vs headless.go:61 | "do not retry through bash, ask the user" + " Nobody can approve this call (-p mode)" | CONTRADICTION | In -p there is no user to ask; the reason and the hint disagree in the same string. Also "ask the user" is useless to a model whose final text is the only channel. fixed (T228). |
| C6 | AGENTS.md:44 vs run-task.sh:372 | "Run: `go run ./cmd/torno -p "task"`" | CONTRADICTION | AGENTS.md is injected in every torno run (instructions.Load); the preamble forbids `go run`. Also AGENTS.md:21 "Only edit files and run `make check`" vs AGENTS.md:42 (single `go test`) and preamble "verify with `go test`". not applied in code: AGENTS.md is a protected path, the lead edits it (T228). |
| C7 | AGENTS.md:22 vs run-task.sh:372 | "ONE `type(scope): summary (Tn)` line" vs "one line `commit: <conventional commit message> (TN)`" | CONTRADICTION | Two formats for the last line (the `commit:` prefix is the one scripts parse). the run-task side keeps it, fixed (T228); AGENTS.md is the lead's edit. |
| C8 | internal/instructions/instructions.go:44 vs prompt.go:13-14,32 | `# AGENTS.md (/abs/path/AGENTS.md)` header vs "fixed text (no date, no working directory, no session id)" | CONTRADICTION | The header embeds the absolute path of each AGENTS.md, so the system prompt carries the working directory (a worktree such as ../torno-t227 differs per task) and $HOME. It breaks the byte-stable claim the prompt and cache design rely on (see cache notes). fixed (T228). |
| I1 | internal/agent/stream.go:117-119 | note is skipped "when msgs[0] starts with the summary prefix" | IMPROVEMENT | After the first compaction the workspace note (cwd, profile, /tmp, network, read-only dirs) is gone for the rest of the session; the model can again lose turns on denials. Highest value item. |
| I2 | prompt.go:68-75, 86-92 | (absent) | IMPROVEMENT | When the sandbox has no network and no proxy, nothing says "no network"; the model learns it from a failed `curl`/`go get` plus the D-032 line. D-065 rejected silence for the proxy case on the same reasoning. run-task's preamble says it, a plain `torno -p` run does not. |
| I3 | prompt.go:68,75 | "protected paths such as .git/ ask" | IMPROVEMENT | In -p "ask" means denied; list is 8 entries (AGENTS.md and .github/workflows are common edit targets). |
| I4 | glob.go:43, grep.go:46; glob.go:95 (no `--hidden`), grep.go:100 | "Skips .git" / "Skips .git and binary files" | IMPROVEMENT | With rg installed both honour .gitignore and skip dotfiles/dot-dirs (`.github/workflows/*.yml` returns "no files matched"); the pure-Go fallback (grep.go:26-27, glob.go:24) honours neither. Behaviour depends on the host and is undocumented. |
| I5 | read.go:43 | "max 2000 lines per call" | IMPROVEMENT | Output is also cut at 30000 bytes (tool.MaxOutput) and each line at 2000 chars (read.go:19); lines come as `%6d\t` prefix (read.go:250) and the description does not say the prefix is not file content (Codex guide: "line prefixes are metadata"). |
| I6 | prompt.go:21; outline.go:46 | "call outline first" / "Cheaper than read for finding where something is" | IMPROVEMENT | D-036: models rarely use it, mandating lowered success; being measured in T116. Outline only supports .go .py .ts .tsx .js .jsx .mjs .cjs .rs .sh .bash (outline.go:30); the prompt says it for any file over 150 lines and the description omits the list, so .md/.json/.yaml cost a failed call. |
| I7 | internal/tool/truncate.go:14 | "[truncated: N of M lines; use offset/limit or a more specific pattern]" | IMPROVEMENT | Shared by grep, glob, outline, edit errors, which have no offset/limit. grep has its own correct cap note (grep.go:96). |
| I8 | filestate.go:55-60 | "Current content (...)" + whole file | IMPROVEMENT | A failed edit/write on an unread file puts up to 30000 bytes (about 7.5k tokens) in the error: it saves a turn but costs as much as a read, including for files the model never needed. Measure vs. a plain error. |
| I9 | edit.go:108; similar.go:272-278 | "%d matches in %s; add more context or use replace_all"; "similarity search skipped: the file is N lines (over M)" | IMPROVEMENT | No line numbers of the matches; skip messages give no next action (read with offset/limit); not-found message does not say to copy text without the read line prefix. Anthropic: errors should be actionable. |
| I10 | bash.go:52 | "Run a bash command; ..." | IMPROVEMENT | No word about the sandbox (network off or proxy, only cwd and /tmp writable, $HOME hidden, git writes impossible). D-036 gates a bash description rewrite on eval data. Codex guide: always set workdir, avoid cd (already stated). |
| I11 | prompt.go:88; bash.go:96-97 | "limited to allowlisted HTTPS hosts ... refused with 403"; "only hosts in network_allow (user config) are reachable" | IMPROVEMENT | Does not say plain http://, ssh, git:// and DNS do not work (cli-contract.md:266), nor that the list is not editable by the model (.torno is protected; project layer can only narrow). A model may try to edit the config. |
| I12 | agent.go:139 | "[budget: 16 turns left of 80 turns; finish now: leave the work in a verifiable state ...]" | IMPROVEMENT | Cost-triggered notes can say "finish now" with 77 turns left; no distinction of which limit fired. Prefixed to tool output as if tool text. D-069 said measure with and without. |
| I13 | compact/summarize.go:18-37, :14 | five sections; "Summary of the conversation so far:" | IMPROVEMENT | Nothing asks to keep exact identifiers, commands, failing test output, or the state of the last action; nothing says "continue with Remaining". Files read is listed but the edit read-state is kept by FileState only. The request carries no system prompt and no workspace note (summarize.go:48). |
| I14 | AGENTS.md:9, 25-38 | "<!-- Note for Edu: ... -->"; "Other agents" section | IMPROVEMENT | 1365 of 4178 bytes (about 340 tokens, 33%) address Claude Code/Codex (worktrees, `gh run watch`, "WAIT for OK") and the HTML comment (89 bytes) is for the human; both are sent on every request. Line 18's "If you are torno" mostly protects against them. |
| I15 | prompt.go:19-26 | (absent) | IMPROVEMENT | No guidance to batch independent reads/searches in one turn (Codex guide, Exploration). Gate by eval: D-036 warns prompt mandates can backfire. |
| I16 | grep.go:24 | grep parameter `"glob"` | IMPROVEMENT | Same name as the glob tool; a different meaning (filter) from a tool that lists files. Anthropic: unambiguous names. |
| I17 | run-task.sh:372 vs prompt.go:23,47 | "Do not create scratch tests or probe files" / "no preamble or recap" vs "/tmp is a private scratch directory" and "summarize in short dry bullets: what changed..." | IMPROVEMENT | Say "in the repository" for the first; the second pair is a recap request against a no-recap rule (the user message wins, per the prompt, but it costs the model a decision). |
| I18 | prompt.go:125; permission/adddir.go:138 | "(read, glob, grep and read-only bash only; no edits)" | IMPROVEMENT | In edit+sandbox any bash runs and its writes fail EROFS; `git` and `go` do not run in an --add-dir path (reasonGitGo) and the note omits it. |
| I19 | permission.go:565; headless.go:62-63 | plan: `tool "edit" denied: plan profile is read-only` | IMPROVEMENT | A plan-mode edit/write is a hard Deny, so the plan hint (built per profile, D-032) never rides on it; the plan hint is reached only on an ask (a read outside cwd), where "use the read tools" is the tool that was just denied. |

Not found wrong: bash description numbers (120s/600s, 30000 bytes, fresh cwd, stdin closed), seccomp note (bash.go:128-131, matches D-058), proxy refusal note, D-057 (the prompt only says "Stop once the task is answered", no finish tool), edit/write read-before-write descriptions (code agrees), edit closest-match text.

## Proposed replacements

### F1 (prompt.go:22), true in all four cases (edit+sandbox, edit without sandbox or with sandbox_network, plan, ask)
```
- Change files with the edit and write tools, not with bash redirects, sed -i or scripts, even where bash is allowed to write. If a bash call is denied or hits the sandbox, do not retry the same change through another command.
```
It is true when bash can write (edit with sandbox: it is only advice) and when it cannot (the second sentence). It also covers C3 for the bash case.

### F2 (run-task.sh preamble), same fix
Replace "Change files only with the edit and write tools: bash cannot write files (no cat >, printf >, sed -i, python3, cp), so those calls are denied." with:
```
Change files with the edit and write tools, not with bash (no cat >, printf >, sed -i, python3, cp). A bash call that is denied will not run however you rewrite it.
```

### F3 (preamble)
Replace "`go run`, `go generate` and `go tool` are not allowed: verify with `go test`." with "Do not use `go run`, `go generate` or `go tool`: verify with `go test`." (an instruction, which is what the sentence is for; if the intent was enforcement, a deny rule is a design decision, not a wording one).

### F4 (headless.go:65), per profile
```
ask:  " Nobody can approve this call (-p mode): do not retry it or an equivalent bash command; use the read, glob and grep tools to look at files, and put the change you wanted in your final answer."
edit/other: " Nobody can approve this call (-p mode): do not retry it or an equivalent bash command; use the read, glob and grep tools to look at files and the edit and write tools to change files inside the working directory."
```
For C4, a protected-path reason should not take the edit hint: append "; this path cannot be changed in this run, say so in your final answer" instead of the edit/write sentence when the reason starts with "protected path".

### F5 (main.go:694)
Add the scratch directory to `Writable` ("/tmp (session scratch)") when the run has one, and in proxy mode the module cache; in plan list only "/tmp". Resulting note: `(writable: /repo, /tmp; network: off)`.

### C1
Keep one number and one place. Propose: delete the sentence "use offset and limit on files longer than 200 lines; never read a whole large file" from the preamble (the system prompt carries the rule) and leave ~150 in prompt.go:21 until I6 is measured. If the preamble must keep it, use the same number.

### C2 (filestate.go:58,60)
```
"%s has not been read in this session. Its current content follows and is now marked as read: retry the change without calling read.\n%s"
"%s changed on disk since it was read. Its current content follows and is now marked as read: retry the change without calling read.\n%s"
```
(the `header` constant folds into the first sentence).

### C3 (prompt.go:25)
```
- If a tool fails, read the error and try a different approach. If the call was denied or hit the sandbox, do not retry the same intent through another command: adapt the plan or say in your answer what you could not do.
```

### C5 (permission.go:620)
```
const reasonNoEdits = "edits are not allowed in this permission mode; do not retry through bash"
```
(the "ask the user" part belongs to the interactive UI, not to the model; the -p hint already explains who cannot approve).

### C6 (AGENTS.md:44, :21)
Drop line 44 from the file torno reads, or write it as "Run (humans only): ...". Line 21: "Only edit files and run `make check` or `go test`." AGENTS.md is a protected path, so this is a human edit.

### C7 (AGENTS.md:22)
```
- Finish with a short summary and ONE last line `commit: type(scope): summary (Tn)`.
```

### C8 (instructions.go:44)
Print a stable label instead of the absolute path: `# AGENTS.md (global)` and `# AGENTS.md (repo root)` / `# AGENTS.md (subdirectory <relative path>)`. If the path is wanted by the model, a path relative to the root is stable across worktrees.

## Prefix size and cache notes

Measured with a throw-away test in internal/agent (deleted; tree clean), bytes/4 as an estimate of tokens (real tokenizers differ by about 20 percent):

| part | bytes | approx tokens |
| --- | --- | --- |
| system prompt, no AGENTS.md (prompt.go:12-26, OS and tool names filled) | 827 | 207 |
| AGENTS.md as torno reads it (this repo: 4178 body, plus framing line and `# AGENTS.md (path)` header) | 4321 | 1080 |
| 7 tool specs as JSON (name, description, schema; per tool 382 to 734) | 3748 | 937 |
| fixed prefix total (system + AGENTS.md + tools) | 8896 | about 2220 (about 2300 with the function wrapper the wire adds) |
| workspace note, edit + scratch + one --add-dir (first user message, per session) | 383 | 96 |

Without AGENTS.md the prefix is 4575 bytes (about 1140 tokens). Per-tool descriptions: bash 374 bytes, edit 218, write 183, outline 183, read 166, glob 95, grep 85.

What changes between runs:
- Stable by construction: tool list (sorted by name, internal/tool/tool.go Specs), tool descriptions and schemas (constants), OS string, the system prompt text. The map `permissionNote` is only indexed, never iterated.
- Per session by design and kept out of the prefix: working directory, permission line, scratch line, read-only dirs, network note (all in the first user message, stream.go:117). They are stable inside a session, so the message prefix up to them is cacheable within it.
- Breaks the cache (C8): the AGENTS.md header embeds the absolute path of every AGENTS.md read (instructions.go:44), so the system prompt differs between worktrees/clones/users (../torno-tn per task) and from the global path in $HOME. Text before the header (the 827-byte prompt) and the tools are stable, but the system message carries the Anthropic `cache_control` breakpoint (wire.go:105), so a different system text is a different cached block. Also changes when AGENTS.md itself changes (every commit that edits it, for example the milestone line 6); that one is expected.
- SessionID is sent as `session_id` (wire.go:19,97) for provider-side routing; it is not in the text.
- Compaction rewrites the head of the history and drops the workspace note (I1): the first message after it is a new prefix, one cache miss per compaction.
- The budget note rides on one tool result (D-069), never in the system prompt; it only affects the suffix of that turn on.
