# Decisions

One entry per decision, in this format:

```
## D-NNN YYYY-MM-DD <task or area>: <decision in one line> [(Edu)]
- Status: accepted | proposed (needs Edu) | superseded by D-NNN
- Context / Decision / Alternatives / Why / Reversible (+ Sources when outside facts are used)
```

"(Edu)" marks decisions Edu took. Entries before D-030 have no Status line: read it as "accepted" unless a later entry supersedes them. Never edit an old decision; add a new one that supersedes it.

## D-001 2026-12-05 T22: project config layer is restricted (Edu)
- Context: a cloned repo's `.torno/config.toml` could change the provider URL and API key variable, set bypass mode and add allow rules.
- Decision: the project layer may only add deny/ask rules and model aliases on providers already defined; `providers.*`, `permissions.allow` and `mode = "bypass"` are load errors. A `trusted_projects` list in the user config will come later.
- Alternatives: trust the project file (Claude Code style prompt on first use); ignore the project file entirely.
- Why: opening a repo must never leak keys or widen permissions.
- Reversible: yes, `trusted_projects` relaxes it per project.

## D-002 2026-12-05 T22: project mode limited to default or plan; no alias redefinition
- Context: D-001 left open which modes and aliases the project layer may set.
- Decision: `mode` may be "default" or "plan" only; `acceptEdits` is an error. Redefining an alias already defined by the defaults or user config is an error.
- Alternatives: allow acceptEdits (it only skips prompts for edits); allow redefinition (project-specific model choice).
- Why: most conservative option. acceptEdits lets an untrusted repo turn off edit prompts; redefining an alias can silently point it at a paid model.
- Reversible: yes, both can be relaxed under `trusted_projects`.

## D-003 2026-12-05 T27: dynamic write redirect asks in bypass mode
- Context: protected paths ask even in bypass, but `> "$D/x"` has an unknown target.
- Decision: in bypass, a write redirect whose target is not a literal asks.
- Alternatives: allow it (bypass means bypass).
- Why: the target could be `.git/hooks`; protected paths are meant to hold in every mode.
- Reversible: yes.

## D-004 2026-12-05 T21: input redirects are decided as reads even under a Bash allow rule
- Context: `cat < /etc/passwd` was allowed because input redirects were not checked.
- Decision: every `<`/`<>` target goes through the same decision as the read tool (deny rules, outside working directory asks), and the strongest answer wins, so `Bash(go test *)` does not allow `go test < /etc/passwd`.
- Alternatives: check only read-only subcommands, as for path arguments.
- Why: mirrors write redirects (decided as writes since T20a); an allow rule names a command, not the files it reads.
- Reversible: yes.

## D-005 2026-12-05 T23: Bash deny and ask rules match every word suffix
- Context: wrappers (`exec`, `timeout 5`, `nice -n 5`, `builtin command`) hid `git push` from `Bash(git push *)`.
- Decision: deny and ask rules also match each suffix of the command words; allow rules match the full command only.
- Alternatives: a list of known wrappers with their option syntax.
- Why: generic and fails closed. Accepted cost: `echo git push` is denied too.
- Reversible: yes.

## D-006 2026-12-05 T23: path rules on symlink-resolved paths
- Context: `src/x -> ~/.bashrc` inherited `Edit(src/**)`.
- Decision: deny/ask match the given or the resolved path; allow must match the resolved path. Relative rules are normalized against both the root and its resolved form, so a root under a symlink (macOS /tmp) keeps working.
- Alternatives: refuse symlinks in path tools.
- Why: same as Claude Code; a link must not carry an allow outside its tree.
- Reversible: yes.

## D-007 2026-12-05 T28: OS sandbox brought forward (Edu)
- Context: permission rules are best effort (design.md "Permissions in v0").
- Decision: H4's bash sandbox (bubblewrap/Seatbelt) is done right after the H2b hardening, before evaluation and TUI.
- Alternatives: keep the milestone order H3, H4.
- Why: the sandbox is the real boundary; the rules only reduce prompts.
- Reversible: order only.

## D-008 2026-12-05 scripts: torno text work uses Nemotron, never bypass (Edu)
- Status: superseded by D-009 (commit-msg.sh and doc-edit.sh were removed in T85).
- Context: `openrouter/free` routes each call to a different model; bypass would let `doc-edit.sh` run any command.
- Decision: `commit-msg.sh` and `doc-edit.sh` use their default `nvidia/nemotron-3.5-super-vl:free`. `doc-edit.sh` runs in acceptEdits with `--allow "Bash(cd *)"`, never in bypass.
- Alternatives: `openrouter/free` (no fixed model, results not comparable); bypass (no sandbox until T28; the script only undoes worktree files).
- Why: a fixed model makes the scoreboard meaningful; `cd` changes nothing and models chain `cd X && grep` constantly.
- Reversible: yes. Revisit bypass after T28.

## D-009 2026-12-05 workflow: orchestrator writes commit messages; one-step ship (Edu)
- Context: torno's drafted messages were wrong 2 of 3 times, and each task took about eight manual commands to reach main.
- Decision: the orchestrator writes the messages; `scripts/ship-task.sh <worktree> <message-file>` commits, pushes, waits for green CI, rebases if main moved, and closes the task. Local untracked notes go in `.git/info/exclude` so close-task.sh sees a clean main.
- Alternatives: keep `commit-msg.sh` with a fallback; manual steps.
- Why: fewer commands and fewer chances to skip a CI check; `commit-msg.sh` stays for experiments.
- Reversible: yes.

## D-010 2026-12-05 T21: glob redirect targets are checked on every match
- Context: bash expands a glob in a redirect target when it matches one file, so `cat < .en[v]` read .env past deny Read(.env).
- Decision: a redirect target with glob characters is decided on the literal pattern and on every match; a glob that cannot be resolved inside the working directory asks, also in bypass.
- Alternatives: treat any glob target as dynamic (asks, but bypass would allow it).
- Why: deny rules and protected paths must hold in every mode.
- Reversible: yes.

## D-011 2026-12-05 T21: a short option with an attached path is not read-only
- Context: `file -f/etc/passwd` read a file outside the working directory as a read-only command.
- Decision: a short option containing "/" or whose attached value starts with "." or "~" makes the command ask. Accepted cost: `grep -e.foo x` asks too.
- Alternatives: parse each command's flags.
- Why: generic and fails closed.
- Reversible: yes.

## D-012 2026-12-05 T26: no "(run cancelled afterwards)" on error results
- Context: after a cancellation the mark was appended even to results that already said "cancelled".
- Decision: the mark is added only to successful results that finished before the cancel.
- Alternatives: tag cancellation results in the executor and skip only those.
- Why: smallest change; an error result already tells the model the call failed.
- Reversible: yes.

## D-013 2026-12-05 workflow: rebase before the first push; CI on main kept
- Context: each shipped task ran CI on a stale base, again after rebasing, and again on main.
- Decision: ship-task.sh rebases on origin/main before pushing, so one branch CI per task. The CI run on main stays.
- Alternatives: drop CI on main (saves Actions minutes only, close-task does not wait for it); stack a whole wave under one CI run (intermediate commits would have no CI of their own).
- Why: halves the wait; the main run is a cheap safety net for any push that skips the scripts.
- Reversible: yes.

## D-014 2026-12-05 T27: cd is read-only, later paths are checked against every cd target
- Context: models chain `cd X && grep ...` constantly, and every such call was denied in -p mode because cd was never read-only.
- Decision: `cd <one literal path>` is read-only when its target passes the read path checks. Every later relative path and redirect target in the same command is checked against the root and against each cd target seen so far, strongest answer wins. `cd` alone, `cd -`, cd with options or a dynamic target still ask. CDPATH is removed from the shell environment.
- Alternatives: keep cd non-read-only; track the real working directory per subcommand (`;`, `&&`, `||`, subshells).
- Why: checking against every possible directory is a superset of the real one, so a symlink under the cd target cannot escape; it never guesses the cwd.
- Reversible: yes.

## D-015 2026-12-05 T27: plain git diff/log/show stay read-only
- Context: git can run a textconv program configured for a path in gitattributes even without --textconv.
- Decision: only --ext-diff and --textconv (and their abbreviations) make git diff/log/show not read-only.
- Alternatives: make every git diff/log/show ask.
- Why: the program itself must be defined in git config, which a cloned repository does not bring, and .git/ is a protected path.
- Reversible: yes.

## D-016 2026-12-05 T28: no usable sandbox means nothing runs (Edu)
- Context: bubblewrap may be missing or blocked (for example by AppArmor on Ubuntu).
- Decision: torno checks bwrap at startup. If it is unusable, it does not start and prints a visible message with the risk and the two ways out: install bubblewrap, or set `sandbox = "off"` in the user config. It never installs anything. There is no interactive confirmation; in -p mode the run stops.
- Alternatives: warn and run unsandboxed.
- Why: a silent fallback lets the user believe they are protected when they are not.
- Reversible: yes.

## D-017 2026-12-05 T28: Codex workspace-write model (Edu)
- Status: amended by D-031 (shared /tmp and host sockets) and D-030 (profiles).
- Context: what the sandbox allows.
- Decision: writes only in the working directory and /tmp; protected paths (.git, .torno, .claude, AGENTS.md, CLAUDE.md, .envrc, .github/workflows, .vscode) are read-only inside it; network off by default, `sandbox_network = true` in the user config turns it on. The project config cannot set `sandbox` or `sandbox_network`.
- Alternatives: network on by default.
- Why: same model as Codex; a cloned repository must not be able to turn the sandbox off.
- Reversible: yes.

## D-018 2026-12-05 T28: Linux only for now (Edu)
- Status: confirmed by D-034.
- Context: design.md planned bubblewrap on Linux and Seatbelt on macOS.
- Decision: only bubblewrap now; Seatbelt is a later task.
- Alternatives: both platforms at once.
- Why: development is on Fedora and CI is Ubuntu, so Seatbelt could not be tested.
- Reversible: yes.

## D-019 2026-12-05 T28: sandbox details
- Context: technical choices inside the sandbox.
- Decision: `--new-session` against TIOCSTI keystroke injection; `--unshare-all` with `--die-with-parent`, so killing the process group still stops everything; GOCACHE moves to /tmp/torno-go-build because the host cache is read-only; CI installs bubblewrap and lifts the AppArmor user namespace restriction so the sandbox tests really run.
- Known limit: a protected path that does not exist yet (for example .git before `git init`) is not mounted read-only, so the command that creates it can write into it during that call.
- Known limit closed by T275 (D-093).
- Reversible: yes.

