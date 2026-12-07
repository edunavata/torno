# Decisions

One entry per decision: date, task, context, decision, alternatives, why, reversibility. "(Edu)" marks decisions Edu took.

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
- Context: what the sandbox allows.
- Decision: writes only in the working directory and /tmp; protected paths (.git, .torno, .claude, AGENTS.md, CLAUDE.md, .envrc, .github/workflows, .vscode) are read-only inside it; network off by default, `sandbox_network = true` in the user config turns it on. The project config cannot set `sandbox` or `sandbox_network`.
- Alternatives: network on by default.
- Why: same model as Codex; a cloned repository must not be able to turn the sandbox off.
- Reversible: yes.

## D-018 2026-12-05 T28: Linux only for now (Edu)
- Context: design.md planned bubblewrap on Linux and Seatbelt on macOS.
- Decision: only bubblewrap now; Seatbelt is a later task.
- Alternatives: both platforms at once.
- Why: development is on Fedora and CI is Ubuntu, so Seatbelt could not be tested.
- Reversible: yes.

## D-019 2026-12-05 T28: sandbox details
- Context: technical choices inside the sandbox.
- Decision: `--new-session` against TIOCSTI keystroke injection; `--unshare-all` with `--die-with-parent`, so killing the process group still stops everything; GOCACHE moves to /tmp/torno-go-build because the host cache is read-only; CI installs bubblewrap and lifts the AppArmor user namespace restriction so the sandbox tests really run.
- Known limit: a protected path that does not exist yet (for example .git before `git init`) is not mounted read-only, so the command that creates it can write into it during that call.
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

## D-029 2026-12-06 T115: allow `bash ask.sh` in the eval defaults only (proposed)
- Status: proposed; no code change until it is approved.
- Context: the stdin-prompt scenario asks the model to fix `ask.sh`, whose behaviour depends on standard input, so the only check is `bash ask.sh <<< 'y'`. T91 shows 38 `bash ask.sh` denials in 5 sessions, 0 `A` and 38 `N`, e.g. 4644602f t8 and 3aae7096 t8: `defaultTornoArgs` of `cmd/torno-eval` allows only the Go toolchain, and every attempt is a "no rule allows this call" denial that burns turns on variants.
- Decision: append `--allow 'Bash(bash ask.sh *)'` to `defaultTornoArgs`, and nowhere else. The wildcard form also matches the bare `bash ask.sh`.
- Alternatives: leave the scenario unable to run its own script; allow `Bash(bash *)` or `Bash(*)` in the eval defaults; widen `torno` defaults or `scripts/run-task.sh` too.
- Why: the narrow rule returns the approach the scenario is meant to exercise, instead of a denial on every variant. The consequence, accepted here, is that the model runs code it just wrote, inside the eval temp directory and inside the bash sandbox (D-007, D-028). `torno` defaults and `run-task.sh` keep their rules, so an interactive or task run never runs a freshly written script without asking.
- Reversible: yes, drop the one `--allow` pair.
