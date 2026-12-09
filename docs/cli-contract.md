# torno CLI contract

This is what scripts and the harness may rely on. Decisions: D-033 (no compatibility before the first tag), D-035 (this contract), D-041 (releases).

**Stability:** since the first tag (`v0.1.0`), everything marked *stable* changes only in a new minor version and after one minor version of deprecation. *Unstable* items may change in any release.

## Invocation

```
torno -p TASK [flags]          run one task headless (the only run mode)
torno models [flags]           list the catalog and the configured aliases; never calls a model
torno sandbox -- CMD [ARG...]  run one command in the bash sandbox, no network; exit code is the command's
torno --version | -V           one line: torno <version> (<rev7>[, dirty])
torno -h | --help              help to stdout, exit 0
```

`-p` takes the next argument as the prompt. A prompt that starts with `-`, and any argument after the prompt, are usage errors.

### Flags of `torno -p` (stable)

| flag | value | default | meaning |
| --- | --- | --- | --- |
| `-p` | text | required | the task |
| `--model` | alias or provider id | `default_model` | primary model; fallbacks come from the alias |
| `--max-turns` | int ≥ 1 | config (50) | model calls per run |
| `--max-cost` | dollars ≥ 0 | config (0 = unlimited) | budget per run |
| `--output-format` | `text` \| `json` \| `stream-json` | `text` | see Output |
| `--permission-mode` | `plan` \| `ask` \| `edit` | config (`ask`) | profile (D-030); an old name on the flag is a usage error (exit 64), in the config a setup error |
| `--allow` | rule, repeatable | none | allow rule, e.g. `Bash(go test *)` |
| `--add-dir` | dir, repeatable | none | extra read-only directory (D-027) |
| `--resume` | session id | none | continue that session |
| `--continue` | none | off | continue the newest session of this directory |
| `-v`, `--verbose` | none | off | one line per event on stderr |
| `--quiet` | none | off | no usage line on stderr in text mode |
| `--debug` | none | off | debug-level log file |

Environment variables:
- The provider's `api_key_env` (e.g. `OPENROUTER_API_KEY`). It is never logged.
- `XDG_STATE_HOME`, for sessions and logs.
- `XDG_CONFIG_HOME`, for the user config.
- `XDG_CACHE_HOME`, for the model catalog cache and, in proxy mode, the module cache (`torno/gomod`).
- `NO_COLOR`.

## torno sandbox (stable)

```
torno sandbox -- CMD [ARG...]
```

Runs one CMD inside the same bubblewrap sandbox the bash tool gets (D-044): the working directory is writable, the rest of the file system is read-only, and there is no network, whatever `sandbox_network` says.

- CMD and its arguments are passed as argv, with no shell interpretation.
- stdout and stderr are the command's, untruncated.
- Before the required `--` only `-h`/`--help` is accepted (usage to stdout, exit 0). A missing `--`, a missing CMD or an unknown flag prints `torno sandbox: <problem>` and `run 'torno sandbox -h' for usage` on stderr and exits 64.
- A protected path (`.git`, `.githooks`, `AGENTS.md`, `.github/workflows`, ...: the list in `internal/protect/paths.txt`), at any depth of the working directory, and a path an Edit or Write deny rule of the effective config matches, is read-only inside the sandbox when it exists. One the command created is removed when it ends, and one stderr line `torno sandbox: protected or denied path created by this command and removed: ...` names it; the exit code stays the command's. Read deny rules hide the matching path inside the sandbox: a file reads as `Permission denied`, a directory is empty. The same holds for the bash tool of `torno -p`. A call with more than 256 such mounts fails before the command runs (exit 1 here; an error result for the model in `-p`).
- Exit code: the command's own exit status, 0 to 255. 1 when the sandbox is off or unusable, or when the working directory is `$HOME` or contains it (see below), in which case the command never runs on the host. 64 for a usage error.
- Working root: with the sandbox on, torno (`-p` and `torno sandbox`, and the sandbox layer itself) refuses a working directory that is `$HOME` or one of its ancestors, `/` included: the writable root would be mounted over the home, so `~/.ssh`, `~/.bashrc` and the rest could be read and changed. The message names the problem (`the working directory ... is your home directory or contains it ...`), nothing runs, and the exit code is 1, as for any setup error (in `-p`, with the error result object). With `sandbox = "off"` there is nothing to protect and the check does not apply.