## D-020 2026-12-05 H3a: no automatic model routing in v0 (Edu)
- Context: a proposal to route each user turn to a planner, coder, explorer or cheap model with a classifier.
- Decision: roles stay manual aliases chosen with --model; a classifier waits for H5 evaluation data. The model never changes inside a chain of tool calls.
- Alternatives: a per-turn classifier now; routing only for subagents.
- Why: the savings are unmeasured, switching models loses the prompt cache, and design.md lists routing as later.
- Reversible: yes.

## D-021 2026-12-05 H3a: free to paid fallback only by opt-in, under a price ceiling (Edu)
- Context: free models hit rate limits; today a free model never falls back to a paid one.
- Decision: `allow_paid_fallback = true` on an alias in the user config lets a free model fall back to a paid model priced at most $0.40 per 1M output tokens, after normal retries. The project config cannot set it.
- Alternatives: never (as before); always.
- Why: a stalled agent is worse than a few cents, but spending must stay explicit and bounded.
- Reversible: yes.

## D-022 2026-12-05 H3a: paid models within the budget (Edu)
- Context: a $13 budget and new cheap models in the catalog.
- Decision: add deepseek-v4.1-flash as coder and minimax-m3.1-flash as explorer aliases. Sonnet 5.5 is used only when chosen explicitly with --model, never as a fallback. Models are chosen by catalog prices and H5 results, not by benchmark numbers from outside sources.
- Alternatives: keep the current aliases only.
- Why: one long session on a $2/$10 model can spend the budget.
- Reversible: yes.

## D-023 2026-12-05 H3a: reasoning effort per alias, checked against the catalog (Edu)
- Context: many models reason by default at high effort, which multiplies output tokens in tool loops.
- Decision: `reasoning_effort` on an alias, checked at startup against the catalog's supported efforts; `low` on the default alias, `high` on the rest.
- Alternatives: leave provider defaults.
- Why: lower cost and latency where the work is simple; an unsupported value fails early instead of being ignored by the provider.
- Reversible: yes.

## D-024 2026-12-05 H3a: the price ceiling also guards fallbacks and the project default
- Context: D-022 says an expensive model runs only when chosen explicitly.
- Decision: at startup every fallback above $0.40 per 1M output tokens is skipped with a warning, also between paid models; a default_model set by the project config above the ceiling fails startup unless --model is given. The primary model chosen by the user is not limited.
- Alternatives: limit only the free to paid step.
- Why: otherwise a fallback list or a cloned repository could make an expensive model run without the user choosing it.
- Reversible: yes.

## D-025 2026-12-05 T49: the four T48 interpretations
- Context: T48's spec (and T49's report) left four points open; the T48 code resolves them and states the reading in its own comments.
- Decision: (1) turns, usage, compactions and `session_path` are read from the final `result` line of the stream, never counted from the events ("Turns, usage, compactions and the session path come from the final result line, not from counting events"). (2) A run is ok only when the result line exists, `is_error` is false and the subtype is not `error_max_turns`: both fields are checked because the harness reads `is_error` today while T47's exit codes follow the subtype ("is_error is what the harness reads today and the subtype is what the exit codes follow, so both are checked"). (3) The dollar budget is enforced from the stream: the `usage_update` costs are summed and compared with the result's `total_cost_usd`, the larger of the two is the spent amount, and the run is cancelled as soon as the budget is passed ("the stream is cancelled as soon as the streamed cost passes maxCost"; "keep the larger of the two, so a total that only counts the last call cannot hide the spent budget"). (4) The runner cancels the run but does not try to reap the process tree, so `cmd.WaitDelay` bounds how long a grandchild that keeps the pipes open can hold `Wait` ("A grandchild that outlives the killed process must not hold the pipes open and hang Wait").
- Alternatives: read the values from the events and count them; trust `total_cost_usd` alone; wait for the whole process tree, or kill it.
- Why: one authoritative line keeps the report consistent with torno's own totals, a max-turn run must not count as a pass, and the budget must stop a run before it spends more.
- Reversible: yes.

## D-026 2026-12-05 T51: first eval run
- Context: H5's done criterion, a full `torno-eval` run against the two free models and one cheap model (`gemma-free`, `nemotron-free` and `coder`, per D-022) costing under $0.50 and producing the results table.
- Results (2026-12-05, 5 starter scenarios each):

  | model | runs | passes | avg turns | cost |
  | --- | --- | --- | --- | --- |
  | gemma-free | 5 | 4 | 17.8 | $0.0000 |
  | nemotron-free | 5 | 4 | 9.0 | $0.0000 |
  | coder | 5 | 5 | 13.8 | $0.0287 |

  Total under $0.03, against the target of under $0.50.
- Decision: `coder` stays the default implementation model; the free models are acceptable for low-risk tasks.
- Caveat: the 5 starter scenarios are easy and model-written, so they validate the harness, not the model choice; the next step is scenarios taken from real torno tasks.
- Reversible: yes.
- nemotron-free failed flag-parser because rm was denied in acceptEdits and it emptied the test file instead; addressed by T52.

## D-027 2026-12-06 T105: --add-dir is read-only and CLI-only
- Context: reading a reference tree outside the working directory asks on every call, and in `-p` each ask is a denial.
- Decision: `--add-dir` and `read_paths:` give read access only (`read`, `glob`, `grep`, read-only bash); resolved with `filepath.EvalSymlinks`; deny rules, ask rules and protected segments beat it; `git` and `go` and symlink-following flags ask; the config files cannot set it; `/` is refused.
- Alternatives: a config key; write access; trusting `git` in the added tree.
- Why: a cloned project must not widen what torno reads, and git or go run configuration found in the tree they read.
- Reversible: yes.

## D-028 2026-12-06 T107: bash cannot read $HOME outside the allowed directories
- Context: D-017 lets the sandbox read the whole disk. An allowed command that runs code (`go test`, `go run`, `go generate`, a built binary) reads files outside the working directory and `--add-dir` without the permission checker, and the output reaches the model provider. Allow rules decide the command text, not the files it opens (D-004 covers redirects only).
- Decision: bwrap mounts a read-only empty tmpfs over the resolved $HOME and re-exposes only the working directory (writable), `--add-dir` values, GOROOT and GOMODCACHE under $HOME, the git dirs of a worktree, and PATH entries under $HOME (read-only). With no usable $HOME the sandbox does not run. `run-task.sh` allows `go test|build|vet|fmt|list|mod|doc|version` instead of `go *`, so `go run`, `go generate` and `go tool` ask and `-p` denies them.
- Alternatives: allowlist of read-only mounts (breaks across distros: usr-merge, Nix, snap); deny list of sensitive paths (fails open); only deny `go run` (a test file reads the same files); keep D-017.
- Why: the sandbox is the boundary (D-007); failing closed on $HOME costs a few re-binds. The `go` allow narrowing is hygiene, not a boundary, because the task must write tests and `go test` runs them.
- Known limits: the rest of the host stays readable (/etc, /run/user sockets, /tmp, other mounts); `~/.gitconfig` and `~/.config/go/env` are not visible; a toolchain installed elsewhere under $HOME is not visible; the gate of `run-task.sh` runs outside any sandbox. Differs from Codex and Claude Code, which read everything.
- Reversible: yes. Drop the mask, or add a user-config option, without touching the checker.

## D-029 2026-12-06 T115: allow `bash ask.sh` in the eval defaults only
- Status: accepted.
- Context: the stdin-prompt scenario asks the model to fix `ask.sh`, whose behaviour depends on standard input, so the only check is `bash ask.sh <<< 'y'`. T91 shows 38 `bash ask.sh` denials in 5 sessions, 0 `A` and 38 `N`, e.g. 4644602f t8 and 3aae7096 t8: `defaultTornoArgs` of `cmd/torno-eval` allows only the Go toolchain, and every attempt is a "no rule allows this call" denial that burns turns on variants.
- Decision: append `--allow 'Bash(bash ask.sh *)'` to `defaultTornoArgs`, and nowhere else. The wildcard form also matches the bare `bash ask.sh`.
- Alternatives: leave the scenario unable to run its own script; allow `Bash(bash *)` or `Bash(*)` in the eval defaults; widen `torno` defaults or `scripts/run-task.sh` too.
- Why: the narrow rule returns the approach the scenario is meant to exercise, instead of a denial on every variant. The consequence, accepted here, is that the model runs code it just wrote, inside the eval temp directory and inside the bash sandbox (D-007, D-028). `torno` defaults and `run-task.sh` keep their rules, so an interactive or task run never runs a freshly written script without asking.
- Reversible: yes, drop the one `--allow` pair.

## D-030 2026-12-07 design: permission model v2, the sandbox is the boundary and profiles name capabilities
- Status: accepted (Edu, 2026-12-07), with the network condition below.
- Context: the bash permission parser (`internal/permission`, ~2.9k of ~12.5k Go lines) keeps growing, and its denials are the main source of wasted turns. Session logs from 2026-12-07 (418 sessions) show 18.8 denials per 100 turns before T111–T115 and 21.1 after. Scratch-file `rm`/`mkdir`, `go` subcommands and `bash script.sh` are the top denials after the fixes, and 4 of the 12 failed eval runs ended on a denied streak. Every parser bypass found in review (T52, T54, T79: `for` + PATH, IFS, sed operands) is a mismatch between what the parser thinks a command does and what the shell runs. Claude Code (CVE-2025-66032 and GHSA advisories) and Codex (issue #28732, PR #39159) had the same class of bug. Both treat it as an approval bypass because their sandbox bounds the damage.
- Decision: a run has one **profile**. A profile is an approval policy plus a declared set of sandbox capabilities. There are three profiles:

  | profile | edit/write tools | bash (sandbox on) | sandbox capabilities |
  | --- | --- | --- | --- |
  | `plan` | denied | runs without asking | whole working directory read-only, private /tmp writable, no network |
  | `ask` (default) | ask | trivial read-only list and allow rules run; the rest asks | working directory writable except protected paths, private /tmp, no network |
  | `edit` | allowed in the working directory | runs without asking | same as `ask` |

  - Capabilities that are not profiles stay explicit flags or keys: `--add-dir` (read-only, CLI only, D-027), `sandbox_network` (user layer only).
  - Deny and ask rules still apply in every profile. For bash in `plan` and `edit` they are a hint, not a barrier: `sh -c`, scripts and any program can do what a rule names without matching it. The barrier is the sandbox. For the edit/write/read tools they are exact. Protected paths are read-only both in the sandbox and for the edit/write tools.
  - The auto-allow of `plan` and `edit` needs the network off. With `sandbox_network = true`, the host's abstract unix sockets are reachable through the shared network namespace, so bash uses `ask` rules until T120's seccomp filter lands.
  - The read tools (read, glob, grep) keep asking outside the working directory and `--add-dir`: what they read goes to the provider.
  - With `sandbox = "off"`, bash never runs without asking: every profile falls back to `ask`'s bash rules, and torno warns once.
  - `bypass` is removed. Its use case is a disposable container, which is `edit` with `sandbox = "off"` plus `--allow 'Bash(*)'`, written out explicitly.
  - In `-p` an ask is still a denial (Claude Code's `dontAsk`).
  - The bash parser keeps only: splitting compound commands, matching deny/ask rules on every word suffix (D-005), redirect targets for the edit tools' protected paths, and the trivial read-only list used by `ask`. The file-operation narrowing (T52) and the other machinery that only serves auto-allowing in `acceptEdits` are deleted.
- Alternatives:
  - Keep the parser and grow the read-only list (`nproc`, `timeout N`, `{` in grep patterns, script runs). This is the status quo: the denial rate did not fall, and each addition reopens the bypass class.
  - Claude Code's names (`default`, `acceptEdits`, `plan`, `bypassPermissions`) with sandbox auto-allow as a separate setting. Familiar, but two knobs for one idea, and `acceptEdits` would silently change meaning.
  - Codex's two axes (approval policy × sandbox mode). More expressive than needed for a headless tool.
  - An LLM classifier (Claude Code auto mode). Needs a second model and heavy evaluation (design.md "Later").
- Why: the sandbox already contains what a command can do, so asking about commands it contains only costs turns. Pillars 1 and 2 both get better, and pillar 4 gets a large deletion. Both leaders converged on sandbox-first. Anthropic reports 84% fewer prompts with sandboxing. Breaking the mode names costs nothing measurable (D-033).
- Risks accepted:
  - The run-task gate and the pre-push hook run `make check`, which runs code the model wrote. D-044 moves them into the sandbox.
  - In `edit` a command can delete or overwrite anything in the working directory that is not protected. Git and the worktree workflow are the undo (D-038).
  - Code the model writes runs inside the sandbox, as `go test` already does.
- Reversible: yes. The parser stays in git history, and profiles map onto the old modes.
- Sources: code.claude.com/docs/en/permissions, code.claude.com/docs/en/sandboxing, anthropic.com/engineering/claude-code-sandboxing, flatt.tech/research/posts/pwning-claude-code-in-8-different-ways/, github.com/openai/codex/issues/28732, github.com/openai/codex/pull/39159, learn.chatgpt.com/docs/agent-approvals-security, opencode.ai/docs/permissions/.

## D-031 2026-12-07 security: the sandbox hides host sockets and has its own /tmp
- Status: accepted (security fix, most conservative option); scope widened to all of `/run` after the external review (Edu, 2026-12-07).
- Context: inside today's bwrap sandbox, `systemd-run --user --pipe touch ~/.cache/x` creates a file that a direct `touch` cannot. Verified on Fedora on 2026-12-07. The sandbox reaches the user D-Bus at `/run/user/$UID/bus`, which systemd uses to start processes outside it. Every other socket there is reachable the same way: kwallet, gnupg, podman, pipewire. A read-only bind does not stop `connect()` on a unix socket. D-028 listed "/run/user sockets" only as a readable-host limit. `/tmp` is the host's: the sandbox can read other programs' temporary files, write over them, and reach sockets under `/tmp` (X11, ssh-agent). With `sandbox_network = true`, abstract unix sockets of the host network namespace are reachable too (X11 `@/tmp/.X11-unix/X0`). Worse: the user is in the `docker` group and `/run/docker.sock` answers from inside the sandbox (`curl --unix-socket /run/docker.sock http://localhost/version`, verified on 2026-12-07), which is root on the host through `docker run -v /:/host`. Nothing needs a parser bypass: `go test` and `make`, both allowed in run-task, run code the model wrote.
- Decision:
  1. Mount an empty tmpfs over all of `/run` (`/var/run` links to it). This covers the user runtime directory, the D-Bus buses, docker, podman, containerd and libvirt. With `sandbox_network = true`, the resolver file that `/etc/resolv.conf` points to is bound back read-only when it lives under `/run`.
  2. Give `/tmp` a private tmpfs per command. The Go build cache moves to a per-user host directory (`$XDG_CACHE_HOME/torno/go-build`) bound read-write.
  3. Strip `DBUS_SESSION_BUS_ADDRESS`, `SSH_AUTH_SOCK`, `GPG_AGENT_INFO`, `XDG_RUNTIME_DIR`, `DISPLAY` and `WAYLAND_DISPLAY` from the sandbox environment.
  4. When `sandbox_network = true`, a seccomp filter (precompiled BPF passed with `bwrap --seccomp`, no cgo) refuses `socket(AF_UNIX, …)` and `io_uring_setup`. This is a separate, later task.
  5. Regression tests that never skip, also on CI: inside the sandbox `/run/user/<uid>` is empty or absent, `/run/docker.sock` is absent, and `XDG_RUNTIME_DIR` is unset.
- Alternatives:
  - Landlock instead of bwrap. Codex marks its Landlock path legacy because it cannot isolate unix sockets.
  - seccomp on unix sockets always. It breaks `go test` of packages that use unix sockets; the masks close the known paths.
  - A per-socket deny list. It fails open on the next socket.
- Why: a sandbox escape voids pillar 1 and D-030 depends on the sandbox.
- Known limits:
  - The rest of the host stays readable (D-028).
  - A protected path that does not exist yet can be created during the call that makes it (D-019).
  - The run-task gate and the pre-push hook run outside any sandbox until D-044.
- Reversible: yes.
- Sources: github.com/openai/codex/blob/main/codex-rs/linux-sandbox/README.md, github.com/anthropic-experimental/sandbox-runtime, github.com/containers/bubblewrap.

## D-032 2026-12-07 tools: denials and sandbox failures teach the model once
- Status: accepted.
- Context:
  - The `-p` denial hint (T111) tells a plan-mode run to "use the edit and write tools", which plan mode denies.
  - Sandbox failures reach the model as a raw `Read-only file system` or `Network is unreachable`, and the model retries variants.
  - Claude Code names the blocked host. Anthropic's auto mode says "find a safer path, don't try to route around the block".
- Decision:
  - The denial hint is built per profile and names only the tools that work in that profile.
  - When a sandboxed bash command exits non-zero and its output matches EROFS, EACCES on a path outside the writable set, or a network failure with network off, the bash tool appends one line. The line names the profile, the writable paths and the network state, and says not to retry the same intent through another command.
  - No automatic unsandboxed retry ever happens in `-p`.
- Alternatives: raw errors (status quo); an escalation retry like Codex `on-failure` (needs a human).
- Why: the logs show denial rates flat after T111. The cheapest turn is the one the model does not spend probing.
- Reversible: yes.

## D-033 2026-12-07 config: break the config and flag names, no migration
- Status: accepted.
- Context: D-030 renames modes and removes `bypass`. The question is whether to keep the old names working.
- Data:
  - On Edu's machine there is no `~/.config/torno/config.toml` and no `.torno/config.toml` in any repository.
  - The only callers of `--permission-mode` are `scripts/run-task.sh` and `cmd/torno-eval` (`defaultTornoArgs`).
  - torno has no release and no tag, so there are no outside users.
- Decision: rename without aliases. Old mode names fail with exit 64 and a message naming the new ones: `acceptEdits` → `edit`, `default` → `ask`, `bypass` → removed. The same rule applies to any other rename in the core-polish milestone. From the first tagged release (D-041) the CLI contract (docs/cli-contract.md) is stable, and renames need a deprecation period of one minor version.
- Alternatives: accept both names forever (cost in code, tests and docs, for zero users).
- Why: the cost of supporting both is paid forever, and nobody benefits.
- Reversible: yes, until the first tag.

## D-034 2026-12-07 platforms: Linux sandbox only, Seatbelt deferred, Windows build check dropped
- Status: accepted.
- Context:
  - Edu asked for macOS only if near-trivial.
  - Launching `sandbox-exec -p <profile>` from Go is trivial, but the profile is not: SBPL is undocumented, `sandbox-exec` and `sandbox_init` are marked deprecated, and the profile needs per-version testing (dyld, mach-lookup, system reads).
  - There is no macOS machine or CI runner in this project.
  - `GOOS=windows go build` runs in every `make check`, yet Windows is WSL2 only.
- Decision:
  - Linux (bwrap) only.
  - The `shell.Shell` interface stays the extension point; on macOS torno keeps refusing to start unless `sandbox = "off"` (D-016).
  - Replace the Windows build check with `GOOS=darwin go build ./...`. macOS is a target platform, and the check keeps the non-Linux stubs compiling.
- Alternatives: ship an untested Seatbelt profile; keep the Windows check.
- Why: an untested sandbox is worse than an honest refusal (D-016). A build check for an unsupported OS proves nothing anyone uses.
- Reversible: yes.
- Sources: learn.chatgpt.com/docs/agent-approvals-security, geminicli.com/docs/cli/sandbox/.

## D-035 2026-12-07 cli: contract v1 (exit codes, streams, JSON)
- Status: accepted. Full contract: docs/cli-contract.md.
- Context:
  - T47 reserved exit 3 for "permission denied", but T83 gave 3 to the cost budget.
  - Setup errors before the agent is built print no JSON result.
  - Field names differ between events (`err`, `error`, `reason`; `wait` in nanoseconds).
  - A killed run never reveals its session id.
  - An unknown finish reason exits 0.
  - `num_denials` misses deny-rule denials.
- Decision:
  - **Exit codes:** final table 0 ok, 1 error, 2 max turns, 3 max cost, 4 loop, 5 denied streak, 64 usage, 130 cancelled. The "permission denied" code is dropped: denials are counted (`num_denials`, every denied tool result) and a streak ends the run with 5.
  - **Errors after flag parsing:** in json and stream-json modes, every error after parsing writes the result object, including setup errors. Usage errors (64) write only to stderr.
  - **Cancel:** cancellation at any point exits 130.
  - **stream-json:** opens with `{"type":"system","subtype":"init",...}`, carrying session id and path, model, profile, cwd and torno version, as `claude -p` does.
  - **Field names:** event fields are `error` for every error text and `wait_ms` for durations.
  - **Finish reasons:** any finish reason other than `stop` or `tool_calls` is an error (exit 1).
- Alternatives: keep exit 3 reserved and move max cost to 6. Rejected: it is a breaking change for no gain, and the code already ships 3 = max cost.
- Why: pillar 5. A script must be able to tell every outcome apart without parsing text.
- Reversible: until the first tag (D-033).

## D-036 2026-12-07 tools: reading tools stay, defaults steer, no new reading tools without data
- Status: accepted.
- Context:
  - `outline` (T117) and `read(symbol)` (T118) exist.
  - In the 62 sessions since they landed, outline was used once without being asked for, and read with symbol in 2 sessions that were told to use it. 86% of reads still take the whole file.
  - `read` returns up to 2000 lines by default, so the model never needs outline.
  - Published work agrees on the pattern:
    - Models call novel semantic tools rarely: 0–6% on localisation (arXiv 2608.13568).
    - Mandating them in the prompt lowered success.
    - Truncation that points to the next step works: Anthropic's writing-tools-for-agents, and SWE-agent's 100-line viewer.
- Decision:
  - Keep the seven tools and their familiar names.
  - T116 becomes a gated A/B (plan tasks R1–R4): first, unguided reads of large files are truncated with a hint naming outline and symbol; then the outline, symbol and bash descriptions are rewritten. Each change merges only if the eval shows fewer input tokens at an equal or better pass rate.
  - `refs` and a repo map are dropped until outline adoption is measured.
  - T99 (a `torno eval` subcommand) is dropped, because `torno-eval` already exists.
- Alternatives: a stronger prompt mandate (evidence says it backfires); remove outline (no data either way yet); an Aider-style automatic repo map (needs a design decision; no data).
- Why: the cross-cutting rule says an optimisation must prove itself in the eval.
- Reversible: yes.
- Sources: anthropic.com/engineering/writing-tools-for-agents, swe-agent.com/latest/background/aci/, arxiv.org/html/2608.13568, developers.openai.com/cookbook/examples/gpt-5/codex_prompting_guide, github.com/SWE-agent/mini-swe-agent.

## D-037 2026-12-07 eval: harder scenarios from real commits; eval runs the tree's binary
- Status: accepted.
- Context:
  - On the 2026-12-06 eval, coder, explorer and glm-flash scored 10/10, so the scenarios no longer separate the cheap models.
  - Eval sessions after T111 still show the old denial texts. `torno-eval` runs the `torno` it finds in PATH, which was older than the tree.
- Decision:
  - New scenarios come first from real torno commits whose fix has a test: revert the fix in `repo/`, and the commit's own test becomes the hidden check.
  - External suites only if they work offline with `GOPROXY=off` and have a compatible licence. Exercism Go (MIT) through Aider's polyglot set is the candidate, verified in its own study task. Multi-SWE-bench Go needs Docker and the network, so it is dropped.
  - `torno-eval` prints the `torno --version` it runs and writes it to every JSONL row.
  - The workflow builds `torno` from the tree before any eval.
- Alternatives: keep the current scenarios; adopt SWE-bench-style suites (network, Docker, cost).
- Why: an eval that every candidate passes measures nothing (pillar 3). A result from a stale binary is wrong data.
- Reversible: yes.

## D-038 2026-12-07 session: file backups and RestoreTo are removed; git is the undo
- Status: accepted (Edu, 2026-12-07).
- Context:
  - `session.Snapshots` copies every file before edit/write. `RestoreTo` is tested, but nothing calls it.
  - With D-030, bash writes freely inside the sandbox in `edit` and backs up nothing, so the backups would give false comfort.
  - torno is headless; rewind needs a human choosing a point. torno runs in git repositories and worktrees.
- Decision: delete `session/snapshot.go`, the `checkpoint` package, the `Snapshotter` hook of edit/write and the backups directory. `TurnStart.Checkpoint` goes too. Undo is git. The harness can commit or stash before a run.
- Alternatives:
  - Keep the backups and add `torno restore <session> [checkpoint]`. It only covers the edit tools, so it is incomplete under D-030.
  - Keep them unused. That is dead code against pillar 4.
- Why: a partial undo is worse than a clear "use git", and deleting the code removes a write on every edit.
- Reversible: yes, from git history.

## D-039 2026-12-07 session: the end record is enough to verify a run from its log
- Status: accepted.
- Context: T114 records `end{reason, turns}`. A later gate that reads a session file to flag errors, denials and wasted turns also needs the totals. Today it has to recompute them from the usage lines, which only exist since T78, and the denials can be counted only from tool-result text.
- Decision: `end` gains `model`, `cost_usd`, `input_tokens`, `output_tokens`, `cached_tokens`, `denials`, `tool_errors` and `compactions`. Tool results gain `denied: true` in the message record when the permission engine refused them, so denials are typed data, not text. Session format stays `v:1`: readers ignore unknown fields.
- Alternatives: keep recomputing from other lines.
- Why: pillar 3. The log is the verification record, and the gate must not parse prose.
- Reversible: yes.

## D-040 2026-12-07 ci: split jobs, govulncheck on main and weekly
- Status: accepted.
- Context: one job runs everything in about 1 min, and govulncheck runs on every push to every branch.
- Decision:
  - Jobs `lint` (gofmt, vet, shellcheck), `test` (bwrap setup, `go test -race`) and `build` (linux and darwin) run in parallel on every push.
  - `govulncheck` runs on pushes to main and on a weekly schedule.
  - `make check` stays the same list, one target per job.
  - `.github/` is a protected path: torno cannot edit it, so CI tasks are done by Claude Code (Sonnet) in a normal worktree, with N1 review.
- Alternatives: keep one job.
- Why: faster feedback, and a red job names its cause. govulncheck findings come from the vulnerability database, not from branch changes.
- Reversible: yes.

## D-041 2026-12-07 release: semver tags, CHANGELOG, `go install` and plain binaries
- Status: accepted (Edu, 2026-12-07); first tag after wave 2.
- Context: there are no tags, no CHANGELOG, and `--version` prints `devel`.
- Decision:
  - Tags are `vMAJOR.MINOR.PATCH`, with `v0.1.0` after permission model v2 lands.
  - `CHANGELOG.md` follows the Keep a Changelog format.
  - The version comes from `debug.ReadBuildInfo`, so `go install github.com/edunavata/torno/cmd/torno@v0.1.0` reports it without ldflags.
  - A release workflow on tag push builds `linux/amd64` and `linux/arm64` with `-trimpath` and attaches them with checksums.
  - No goreleaser.
- Alternatives: goreleaser (a new tool to trust and configure for two binaries); no releases.
- Why: pillar 5. A contract needs versions to be stable against.
- Reversible: yes.

## D-042 2026-12-07 models: escalation and free tiers belong to the harness
- Status: accepted.
- Context: the open items were an escalation ladder, `torno models` setting the fallback chain, and free tiers at Groq and other providers (T64). The 2026-12-06 eval had coder 10/10, explorer 10/10, glm-flash 10/10, kimi-k2.5 8/9, qwen3-coder-next 6/9 and gemini-3.8-flash 7/9, with sonnet as the escalation model.
- Decision:
  - torno's fallback chain handles provider failures only. Escalating to a stronger model after a failed task is the harness's job; `run-task.sh --escalate` already relaunches with `--model`.
  - `torno models` stays read-only. Editing the config is the user's job.
  - T64 moves to the harness backlog. A new provider is a config entry, not code, as long as it speaks Chat Completions.
- Why: pillar 4. torno is the executor, not the orchestrator.
- Reversible: yes.

## D-043 2026-12-07 config: the project layer may only lower limits
- Status: accepted (security, most conservative option).
- Context: `.torno/config.toml` may set `max_turns` to any value from 1 to 500, so a cloned repository can raise a run's turn budget, while `max_cost` can only be lowered. `XDG_CONFIG_HOME` is ignored, but the state directory honours `XDG_STATE_HOME`.
- Decision: the project layer may only lower `max_turns`, like `max_cost`. The user config path honours `XDG_CONFIG_HOME`.
- Why: an untrusted repository must not widen what a run may spend (D-001).
- Reversible: yes.

## D-044 2026-12-07 security: the verification gate runs inside the sandbox (Edu)
- Status: accepted.
- Context:
  - The run-task gate, close-task and the pre-push hook all run `make check` on the host, with network, as Edu.
  - `make check` runs tests and a Makefile the model may have written.
  - A malicious test that slips through the diff review therefore escapes any sandbox, with no parser bypass and no D-Bus or Docker socket needed.
- Decision:
  - `torno sandbox -- CMD [ARG...]` runs one command inside the same bwrap sandbox bash gets, without network and whatever `sandbox_network` says, in the working directory. It exits with the command's exit code.
  - It refuses to run, with exit 1, when the sandbox is off or unusable, and never falls back to the host.
  - `scripts/run-task.sh` (gate), `scripts/close-task.sh` and `.githooks/pre-push` call `torno-stable sandbox -- make check`.
  - The hook falls back to plain `make check` with a loud warning only when `torno-stable` is not installed, because Claude Code and Edu push from machines that may not have it.
- Alternatives:
  - Duplicate the bwrap arguments in bash: two copies of the boundary would drift.
  - Run the gate in a container: a new dependency.
  - Document it as a limit: Edu rejected that.
- Why: pillar 1. Code written by the model never runs on the host with write access and network, unless a human runs it by hand.
- Limits:
  - CI runs on GitHub's runners, which is fine because they are disposable.
  - `go` needs every module in the read-only module cache. A missing module fails the gate instead of downloading.
- Reversible: yes.

## D-045 2026-12-07 shell: Cmd.Stream lets a script get untruncated output (T147)
- Status: accepted (orchestrator, technical).
- Context: `torno sandbox` feeds scripts (the gate, close-task, pre-push). `Shell.Run` keeps only 30000 bytes, head and tail, which is right for the model and wrong for a failing `make check`.
- Decision: `shell.Cmd` gets an optional `Stream io.Writer`. When set, `Local.Run` (and so `Bwrap.Run`) writes the combined output there as it arrives and keeps no capped copy. Nil keeps today's behavior.
- Alternatives: a second `Run` method on the Shell interface (changes a design interface); a larger cap (still truncates, costs model tokens).
- Why: smallest change, no new interface, the bash tool is untouched.
- Reversible: yes.

## D-046 2026-12-07 workflow: a turn-limit failure with a green make check is not an escalation (Edu)
- Status: accepted.
- Context: in wave 1, torno ended on the turn limit in 4 of 9 tasks (T121, T122, T124, T125) with `make check` green. In T121, T122 and T125 the Sonnet escalation found nothing to add: the code was complete and torno kept verifying. Each escalation cost 40k to 55k subagent tokens.
- Decision:
  - When `make check` passes and only the turn limit failed, the orchestrator reviews the diff against the spec and ships it; no escalation. A red `make check` or a missing spec item still goes to Sonnet after two failed runs.
  - T149: the run-task preamble tells torno to write the summary and stop once `make check` passes and the spec is covered.
  - T150: the eval measures turns after the first green check, then the prompt or the loop is fixed.
- Alternatives: raise the turn cap (pays for the waste); keep escalating (pays Sonnet to re-read finished work).
- Why: pillar 3, cost per correct result. The wasted work is on the verification side, so it is measured and cut there.
- Reversible: yes.

## D-047 2026-12-07 wave 1 log: escalations and one spec gap
- Status: accepted (log).
- T124: torno failed twice (unused import, missing end-record test). Sonnet fixed it. Reason: red `make check`.
- T121, T122, T125: torno ran out of turns with `make check` green; Sonnet verified every spec item and added nothing (see D-046).
- T123: merged green locally but red in CI, because GitHub runners set `XDG_CONFIG_HOME` and the cmd/torno tests wrote their config under `$HOME`. Cause: my spec listed only `internal/config`. Sonnet added `config.UserPath`, made cmd/torno use it and made the tests clear the variable. Rule: a spec that changes where something is read from lists every reader in its paths.
- Reversible: n/a.

## D-048 2026-12-07 wave 2: profiles land in two steps, torno writes the security tasks
- Status: accepted (orchestrator; executor change follows Edu's note of 2026-12-07: torno does the bulk, the orchestrator reviews security).
- Context: T128 was planned to reject the old mode names, which would leave main red until T129 wired config and cmd. T128, T129 and T131 were assigned to Sonnet.
- Decision:
  - T128 added plan, ask and edit next to the old modes; T129 made ParseMode reject the old names and wired everything in one commit. The old constants and their logic stay until T134 deletes them.
  - Without the sandbox, `plan` denies bash that is not read-only instead of asking. Stricter than "fall back to ask" in D-030; in `-p` both end as a denial.
  - T128, T129 and T131 were written by torno from detailed specs, with an N2 review by the orchestrator: real bwrap tests for T131, a profile × sandbox × call table for T128, and a manual check that `plan` sets `ReadOnlyRoot` in T129. T129 needed a gofmt fix and a second short torno run for scripts tests and docs.
- Alternatives: keep old names accepted until T134 (longer dual state); Sonnet for the three tasks (costlier, same review).
- Why: main stays green between tasks; torno's cost per task stayed under $0.15.
- Reversible: yes.

## D-049 2026-12-07 eval: Exercism Go via Aider polyglot (T141)
- Status: accepted (Edu, 2026-12-07): option "subset". Done in T153 with 10 exercises (markdown dropped: its starting code already passes).
- Context: torno-eval scenarios are small offline Go modules. Aider's polyglot benchmark selects 39 Go exercises from exercism/go.
- Findings:
  - Licence: exercism/go is MIT (copyright Exercism); copies must keep the notice. The polyglot repo has no licence of its own and defers to Exercism's.
  - Layout: per exercise a go.mod without requires (checked on 2 of 39), a stub, a test file, `.docs/instructions.md` and `.meta/example.go`.
  - Mapping: stub to repo/, example to solved/, test hidden, instructions as prompt. Awkward: stubs are often a bare `package x`, so the prompt must give the signatures; some tests are large or check exact output.
  - Difficulty: no Go-only leaderboard numbers; one unverified third-party run puts Go near the overall average. Cheap models will score well below frontier ones.
- Proposal: import 10 to 12 stdlib-only exercises of mixed difficulty from exercism/go with a NOTICE file, after a scripted stdlib-only and offline check. Not all 39.
- Alternatives: all 39 (noise, prompt work per exercise); none (keep only T140-style scenarios from torno's own fixes).
- Why: external comparability with little licence overhead.
- Reversible: yes.
- Sources: github.com/Aider-AI/polyglot-benchmark, github.com/exercism/go/blob/main/LICENSE, aider.chat/docs/leaderboards/.

## D-050 2026-12-07 tools: the reading-tool changes T137 and T138 are not merged; T139 is deferred
- Status: accepted (orchestrator, by the D-036 gate).
- Context: D-036 merges a reading change only when the eval shows fewer input tokens with an equal or better pass rate. Baseline and both A/Bs: 3 large-file scenarios, coder and glm-flash, 5 runs each, all 30/30 passing.
- Results (sum of input tokens over 15 runs): T137 read hint, coder +13%, glm-flash -19%; T138 descriptions v2, coder +1%, glm-flash -5%, medians up for both. The hint gets outline used (0 to 12 calls), the descriptions do not.
- Decision: neither merges; branches t137-read-hint and t138-descriptions-v2 stay on origin. T139 (prompt aligned with T137) is deferred until a reading change passes the gate. Numbers in docs/eval.md.
- Alternatives: merge T137 for glm-flash only (per-model tool behaviour, not worth the complexity); more runs (cost for a small expected effect).
- Why: coder is the model run-task uses, and it got more expensive.
- Reversible: yes, the branches are kept.

## D-051 2026-12-07 plan: milestone F (friction), waves and executors
- Context: core-polish is closed (v0.1.0); Edu's brief lists F1 to F6 from polish-impact.md and the v0.1.0 eval.
- Decision: tasks T156 to T164 plus T120 in docs/plan-friction.md. Wave 1: T156 (edit closest match), T157 (read-before-write with content), T158 (stream-idle-timeout study), T159 (turns after green, measurement). Wave 1b: T160 (scratch /tmp, Sonnet) after Edu chooses its semantics and after T156/T157 merge, since it may touch the same builtin path handling; T161 only if T158 finds the scenario ambiguous. Wave 2: T120 seccomp (Sonnet), after T160 because both touch bwrap_linux.go.
- Correction recorded in the plan: polish-impact.md's `<tmp>` is the eval working directory, so the 40 old_string-not-found and 33 read-before-write errors are on real files, not on `/tmp` scratch. F2 and F3 stand on their own.
- T156 applies only a whitespace-tolerant match, and only when unique; any other near match is shown, never applied (a one-token difference may be a real model error).
- Alternatives: F1 in wave 1 in parallel with F2/F3 (file overlap in internal/tool/builtin, and the semantics are not chosen yet).
- Reversible: yes, plan only.

## D-052 2026-12-07 security: per-session scratch /tmp shared by file tools and sandboxed bash (Edu)
- Task: T160 (F1). Context: 21 eval writes to /tmp were denied, and files bash left in /tmp vanished at the next command, because the file tools run on the host and each sandboxed command had its own tmpfs.
- Decision: only with the bwrap sandbox, torno creates a 0700 host directory per session, binds it as /tmp for every sandboxed command, and maps file-tool paths under /tmp (outside the cwd and --add-dirs) into it. The real path must stay inside it (symlinks planted by bash are refused). Removed at session end. Without the sandbox nothing changes.
- Alternatives: a git-ignored scratch dir in the workdir (no new semantics, but models keep writing /tmp and it pollutes the repo); keep the deny with a hint (no cost, but a turn per attempt and /tmp still vanishes between commands).
- Why: matches what models do and what Codex and Claude Code offer; fixes both error classes.
- Reversible: yes, no persistent format.

## D-053 2026-12-07 workflow: run-task runs are bounded by cost first, turns second
- Context: T155 showed 38% of run-task sessions ending on the turn limit, many with make check already green (D-046); a second opinion suggested cost as the main brake.
- Decision: run-task launches use --max-turns 80 and --max-cost 0.30 per run. The loop detector and the run timeout stay. Eval keeps its turn limit (2.2% of eval sessions hit it, and changing it breaks comparison with the v0.1.0 baseline).
- Alternatives: keep 30-60 turns (cuts finished work); no turn limit (Claude Code headless also has one; a turn limit still bounds a model stuck under the cost cap).
- Why: dollars are the metric that matters; a cheap model at $0.002 per turn needs many turns to reach $0.30.
- Reversible: yes, launch flags only.

## D-054 2026-12-07 eval: stream-idle-timeout is a model limit; only one timing margin changes (T158)
- Context: no model passed it reliably (best 2/3). T158 compared prompt.md with the hidden test and inspected 8 sessions.
- Decision: the scenario is not ambiguous; every checked requirement is stated in the prompt or in the code's doc comments. T161 widens the one load-sensitive margin (idle timeout 120 ms to 200 ms against chunks 40 ms apart). The prompt does not change.
- Alternatives: also spell out in the prompt that a header timeout is not a context error (makes the scenario easier; the two existing bullets already imply it).
- Why: keep the scenario's difficulty, remove only a failure a correct solution can hit under torno-eval -j.
- Reversible: yes.

## D-055 2026-12-07 eval: the first-green rule counted vacuous greens (T159)
- Context: T159 found that 138 of 253 first greens in the AFTER eval were vacuous: `go test` with "no test files" (107), masked FAIL (26), build errors (5).
- Decision: with a strict rule, 15.9% of eval turns and 18.0% of eval cost come after the first green, not 32.6%. T165 makes internal/eval/green.go strict. The F5 fix itself is Edu's decision, proposed with these numbers.
- Alternatives: keep the loose rule (the metric would keep pointing at work that is real).
- Why: a harness that stopped at a loose green would stop more than half of the sessions (138 of 253) before any real check passed.
- Reversible: yes.

## D-056 2026-12-07 tools: T156 and T157 kept after an external review
- Context: a second opinion proposed porting Codex's seek_sequence cascade (exact, trailing whitespace, both sides, Unicode punctuation) with opencode and Aider test cases for F2, and lowering F3 because Claude Code returns only the error.
- Decision: T156 stays as merged: it covers the whitespace steps (trailing whitespace and uniform indentation, unique match only) and Aider's closest-lines hint. Unicode punctuation normalisation is added only if the T162 re-eval shows residual failures of that kind. No code was copied, so no attribution is needed. T157 stays and is judged by T163: the content in the error is what the read the model must make anyway would return, so it saves a turn at about the same tokens; if T163 shows no gain, it is reverted.
- Alternatives: rewrite T156 as a Codex port (rework without data showing the gap); revert T157 now (no data either way).
- Reversible: yes.

## D-057 2026-12-07 agent: no explicit finish mechanism for now (Edu)
- Task: F5 (T159, T165). Context: with the strict first-green rule, 15.9% of eval turns and 18.0% of eval cost come after the first real green check, median 2 turns; of 77 sessions that edit after green, 2 end red.
- Decision: build nothing. Keep the strict turns_after_green metric and watch it in every eval; reopen if it rises above about 25%.
- Alternatives: an explicit submit/done tool as in SWE-agent (a new tool interface for part of 18%); the harness stops at the first green as in Agentless and mini-swe-agent (would cut real work: the green is often on the model's own tests).
- Why: most turns after green are real work; the waste left is small.
- Reversible: yes.

## D-058 2026-12-07 shell: seccomp inside bwrap (T120)
- Context: D-031 left unix sockets, io_uring and namespaces open inside the sandbox; needed before bash is auto-allowed with network (D-030).
- Decision: a classic BPF program generated in Go (stdlib only) for amd64 and arm64, passed to `bwrap --seccomp 3` through a pipe in a new `Cmd.ExtraFiles`. EPERM for AF_UNIX socket/socketpair, io_uring_*, unshare, setns, mount, umount2, pivot_root and clone with CLONE_NEW* flags; ENOSYS for clone3; x32 syscalls refused; a foreign arch is killed (a 32-bit binary dies instead of looping on EPERM). CLONE_NEWTIME is not in the clone mask because clone(2) reads those bits as the exit signal. Other architectures run without a filter and log one warning.
- Checked first: go test, go build, gofmt and read-only git need no unix socket inside the sandbox (strace, and make check passes under the filter).
- Open: AF_NETLINK and other families, the new mount API, bpf, perf_event_open, userfaultfd and keyctl are not denied (the mount calls need capabilities the sandbox dropped); with network on, TCP loopback services stay reachable. Follow-ups T168, T169, T170 in the backlog.
- Reversible: yes.

## D-059 2026-12-07 architecture: internal/scratch is a leaf package shared by tools and permission (T160)
- Context: D-052 needs one mapping of /tmp paths used by both the file tools and the permission checker.
- Decision: a new leaf package internal/scratch (Dir: New, Maps, Resolve, Show, Close; Wrap decorates a tool). cmd/torno creates it only for a bwrap shell, wraps the six path tools and calls Checker.SetScratch. Resolve resolves symlinks on the deepest existing prefix and refuses anything outside the directory, dangling links included.
- Alternatives: mapping inside internal/tool/builtin (the checker would need a second copy); inside permission (tools would import permission).
- Remaining risk: check then use, the same window the working directory has; not reachable today because tool calls run one at a time and bash's pid namespace ends with each command. Upgrade path: os.Root.
- Reversible: yes.

## D-060 2026-12-08 security: bash with network only through an egress proxy with a domain allowlist (Edu)
- Task: T170. Context: with `sandbox_network = true` the sandbox shares the host network (host loopback services, the cloud metadata IP and any destination reachable), so bash still asks and -p runs cannot use network.
- Decision: bash may be auto-allowed with network only when the sandbox has its own network namespace and traffic leaves through a proxy in torno's process with a default-deny domain allowlist from the user config; the proxy refuses loopback, link-local, multicast, private and the host's own addresses unless an IP literal is allowed. Stdlib only.
- Alternatives: full network as Codex `network_access = true` (host loopback and metadata reachable, free exfiltration); keep asking (no unattended network).
- Why: what Claude Code's sandbox-runtime does; fails closed for tools that ignore the proxy.
- Reversible: yes; `sandbox_network` keeps its meaning.

## D-061 2026-12-08 security: egress proxy design (T174)
- Context: since T120 seccomp denies socket(AF_UNIX) in the whole sandbox, so a relay cannot reach a bind-mounted unix socket as sandbox-runtime does.
- Decision: one inherited socketpair per command (seccomp denies creating sockets, not using inherited ones); a relay inside the sandbox, a hidden re-exec of torno under the same filter, listens on 127.0.0.1:3128 and passes each accepted TCP fd to the host with SCM_RIGHTS; the host enforces the policy, dials and pipes. HTTPS via CONNECT only in v1 (no SOCKS, no plain HTTP).
- Config (Edu): flat `network_allow = [...]` in the user config; entries host, `*.suffix`, host:port, IP literal; port 443 by default; empty means no network.
- Lead decisions: the project layer ANDs with the user list (D-043); plan has no network; private ranges (RFC 1918, CGNAT, ULA) are denied by default; `sandbox_network = true` with a non-empty `network_allow` is a load error; denials go to slog and the tool-result note, no contract change; no upstream proxy in v1; a writable module cache is a separate decision (T182).
- Alternatives: an unfiltered relay that installs the filter on the child (the command could ptrace it with ptrace_scope=0); allowing AF_UNIX when the netns is unshared (host path sockets outside /run, /tmp and $HOME stay reachable: nix daemon, snapd, libvirt).
- Reversible: yes.

## D-062 2026-12-08 security: egress policy details (T175)
- Context: D-060 and D-061 fix the shape of the policy (domain allowlist, deny the host's own and non-public addresses) but not the strings that reach it.
- Decision: a wildcard matches subdomains only, and a single-label wildcard such as `*.com` is rejected; a numeric or hex last label (`127.1`, `0x7f`) and a non-ASCII name (punycode required) are rejected; besides the D-061 classes, `0.0.0.0/8`, `240.0.0.0/4` and the translated IPv6 prefixes (NAT64 `64:ff9b::/96` and `64:ff9b:1::/48`, 6to4 `2002::/16`, Teredo `2001::/32`, IPv4-compatible `::/96`) are denied as a class and never unwrapped.
- Decision: one denied resolved address denies the whole host; the host's interface addresses are read on every check and an unreadable list denies; the IP-literal override of the class check applies only when the target is that literal; the project list is composed with `Allow.And`, so an allowed literal needs both layers.
- Alternatives: unwrapping the translated prefixes to judge the IPv4 they carry (more code, more ways to get it wrong); caching the interface addresses (misses VPN and bridge changes).
- Why: every rule closes a spelling or a path by which the allowlist could be talked past without a denial.
- Reversible: yes.

## D-063 2026-12-08 security: CONNECT server limits (T176)
- Context: the tunnel server is the one place a hostile sandboxed command talks to with its own bytes.
- Decision: a hand-written strict HTTP/1.1 parser over `bufio` (`http.ReadRequest` drops `Host`, so a mismatch between the `Host` header and the CONNECT target could not be refused); one request per connection, `CONNECT` only (405 otherwise); 64 tunnels per command, 5 min idle, 10 s for the headers, 8 KiB of headers, 5 s per reply write.
- Decision: bytes sent before the 200 are refused, not treated as tunnel data; a reply body never echoes client bytes, and the 502 body is generic.
- Alternatives: a `net/http` server with a `Hijacker` (hides the raw request and its header quirks); no limits (a command could hold the proxy open).
- Why: refusals must be cheap and must not reflect attacker-controlled text back; the limits are bloat control, not a tuning surface.
- Reversible: yes.

## D-064 2026-12-08 security: relay and fd transport (T177, T178)
- Context: seccomp denies `socket(AF_UNIX)` in the whole sandbox (D-058), so the relay cannot reach a bind-mounted host socket as sandbox-runtime does.
- Decision: one `SOCK_SEQPACKET` socketpair per command, one descriptor per message, and the host validates every received fd (a socket, `AF_INET` or `AF_INET6`, `SOCK_STREAM`, not listening) and treats the channel as hostile.
- Decision: the relay is torno itself, bound read-only at `/run/torno`, and refuses to run anywhere else; the inherited fd is close-on-exec so the command never holds it; the relay listens before the command starts, so there is no readiness probe; the sandbox end of the pair is closed when the command ends, not right after start (there is no start hook in `Local.Run`, and cancel ends the receiver anyway).
- Alternatives: a separate relay binary (one more artifact to ship and to keep in step with the host side); waiting for a readiness signal from the relay (a start hook in `Local.Run`).
- Why: reusing the torno binary and one inherited descriptor keeps the artifact list and the sandbox surface at zero additions.
- Reversible: yes.

## D-065 2026-12-08 permissions: proxy mode in the permission model and the prompt (T180, T181)
- Context: bash had to stop asking when the proxy is active (that is the friction milestone N removes), while nothing else about the profiles changes.
- Decision: bash stays auto-allowed in `edit` with the proxy (no direct network, only the allowlist; extends D-030); `plan` never gets network; `torno sandbox` keeps none; without bwrap `network_allow` has no effect and one warning line says so.
- Decision: the workspace note lists the user's raw `network_allow` entries (an upper bound when a project narrows it, a hint, not enforcement); a refusal reaches the model as one line in the bash result and the log keeps the `net.deny` record.
- Alternatives: asking before each bash command in proxy mode (exactly the friction the milestone removed); keeping the note silent about the allowlist (the model would discover the limit by failing).
- Why: the model must know what it may reach without being told a list it cannot rely on; a denial must be visible in both the transcript and the log.
- Reversible: yes.

## D-066 2026-12-08 security: writable Go module cache in proxy mode (T182)
- Context: with the egress proxy, `go mod download` failed because the module cache is read-only inside the sandbox.
- Decision: in proxy mode only, bwrap binds a torno-owned cache, `$XDG_CACHE_HOME/torno/gomod` (0700), read-write and sets GOMODCACHE to it; GOPROXY and GOSUMDB stay as they are, so the user allows proxy.golang.org and sum.golang.org.
- Alternatives: binding the user's ~/go/pkg/mod read-write (a hostile command could poison modules the host builds trust later); a per-session cache (downloads everything every session).
- Risk accepted: a hostile command can alter torno's own cache for later proxy-mode sessions; `go mod verify` checks it, and the user's cache is untouched.
- Reversible: yes.

## D-067 2026-12-08 process: task specs live in the repository (T193) (Edu)
- Context: specs were kept outside the repo and lost, so a commit could not be traced to the instructions that produced it.
- Decision: every task spec is committed in its task commit as docs/specs/t<N>-<slug>.md (run-task.sh copies it after the gate); fix rounds go in the same file; briefs for other agents are added by the orchestrator the same way; older specs are in docs/specs/legacy/.
- Alternatives: a separate specs repository (loses the link to the commit); keeping them only in the scratchpad (lost on cleanup).
- Why: pillar 3, a reproducible record of what each cheap-model run was asked to do.
- Reversible: yes.

## D-068 2026-12-08 cli: egress proxy refusals off stderr (T192)
- Context: net.deny was logged at WARN, and torno prints WARN and above on stderr, so -p runs showed raw log lines.
- Decision: net.deny is logged at INFO (log file only); the model still sees each refusal in the bash result.
- Alternatives: a stderr filter for the netproxy records only (special case in the logger).
- Reversible: yes.

## D-069 2026-12-08 agent: budget note near the turn and cost limits (planned, T194)
- Context: a run that hits max_turns or max_cost stops mid-task without a summary; budget-aware agents (Google BATS 2025) and context awareness (Anthropic) show that telling the model what is left helps it wrap up.
- Decision: at 80% of max_turns or max_cost, one line appended to the next tool result (not the system prompt, so the prompt cache holds) states what is left and asks to finish, leave a verifiable state and summarize. No contract change. Measured with and without the note at a low turn limit.
- Alternatives: asking the user for more turns (nobody answers headless; the caller sets the budget); a give-up tool (the model can already end with a summary that says it could not finish).
- Reversible: yes.

## D-070 2026-12-08 metrics: usage becomes eval data (T196, T197) (Edu)
- Context: torno's own use (tasks run by the orchestrator) produces the data an eval needs, but turns, cost and model were not linked to commits, and the result JSON lacked model versus tool time and per-tool errors.
- Decision: the result JSON adds model_ms, tool_ms, num_tool_calls, num_tool_errors, tool_calls per tool, num_retries, model_fallback and budget_note (additive, documented in cli-contract.md); run-task.sh appends git trailers to each task commit: Torno-Model (resolved id), Torno-Alias, Torno-Runs, Torno-Turns, Torno-Cost, Torno-Duration, Torno-Session, Torno-Gate. An aggregation tool (T198) comes later, outside the core.
- Alternatives: OpenTelemetry export (a dependency; JSON is enough for now); git notes (not pushed by default, easy to lose); a separate metrics database (state outside the repo).
- Why: pillar 3; data not recorded today cannot be recovered later. Commits before T196 have no trailers.
- Reversible: yes (fields and trailers are additive).

## D-071 2026-12-08 tooling: torno-watch viewer in Go, outside the core (T200)
- Context: Edu wanted to follow running evals, tasks and single runs live (T172, T173) without growing torno.
- Decision: a separate binary `torno-watch` (like torno-eval), Go standard library with plain ANSI, logic in internal/watch that no core package imports; strictly read-only; inputs are the public formats only (session JSONL, stream-json); an active session is one whose flock is held. Only `--json` output is a stable contract.
- Alternatives: a Python script (needs a Python runtime for a product tool, no types, not in make check); a TUI library such as bubbletea (a new dependency against pillar 4); a web viewer (too much for the need).
- Why: one more binary in the same family, tested in CI, and a client of torno's own contract, which keeps that contract honest.
- Reversible: yes.

## D-072 2026-12-08 agent: keep the budget note (T194 eval)
- Context: A/B at max_turns 12 on the three hard scenarios, 18 runs per arm (coder and glm-flash, three passes).
- Result: with the note 10/18 passed, without 7/18; glm-flash 5/9 against 2/9, coder 5/9 both; cost per passed run lower with the note (coder $0.034 against $0.036, glm-flash $0.014 against $0.039).
- Decision: keep it as shipped. The sample is small; recheck in the next larger eval.
- Reversible: yes.

## D-073 2026-12-08 eval: default cheap models after the hard-scenario eval (T204)
- Context: the three harder scenarios (ini-config-merge, retry-backoff, cli-subcommands) against four models, three passes each, 36 runs, max_turns 40 and max_cost $0.30 ($1.20 total). Separates the models where the earlier 12/12 run did not (T195), and rechecks the budget note on a larger sample (D-072).
- Result: coder 8/9 (88.9%) at $0.0231 per passed run, glm-flash 8/9 (88.9%) at $0.0175, google/gemini-3-flash-preview 4/9 (44.4%) at $0.1154, qwen/qwen3-coder-next 0/9 (no cost per passed run; $0.0459 per run). Full tables in docs/ideas/cost-per-task.md.
- Decision: coder and glm-flash stay the default task models, glm-flash first for cost when both pass; gemini-3-flash and qwen3-coder-next are not used for tasks (5.0x to 6.6x the cost per passed run, or no passed run at all). Recheck when new models appear.
- Alternatives: keep gemini-3-flash as a mid tier between coder and the sonnet escalation (it passes 4/9 at 6.6x glm-flash, so there is no tier between them); a fourth model not in this run (no data).
- Reversible: yes.

## D-074 2026-12-08 eval: protocol for decisions and the study's recommendations (T207) (Edu)
- Context: the study docs/ideas/eval-strategy.md showed that D-072's 10/18 vs 7/18 is noise (p about 0.5) and that only 3 scenarios separated models.
- Decision: features that change model behaviour, and default models, are decided by the protocol of eval-strategy.md section 5 (scenario as the unit, at least 15 discriminating scenarios, 3 reps, bootstrap CI, pre-registered rule); "inconclusive" is an accepted result and keeps the simpler or cheaper option. Order: R1-R3 (labels, --reps, compare), R5 and R4 (Exercism as smoke tier, about 20 discriminating scenarios, a calibration pilot of about $4), then R7 and R8; R6 (replay of real tasks) is the next milestone; R10 (LLM judge) parked; R9 (read the worst transcripts after each eval) starts now.
- Correction to D-072: the budget note stays because it is cheap and harmless, not because the A/B proved it; it will be re-run by the protocol.
- Alternatives: keep deciding on small samples (decisions by noise); an LLM judge for pass/fail (not reliable).
- Reversible: yes.

## D-075 2026-12-08 design: pillar 4 becomes "small and understandable" (Edu)
- Context: about 16k lines of production Go and 22k of tests; "readable in an afternoon" no longer holds and chasing it would cut tests or features that earned their place.
- Decision: pillar 4 is "small and understandable": one job per package, documented boundaries, few dependencies, dead code removed (T209 audits it).
- Alternatives: keep the old wording (a goal nobody checks); cut tests to shrink the count (worse).
- Reversible: yes.

## D-076 2026-12-08 agent: `finish` tool for a structured result, deferred (proposal)
- Proposal: a `finish` tool (status done, partial, blocked or needs_input; summary; question; commit) feeding an `outcome` field in the result JSON and a new exit code; `unknown` when it is not called.
- Status: deferred. Reopen when the pool has 15 discriminating scenarios including 3 or 4 deliberately ambiguous ones, and measure it with the D-074 protocol: success on clear tasks must not drop, turns saved on ambiguous ones.
- Not a contradiction of D-057: that rejected a tool to save turns after green; this one is the contract with the harness and a way to stop and ask. Main risk: giving up early with `blocked`. It adds no permission. Compatibility with the v1 contract (D-035) to review when reopened. Structured outputs are supported by the task models, so a tool is chosen for consistency with the design, not capability.
- Reversible: yes.

## D-077 2026-12-08 scope: MCP client, hooks and skills out (Edu)
- Context: they were listed as candidates after milestone P.
- Decision: MCP client out (an MCP server runs on the host, outside bwrap, and would break the sandbox boundary); project hooks out (code from an untrusted repo, D-001; before and after a run is the harness's job); subagents stay out (the harness's job); skills only much later, as text in `.torno/skills` that runs nothing, and only if a task needs it.
- Alternatives: an MCP client inside the sandbox (servers need the host); user-only hooks (still the harness's job).
- Reversible: yes.

## D-078 2026-12-08 eval: dev and held-out scenario folders (Edu)
- Context: the pool mixed scenarios torno wrote with scenarios that have already run, with no line between them, so a leaked scenario could not be told from a memorised one.
- Decision: two roots, `eval/tasks/dev/` and `eval/tasks/heldout/`. Everything written by torno or already run is dev; heldout gets only new scenarios written by Claude. Every scenario carries a `meta.toml` with its creation date and, after T239, a canary.
- Alternatives: a private repository for heldout (friction, and nobody sees it yet).
- Reversible: yes.

## D-079 2026-12-08 eval: privacy of held-out runs (Edu)
- Context: held-out scenarios must not reach a provider that trains on or keeps the data, and the eval runs them through OpenRouter like every other scenario.
- Decision: trust OpenRouter for now, documented in docs/ideas/eval-privacy.md: provider `data_collection` deny and `zdr` exist, and coder, glm-flash, mimo-flash and sonnet qualify; free models do not. No code until something critical is at stake.
- Alternatives: implement the `zero_retention` config and the refusal rule now (N2 work without a current need).
- Reversible: yes.

## D-080 2026-12-08 eval: T233 calibration pilot and the pool after M
- Result: 15 scenarios x coder and glm-flash x 3 reps, 90 runs, $2.21. coder 40/45 (89%) at $0.032 per passed run; glm-flash 24/45 (53%) at $0.038 per passed run. 13 of 15 discriminate; csv-dialect and ini-config-merge go to smoke.
- Coder is better and cheaper per solved hard task, unlike the Exercism eval of D-073 where they tied. Plus T242: interval-set discriminates (3/3 against 1/3), and expr-eval and dep-resolver go to smoke ($0.24).
- Pool after M: 15 discriminating scenarios, the D-074 minimum.
- Reversible: yes (the tiers can move again with more data).

## D-081 2026-12-08 eval: mutation scenarios are not a held-out source (T240)
- Context: single-site mutations of internal/permission and internal/tool/builtin, generated from the tests (T230), were run as scenarios.
- Result: too easy: 13 of 14 passed 3/3 by both models (84 runs, $0.32); only mut-permission-adddir discriminated and is kept.
- Decision: mutation is not a source for heldout; the next sources are hand-written by Claude, then replay of history.
- Alternatives: multi-site mutations now (unmeasured).
- Reversible: yes.

## D-082 2026-12-08 config: coder is the default model, glm-flash its fallback (T249) (Edu)
- Context: the default task model and the fallback price ceiling were last fixed by D-073 on the Exercism scenarios, where coder and glm-flash tied.
- Evidence: on the 15 discriminating scenarios coder passes 88.9% against glm-flash 53.3%, effect +0.36, 95% CI [0.11, 0.58], sign test p 0.02, cost per passed run $0.032 against $0.038.
- Decision: coder is the default model and glm-flash its fallback; the fallback price ceiling rises from $0.40 to $0.50 per 1M output tokens so glm-flash qualifies (changes D-021 and D-024).
- Alternatives discarded: keep glm-flash as the default (it fails more and costs more per solved task); mimo-flash as the fallback (unmeasured).
- Reversible: yes.

## D-083 2026-12-08 eval: what held-out means and where it lives (Edu)
- Context: heldout must be a source that no decision or tuning has touched, and exposure to providers is already accepted (D-079).
- Decision: heldout means "never used to decide or tune"; because the repository is public since 2026-12-08, nothing from it (scenarios, history, replay of past tasks) can be heldout, and replay goes to dev.
- Decision: the heldout lives in a private repository (torno-heldout) and holds only scenarios written by Claude there.
- Known bias of replay as a source: only merged tasks are in the history.
- Alternatives discarded: replay as a heldout source (public history); submodule (publishes the private URL); encrypted folder (ciphertext public forever).
- Reversible: yes.

## D-084 2026-12-08 eval: the heldout is consulted only to close a hypothesis (Edu)
- Context: the heldout is scarce, and consulting it while a change is still being shaped would leak it into the design, which is exactly what D-083 rules out.
- Decision: the heldout is consulted only to close a hypothesis, never to iterate.
- Decision: each consultation is logged (date, hypothesis, runs, result) in heldout-log.md of the private repository.
- Alternatives discarded: consulting without a log (unrecoverable, and a silent way to iterate).
- Reversible: yes.

## D-085 2026-12-08 process: the repository is public (T252-T260) (Edu)
- Context: the T252 audit found no secrets in 289 commits and no reason to rewrite the history (nothing to purge, and a rewrite would change hashes and tags).
- Decision: MIT license; the 4 ambiguous scenarios retired to dev; personal paths scrubbed; the lead profile moved to user level; CI runs fork PRs with a read-only token and actions pinned by SHA; secret scanning, push protection, main protection and approval for outside contributors on.
- Decision: the author email stays in history (accepted).
- Alternatives discarded: a history rewrite (changes hashes, tags and every clone for nothing); Apache-2.0 (MIT chosen).
- Reversible: no (the visibility flip and the published history are not reversible).

## D-086 2026-12-08 eval: failures become tests, gate checks or dev scenarios (T250 and the "failures become scenarios" process)
- Context: T250 added the turns and edges subsets, and the process needed a rule for what each failure becomes.
- Decision: failures of torno's own code become Go tests or gate checks (T248 covers T231), not eval scenarios.
- Decision: model or agent failures that are repeatable (2 of 3 reps), attributable (not a bad spec), verifiable by a hidden test and not already covered become dev scenarios.
- Decision: the target subsets turns and edges (T250) judge H2/finish and H1 on the failures they target.
- Decision: detection from trailers and sessions is backlog for a future harness command.
- Reversible: yes.

## D-087 2026-12-09 eval: H1 rejected, the prompt's stated examples are not a test checklist (T266)
- Context: H1 (T245) was that a model fails boundary cases the prompt states; the rule "turn every stated example and edge case into a test" was A/B'd on the edges subset.
- Result: original 71.9% against 84.2%, effect -0.12 [-0.26, 0.02]; rescored with the fixed verifiers 87.7% against 91.2%, effect -0.04 [-0.16, 0.07], sign 2 against 4, and more turns (median 17 against 14).
- Decision: rejected, not adopted; the rule makes the model write tests for cases the verifiers already cover and costs turns.
- Alternatives discarded: keep it for the heldout only (no gain to confirm); narrow it to unstated edges (not what the hypothesis says).
- Heldout not consulted: the dev result already fails to support adoption.
- Reversible: yes.

## D-088 2026-12-09 eval: H2 no effect, not adopted (T267)
- Context: H2 (T245) was that external oracles (toml-test, tomllib, /tmp harnesses) cost turns the spec's own tests would not; the rule "the task statement is the only oracle" was A/B'd on the turns subset.
- Result: rescored 93.0% against 91.2%, effect +0.02 [-0.09, 0.12]; cost per pass ratio 0.82 [0.58, 1.27], and the turns subset cost ratio 0.54 [0.26, 0.98] on 3 scenarios only, a lead, not a result.
- Decision: not adopted; the pass rate is unchanged and the cost lead is too small and too narrow to claim.
- Alternatives discarded: adopt on the cost ratio (the interval crosses 1 and the subset is 3 scenarios).
- Heldout not consulted.
- Reversible: yes.

## D-089 2026-12-09 agent: H3 finish tool not adopted (T270, D-076 stays deferred)
- Context: the `finish` tool (D-076) was built on branch t270 and A/B'd on the turns subset (H3, T268).
- Result: rescored 87.7% against 91.2%, effect -0.04 [-0.16, 0.11], pass^3 63% against 79% (less consistent).
- Decision: not adopted; branch t270 is not merged and D-076 stays deferred. It may return as the harness's structured status, not as an agent prompt change.
- Alternatives discarded: merge and iterate on the blocked path (no measured gain and lower consistency).
- Reversible: yes.

## D-090 2026-12-09 eval: the instrument was fixed, not the agent (T271, T272, T273)
- Context: T271 studied the 37 failed runs of the baseline; 21 were the ambiguous verifiers demanding a literal '?' or 'blocked:', and 5 semver-range failures tested a rule the prompt did not state.
- Decision: the verifiers accept a stop stated in prose (T272); frozen-legacy's verifier rejects the go.mod ignore workaround, and semver-range states the range component rule in the prompt (T273).
- Why: the harness, not the agent, caused most of the apparent failures; the rescored baseline is 91.2% pass at $0.0297 per pass and is the number every H verdict uses.
- Alternatives discarded: leaving the verifiers strict (they would keep hiding real agent behaviour).
- Reversible: yes.

## D-091 2026-12-09 eval: compare keeps the two-stage bootstrap (T276)
- Context: an external review of `torno-eval compare` argued that the scenario-then-rep bootstrap is conservative.
- Decision: keep it: about 2% false positives and about half the power of a scenario-only bootstrap, but it errs toward no claim and changing it would make past verdicts incomparable.
- Decision: the output now prints the detectable effect (about ±11 pp at this size), the number of valid iterations and a cost-per-pass population note.
- Decision: use the eval for large effects (model choice, regressions); small prompt tweaks are not measurable with 19 scenarios; more power comes from more scenarios, not more reps.
- Reversible: yes.

## D-092 2026-12-09 process: stop iterating the agent, freeze torno after v0.5.0 and move to the harness (Edu)
- Context: H1, H2 and the finish tool all failed to show a gain under D-074 in the 19-scenario pool, which is too small to see prompt-sized effects.
- Decision: freeze the agent after v0.5.0 and move the work to the harness; evals become a regression guard before releases, not a search for improvements.
- Decision: real failures feed eval/candidates.md (T274): signals are turns out of range, exit not 0, a check or gate failed, a fix round or escalation, cost over 3x the median, and manual entry; promotion needs reproducibility from the parent commit, checkability by a test and no spec defect; weekly 15 min review, at most 2 or 3 promotions, calibration batches of about 5; promoted scenarios go to dev, heldout unchanged.
- Known defect: the candidates row is written into the main checkout and blocks close-task until committed.
- Alternatives discarded: keep iterating the agent on prompts (below the instrument's resolution); more reps per scenario (does not add scenario-level power).
- Reversible: yes.

## D-093 2026-12-09 security: protected paths the sandbox did not cover (T275, external review)
- Context: bwrap bound a protected path read-only only when it existed, so a sandboxed command could create CLAUDE.md, .envrc, .vscode or .github/workflows and the host later loaded or ran it.
- Decision: Bwrap.Run removes protected paths the call created (also on timeout or cancel) and returns the bash result as an error; .githooks (core.hooksPath runs it on push) and .mcp.json join the list; one list in internal/protect/paths.txt feeds permission, sandbox and gate.
- Open: nested protected names (sub/CLAUDE.md) are not removed by the sandbox; the permission layer asks for edit and write, and the gate catches them in the diff.
- D-019's known limit is closed by this.
- Reversible: yes.

## D-094 2026-12-09 security: seams fail closed (T278, external review)
- Context: three seams could pass a call that should have been refused.
- Decision: the gate sees gitignored protected paths; agent.New refuses a nil permission hook unless AllowAllTools; --max-cost with an unknown model cost warns once on stderr.
- Decision: the zero agent.Decision stays "allow" because it is the explicit allow answer of permission.Before; a nil hook is now impossible.
- Alternatives discarded: making the zero Decision deny (it would break the documented Before contract).
- Reversible: yes.

## D-095 2026-12-09 security: the gate runs worktree code in the sandbox (T280, external review)
- Context: the gate only half met D-044: the named-tests check and the eval smoke ran model code on the host, and commit, rebase and push of the worktree ran the worktree's .githooks.
- Decision: both checks now run through the torno sandbox with smoke files in the sandbox /tmp; worktree git uses the main checkout's core.hooksPath; a test fails if a gate step runs code or hooks of the worktree on the host.
- Rule: a new gate step that runs worktree code goes through the sandbox or does not exist.
- Open: .githooks/pre-push falls back to host make check when torno-stable is missing.
- Decision: run-task.sh and close-task.sh are frozen as the behaviour reference for the harness.
- Reversible: yes.

## D-096 2026-12-09 process: run-task and close-task are frozen (Edu, from the review)
- Context: the harness will take over running and closing tasks, and the scripts are the only complete description of that behaviour.
- Decision: no refactor of scripts/run-task.sh or scripts/close-task.sh; they are the behaviour spec of the harness's run and close.
- Alternatives discarded: refactor them now (would change the reference the harness is built from).
- Why: the harness must reproduce the current run and close behaviour exactly before it replaces them.
- Reversible: yes.

## D-097 2026-12-09 security: eval verify runs in the sandbox (T283)
- Context: eval verify.sh ran on the host even though worktree code goes through the sandbox (D-095), and a task could name $HOME as a sandbox root.
- Decision: verify.sh runs inside the torno sandbox; $HOME and its ancestors are refused as a sandbox root; the project config is read from the repo root.
- Decision: inside a torno sandbox verify.sh runs directly, detected from the kernel (user namespace and read-only root), with no environment marker.
- Decision: eval/mutate stays on the host: it only mutates the user's own module.
- Alternatives discarded: an environment marker (the model can set it) and refusing $HOME by name only.
- Reversible: yes.

## D-098 2026-12-09 security: gate paths, grep and the sandbox env (T284)
- Context: external review of the gate and the sandbox seams.
- Decision: gate paths are NUL-safe, grep follows no symlink while walking, verdict runs use a fresh GOCACHE in the sandbox /tmp (about +18 s per call), and the sandbox env is an allowlist.
- Open: the shared cache in interactive torno.
- Alternatives discarded: a shared host cache for verdict runs (writes of worktree code into the user cache).
- Reversible: yes.

## D-099 2026-12-09 security: host cleanup never follows symlinks inside the worktree (T285a)
- Context: Edu found and reproduced a parent replaced by a symlink that made the T275 removal delete outside the root.
- Decision: all host code acting on the worktree after a call goes through one os.Root walk.
- Alternatives discarded: resolving each removal path with filepath.EvalSymlinks (races with the swap and still misses the parent case).
- Reversible: yes.

## D-100 2026-12-09 security: protected names at any depth, deny rules bind bash (T285)
- Context: the sandbox guarded protected paths only at the top level and ignored the deny rules; Edu chose both fixes.
- Decision: existing nested protected paths and Edit/Write deny paths are bound read-only, Read deny paths are hidden, and new matches are removed after the call through the T285a walk; at most 256 mounts per call, fail closed above.
- Decision: the gate fails on files matching deny rules.
- Cost: about 6 ms per call here, 111 ms on 50k files.
- Known gaps: hardlinks to a hidden file, directories unreadable at scan time, Grep and Glob rules.
- Reversible: yes.

## D-101 2026-12-09 security: pre-push never runs make check on the host (T288)
- Context: the pre-push hook fell back to host make check when torno-stable was missing, so worktree code could run outside the sandbox (D-095).
- Decision: the hook refuses when torno-stable is missing and uses a fresh GOCACHE in the sandbox.
- Alternatives discarded: keeping the host fallback (the only remaining host execution of worktree code in the gate path).
- Reversible: yes.

## D-102 2026-12-09 process: --write-scope deferred, widen the spec template first (T287, Edu)
- Context: Edu approved --write-scope for v0.5.0 with conditions, and T287 measured how often tasks wrote outside their spec's paths (docs/ideas/write-scope-history.md).
- Result: 11 writes outside paths:, 0 cheating, 6 of them a paths: line that forgot a needed file.
- Decision: widen the spec template first (the package's _test.go and testdata by default), then add the flag.
- Decision: the principle is kept: torno enforces the scope, the gate re-checks it as redundancy.
- Alternatives discarded: adding the flag now (it would fail legitimate runs on an incomplete spec).
- Reversible: yes.