## torno-watch (unstable, read-only)

A separate binary, `cmd/torno-watch`, that renders one session or one stream-json run for a human. It never writes, locks for writing, deletes or renames anything, never calls a model and never runs torno: it reads session JSONL and stream-json, ignoring unknown fields and unknown line or event types.

```
torno-watch [--since D] [--active] [--json] [--wide] [--flat]   list sessions from the last 24 h
torno-watch ID|PATH [--no-follow] [--thinking M]                show one session, following it while active
torno-watch - [--thinking M]                                    render a stream-json run from stdin
torno-watch --version | -V                                      one line: torno-watch <version> (<rev7>[, dirty])
torno-watch -h | --help                                         help to stdout, exit 0
```

Flags may come before or after the `ID|PATH|-` argument; `--` still ends the flags.

- The listing is a table with a header row and aligned columns (plain spaces, no tabs): `STATE`, `ID`, `AGE`, `MODEL` (short id, provider prefix dropped), `TITLE`, `TURNS`, `COST` and `END`, plus `CWD` (home-shortened) with `--wide`. `TITLE` is the first non-empty line of the first user message, stripped of leading `#` and spaces and cut to 50 runes; `END` is the end reason and, for an error ending, a hint from the last failed tool result or assistant message, cut to 40 runes.
- Active sessions come first and are highlighted (bold green on a TTY); after them the groups, then the ungrouped sessions, newest first. A batch of `torno-eval-<digits>` runs started within two minutes of each other shares an `eval batch, N runs, <end reason counts>, $total` header; other `torno-t<digits>` worktrees share a `task t<digits>` one. `--flat` disables grouping. A footer line closes the listing: `N sessions, M active, $total`.
- `--active` keeps only active sessions; `--json` writes one object per session instead (no table, groups or footer), with `id`, `path`, `active`, `model`, `cwd`, `title`, `turns`, `cost_usd`, `end_reason` and `modified`.
- Showing prints a header block first (title, model, cwd, started and, for a finished session, the end line with reason, turns, cost and duration) and then the session; it follows an active session (polling 500 ms) until its `end` line or Ctrl-C, and `--no-follow` always prints and exits.
- `--thinking` is `off`, `short` (default, four lines) or `full`.
- Colours only when stdout is a TTY and `NO_COLOR` is unset; otherwise plain text.
- The human output is for humans and is not part of the stable contract. `--json` is.
- Exit codes: `0` ok, `1` runtime error (message on stderr), `2` usage error; for `torno-watch -` also `1` when the result is an error and `2` when the stream ends without a result.

## torno-eval (unstable)

A separate binary, `cmd/torno-eval`, that runs every scenario under `--tasks` against every model — one copy of the scenario repository and one `verify.sh` per run — and writes one JSONL row per run.

```
torno-eval [flags]
torno-eval compare A.jsonl B.jsonl [flags]
torno-eval --version | -V
```

| flag | value | default | meaning |
| --- | --- | --- | --- |
| `--tasks` | dir | `eval/tasks/dev` | scenario root: one directory per scenario |
| `--tier` | `smoke`, `discriminating` or `all` | `all` | which scenarios of the root to run: `smoke` is the contaminated and easy tier of `eval/tasks/dev` (the Exercism exercises and the old easy scenarios, R5), `discriminating` is every other scenario |
| `--models` | comma-separated list | the model torno is configured with | models, aliases or raw ids |
| `--torno` | path | `torno` from `PATH` | the binary the runs start |
| `--torno-arg` | arg, repeatable | `--permission-mode edit` | extra torno argument |
| `--max-turns` | int ≥ 0 | 30 | model calls per run |
| `--max-cost` | dollars ≥ 0 | 1.00 | budget per run, enforced by the harness |
| `--timeout` | duration | none | limit for each torno run and for `verify.sh` |
| `-j` | int ≥ 0 | one per model | runs in flight |
| `--per-model` | int ≥ 1 | 1 | most runs of the same model at once |
| `--reps` | int ≥ 1 | 1 | repetitions of every (scenario, model) pair |
| `--seed` | int ≥ 0 | derived from the time | seed of the run order; the same seed replays the same order |
| `--arm` | free text | `""` | label of the batch, copied to every row |
| `--jsonl` | file | `~/torno-results/eval-<timestamp>.jsonl` | results file, `-` for stdout |
| `-v`, `--verbose` | | off | one start line per run and its live output |
| `-V`, `--version` | | | version to stdout, exit 0 |
| `-h`, `--help` | | | usage to stdout, exit 0 |

- The queue is every `(scenario, model, rep)` triple, shuffled with `--seed`; `-j` and `--per-model` bound how many runs are in flight, not the order of the queue. The seed is printed on stderr when the run starts and stored in every row, so a batch can be reproduced.
- `--tier` filters the scenarios found under `--tasks` by name: `smoke` keeps the names the smoke list of `eval/tasks` holds, `discriminating` keeps every other scenario and `all` keeps them all. A root with no scenario of the tier is a setup error (exit 1). The default `--tasks` is the dev root `eval/tasks/dev`; the held-out scenarios of `eval/tasks/heldout` are never a default.
- `verify.sh` runs in the temp copy of the scenario repository, after a run that ended without an error, with the environment variable `TORNO_FINAL` set to the path of a file that holds the `result` text of the run: its final assistant message, empty when the run reported none. The file is written next to the copy, outside it, and removed after `verify.sh`; a scenario that judges what the model said, not only what it changed, reads it.
- `verify.sh` runs the code the model wrote, so it runs in the bash sandbox, never on the host: only the copy is writable, there is no network, `TORNO_FINAL` is readable, and only a short list of variables (`PATH`, `HOME`, locale, the Go location ones) is inherited, so no API key reaches it. `GOPROXY=off` and `GOFLAGS=-mod=mod` are set. The sandbox is checked before the run starts: without usable bubblewrap (or on a platform without it) the run is a `setup_failed` row and neither `torno` nor `verify.sh` runs. When `torno-eval` itself already runs inside a torno sandbox (detected from the kernel, not from an environment variable: a user namespace other than the initial one and a read-only root file system; bubblewrap cannot nest), `verify.sh` runs directly, confined by that outer sandbox.
- The report is one JSONL row per run, in queue order, whatever order the runs finish in. Rows are additive: readers must ignore unknown fields.
- Exit codes are in the Exit codes section below (0, 1, 64, 130).

### JSONL row (unstable)

| field | meaning |
| --- | --- |
| `scenario` | scenario name: the directory under `--tasks` |
| `model` | model that answered; the configured model when `--models` was not given |
| `arm` | the `--arm` label of the batch, `""` when it has none |
| `rep` | 1-based repetition inside the batch (`--reps`) |
| `seed` | the order seed of the batch (`--seed`) |
| `pass` | `true` when the run passed its `verify.sh` |
| `cancelled` | `true` on a run a signal interrupted instead of failing it; absent otherwise |
| `turns` | model calls |
| `turns_after_green` | assistant messages after the first green check (D-046); `-1` when the run made none |
| `compactions` | compactions of the run |
| `input_tokens`, `output_tokens`, `cached_tokens`, `cost_usd` | usage of the run |
| `duration_ms` | how long torno ran |
| `model_ms`, `tool_ms`, `num_tool_calls`, `num_tool_errors`, `num_retries`, `model_fallback`, `budget_note` | the run metrics of the result object, copied from the result line; zero values when the run reported none |
| `session_path` | the run's session file |
| `torno_version` | the `torno --version` line of the binary that ran it |
| `fail_reason` | machine-readable reason of a failure, `""` on a pass |
| `error` | full error text, present only when the run failed |

`fail_reason` is one of:

| value | when |
| --- | --- |
| `""` | the run passed, or a signal cancelled it (a cancelled run is not a failure; `cancelled` is `true`) |
| `verify_failed` | the run ended and its `verify.sh` failed |
| `max_turns` | the run reached `--max-turns` (`error_max_turns`) |
| `max_cost` | the run reached a cost budget, the harness's or torno's own (`error_max_cost`) |
| `timeout` | the run, or its `verify.sh`, reached `--timeout` |
| `torno_error` | the run ended in an error: `error_during_execution`, `error_loop_detected`, `error_denied_streak`, or a stream that ended without a result line |
| `setup_failed` | the harness never started the run: the temp copy, the git repository, the prompt or the torno binary |

### compare (unstable)

```
torno-eval compare A.jsonl B.jsonl [--metric pass|cost] [--subset NAME] [--boot N] [--seed N] [--json]
```

`A.jsonl` and `B.jsonl` are the result files of two arms run on the same scenarios (two `torno-eval` batches, split by `--arm`). Their scenarios are compared pairwise; flags may follow the two files.

| flag | value | default | meaning |
| --- | --- | --- | --- |
| `--metric` | `pass` \| `cost` | `pass` | metric of the paired effect and of the verdict |
| `--subset` | `edges` \| `turns` | none | restrict the comparison to the scenarios of one target subset of `eval/tasks` (T250); the report names it in a header line |
| `--boot` | int ≥ 1 | 2000 | bootstrap resamples |
| `--seed` | int ≥ 0 | 1 | seed of the bootstrap, printed |
| `--json` | | off | one JSON object instead of the table |

- A run the harness cancelled (`"cancelled": true`) is neither a pass nor a failure: it is out of the runs, the repetitions, the pass rates and the costs of the analysis.
- Per arm: the scenarios, their repetitions, the runs, the pass rate, pass^k (the fraction of the arm's scenarios whose every repetition passed, where k is the repetitions of that scenario), the cost per passed run (total cost / passed runs, `-` when there is none) and the median turns.
- The paired analysis is over the scenarios present in both files; the scenarios present in one file only are listed (`only in A:`, `only in B:`) and excluded. Per paired scenario: repetitions and passed runs per arm, pass rate per arm, the difference B - A in percentage points (always the pass-rate difference, whatever `--metric`), a flaky marker (the repetitions of the scenario disagree within an arm) and the cost per passed run per arm with the ratio B/A.
- The effect is the mean of the per-scenario differences B - A: pass rates with `--metric pass` (default), cost per passed run with `--metric cost` (the scenarios where either arm has no passed run do not take part). Its 95% interval comes from a clustered bootstrap: each of the `--boot` iterations resamples the paired scenarios with replacement and then the repetitions within every chosen scenario, and the interval is the percentile interval of the resampled effects. The same resamples give the interval of the cost per passed run ratio B/A (the ratio of the sums of the resampled runs); the ratio itself is the two arms' total cost per passed run, over all of their rows.
- The sign test counts, over the paired scenarios, how many are better in B, better in A and tied (pass rates), with the exact two-sided binomial p over the non-ties (`1` when there is none).
- The output is a plain table for humans and the summary lines. After the effect line comes `detectable: only effects of about ±X pp or more`, where X is half the width of the 95% CI of the pass effect in percentage points, rounded to the nearest point (the line is printed with `--metric pass` only: points of a pass rate say nothing about a cost effect). Then one line per effect, `bootstrap: N of M iterations valid` for the effect and `bootstrap: cost ratio N of M iterations valid` for the cost ratio (M is `--boot`); a line whose N is below 95% of M adds `(CI from a subset)`, because the iterations that defined no value are out of the interval. Where the cost per passed run is printed per arm, the report notes that the per-arm figure is over every scenario the arm ran and that a scenario shows it only where that arm solved it, while the ratio covers all paired scenarios. The last two lines are exactly `flaky scenarios: N` (paired scenarios whose repetitions disagree within an arm) and the verdict: `difference detected` when the effect interval excludes 0, `no difference detected (CI includes 0)` followed by `(smaller effects are not visible with this sample)` when it includes 0, `inconclusive: no paired scenarios` when the two files share no scenario and `inconclusive: CI undefined` when the paired scenarios define no effect interval.
- `--json` prints one object instead (one line) with `metric`, `boot`, `seed`, `arms` (label, file, scenarios, reps, runs, passes, pass_rate, pass_k, cost_usd, cost_per_pass, median_turns), `only_a`, `only_b`, `paired`, `scenarios` (one entry per paired scenario, with reps, passes, pass rates, diff, costs and flaky), `effect` and `effect_ci`, `effect_valid_iterations` and `cost_ratio_valid_iterations` (how many of the `boot` iterations defined each interval, the rest being out of it), `detectable_pp` (the X of the report line, `null` when the metric is not `pass` or the interval is undefined), `cost_ratio` and `cost_ratio_ci`, `sign` (b_better, a_better, tie, p), `flaky_scenarios` and `verdict` (the bare verdict, without the note the text report adds to it). A number the data does not define is `null`.
- `--subset` restricts the comparison to the scenarios of one target subset of `eval/tasks` (the measured-improvement hypotheses, T250): `edges` or `turns`. The rows of any other scenario are left out of both arms — neither paired nor listed as only in one file — and the report opens with a line naming the subset. An unknown name is a usage error (64).
- Exit codes: 0 the analysis ran, 1 a result file could not be read, 64 a usage error.

## Output streams (stable)

- **stdout** carries only the product:
  - In `text`: the final answer.
  - In `json`: one result object.
  - In `stream-json`: one JSON object per line, ending with the result object.
  - After a failed run in `text` mode, any partial answer is still printed. The error itself goes to stderr.
- **stderr** carries everything else:
  - Warnings and errors, as `level=… msg=…`.
  - `torno: warning: cost of <model> is unknown; --max-cost cannot be enforced`, once per run, after the first model call, when a budget is set and the model is not free but the provider reported no cost and the catalog has no price for it (the budget would never fire). It is not in the result JSON.
  - Usage errors, as `torno: <message>` and then `run 'torno -h' for usage`.
  - The `text` mode usage line (`model=… tokens in=… out=… cached=… cost=$…`).
  - `-v` lines.
- **Colours:** only when the stream is a TTY and `NO_COLOR` is unset.

## Exit codes (stable)

| code | subtype in the result | meaning |
| --- | --- | --- |
| 0 | `success` | the model finished (`stop`) |
| 1 | `error_during_execution` | provider, setup, session or output error; unknown finish reason; truncated response (`length`) |
| 2 | `error_max_turns` | `--max-turns` reached |
| 3 | `error_max_cost` | `--max-cost` reached (checked before each model call; the last call may overrun) |
| 4 | `error_loop_detected` | the same tool call failed with the same output 3 times in a row |
| 5 | `error_denied_streak` | 5 tool calls in a row were denied |
| 64 | none | command-line usage error (`EX_USAGE`), including `--resume` with `--continue` or with an invalid session id; stderr only, no result object |
| 130 | `cancelled` | SIGINT or SIGTERM, at any point |

Anything not in this table is a bug. A denial on its own never changes the exit code: denials are counted.

`torno-eval` exits 0 when every run completed, whatever passed. It exits 1 on a setup error, 64 on a usage error and 130 on cancel.

## Result object (stable)

It is written for `json` and `stream-json` for every run, and for every error after flag parsing, setup errors included.

```json
{"type":"result","subtype":"success","is_error":false,"result":"…","error":"…",
 "num_turns":3,"num_denials":0,"num_compactions":0,"duration_ms":4210,
 "model_ms":3800,"tool_ms":410,"num_tool_calls":4,"num_tool_errors":1,
 "tool_calls":{"bash":{"calls":3,"errors":1},"read":{"calls":1,"errors":0}},
 "num_retries":1,"model_fallback":"","budget_note":false,
 "total_cost_usd":0.0012,
 "usage":{"input_tokens":0,"output_tokens":0,"cached_tokens":0,"cache_write_tokens":0,"reasoning_tokens":0,"cost_usd":0},
 "model":"deepseek/deepseek-v4.1-flash","session_id":"…","session_path":"…"}
```

- `error` is present only when `is_error` is true.
- `num_denials` counts every denied tool result, from a deny rule or from an ask in `-p`.
- Every other field is always present, with 0 (or `{}`) when the run had none of it.
- `model_ms` is the wall time spent waiting on the model, retries included; a compaction summary is not counted.
- `tool_ms` is the wall time spent running tools.
- `num_tool_calls` counts the tool calls the loop gave a result to; a denied or malformed call is one of them, the calls skipped after a stop are not.
- `num_tool_errors` counts the tool results with `is_error` true; a denied or malformed call is one of them.
- `tool_calls` is per tool name, `{"calls":n,"errors":n}`, and `{}` when no tool ran.
- `num_retries` counts the provider retries (the `retry` events).
- `model_fallback` is the model fallen back to, `""` when none.
- `budget_note` is true when the budget note was appended to a tool result.

## stream-json events

Each event is one line `{"type":"<snake_case>", …}`. Types are *stable*; extra fields may be added, and readers must ignore unknown fields and unknown types.

| type | fields |
| --- | --- |
| `system` | `subtype:"init"`, `session_id`, `session_path`, `model`, `permission_mode`, `cwd`, `torno_version`. Always first |
| `text_delta` | `text` |
| `reasoning_delta` | `text` |
| `tool_call_start` | `call{id,name,input}` |
| `tool_result` | `call`, `result{content,is_error}`, `denied` |
| `usage_update` | `usage` (as in the result) |
| `compacted` | `before`, `after` (estimated tokens) |
| `truncated` | `dropped` (tool calls dropped because their arguments did not finish) |
| `retry` | `attempt`, `wait_ms`, `discarded`, `error` |
| `model_fallback` | `from`, `to`, `from_price`, `to_price` (USD per 1M output), `discarded`, `error` |
| `permission_request` | `call`, `reason` |
| `error` | `error` |
| `result` | the result object; always last |

If `discarded` is true, the consumer drops the deltas received since the last `tool_result`, `retry` or `model_fallback`.

`truncated` means a turn hit the output token limit and the loop continues instead of ending: the partial text stays, every tool call whose arguments did not finish is dropped (never run), and the model is asked to send the work again in smaller pieces. After 2 consecutive truncated turns the run ends as before, with reason `length` (exit 1), and no `truncated` event is written for that last turn.

## Session files (unstable format, stable location)

- Location: `$XDG_STATE_HOME/torno/sessions/<project-dir>/<session_id>.jsonl`, with `~/.local/state` as the default.
- Each line is `{"v":1,"type":…,"id":…,"parent_id":…,"time":…,"data":…}`.
- Types: `meta`, `message`, `compaction`, `usage`, `end`. The end-record fields come from D-039.
- Readers reject `v > 1` and must ignore unknown fields.
- The format is documented in docs/architecture.md and may gain fields in any release.

## Configuration (stable keys)

- The keys and layers are in `internal/config/config.example.toml`, which is embedded as the defaults and is the reference.
- Layers: defaults < `~/.config/torno/config.toml` (user, trusted) < `.torno/config.toml` (project, restricted, D-001/D-002/D-043) < flags.
- The project file is `.torno/config.toml` in the project root: the nearest directory from the working directory upwards that holds `.git` (a file in a worktree). The search stops before `$HOME` (neither it nor anything above is a root); with no root found, the file is read from the working directory itself. Running from a subdirectory of a repository therefore keeps the repository's rules.
- API keys only come from environment variables.
- `network_allow` (user layer, list of strings): destinations the sandbox may reach through torno's egress proxy. Entries are `host`, `*.suffix`, `host:port` or an IP literal, port 443 by default; empty or absent means no network. There are no default domains. A project file may only narrow the list (the two are ANDed, never merged), and `network_allow = []` there turns the network off. `sandbox_network = true` with a non-empty list is a setup error. In proxy mode `GOMODCACHE` is a torno-owned directory, writable, at `$XDG_CACHE_HOME/torno/gomod` (default `~/.cache/torno/gomod`), never the user's own module cache; allow `proxy.golang.org` and `sum.golang.org` for Go modules.
  - Active in the `ask` and `edit` profiles when bash runs in the bubblewrap sandbox: the sandbox keeps its own network namespace and the only way out is the proxy, with `HTTPS_PROXY` (and the other proxy variables) set inside. `bash` is still auto-allowed in `edit`, as with no network. `plan` never has network, and neither does `torno sandbox -- CMD`. Without bwrap (`sandbox = "off"`) the key has no effect and torno says so once on stderr at startup.
  - What it guarantees: only HTTPS tunnels (`CONNECT host:port`) to listed destinations; the proxy resolves names, so there is no DNS inside the sandbox; loopback, link-local (cloud metadata), multicast, private (RFC 1918, CGNAT, ULA) and the host's own addresses are refused unless an IP literal is listed; anything else gets `403`. The run's workspace note tells the model the network is limited (up to 10 entries).
  - What it does not: no plain `http://` and no other protocol (ssh, raw TCP, UDP); tools that ignore the proxy variables just fail. Every allowed host can receive whatever the model sends, including what the sandbox can read, and traffic inside the tunnel is not inspected.
