# Where the discriminating eval scenarios should come from (T229)

Research only, no code change. Written against main at 3e5db3f. A scenario is
`eval/tasks/<name>/` with `repo/` (starting code), `prompt.md`, `verify.sh` (the
hidden check, copied in at verify time) and `solved/`. `torno-eval` runs `torno -p`
per scenario and then `verify.sh`. Only 3 of 30 scenarios separate models (T207,
D-073); the bottleneck is the scenario pool. This compares the two candidate
sources: replay of this repository's own task commits, and deterministic mutation
of `internal/permission` and `internal/tool`.

## Source (a): replay of history

Method: for every file in `docs/specs/` (skip `docs/specs/legacy/`) the task number
gives the task commit (`git log --grep "(T<N>)"`); the `_test.go` files that commit
added or changed are the verifier; the parent commit plus the spec is the prompt.
Convertible means the commit's tests fail on the parent and pass on the commit. A
`-fix1` spec belongs to the same task and the same (squashed) commit as the main
spec. The 9 duplicated-task specs are kept as separate rows as asked.

| spec | task | commit | test files added/changed | conv. | reason |
| --- | --- | --- | --- | --- | --- |
| t156 | T156 | 8d8f327 | builtin/edit, similar | yes | new feature (tolerant match + similar.go); new symbols (white-box) |
| t156-fix1 | T156 | 8d8f327 | builtin/similar, edit | yes | same commit; CPU-bound test |
| t157 | T157 | d980563 | builtin/edit, filestate, write | yes | new error text; existing symbols; assertion fails on parent |
| t157-fix1 | T157 | d980563 | builtin/filestate, write | yes | same commit; text fix |
| t158 | T158 | bdee3eb | none | no | docs only (idle-timeout analysis) |
| t159 | T159 | 5718bbc | none | no | docs only (turns-after-green analysis) |
| t159-fix1 | T159 | 5718bbc | none | no | same commit; python + docs |
| t161 | T161 | 96f5fe0 | none | no | eval data only (widens an idle margin) |
| t163 | T163 | bfe6bfb | none | no | docs only (polish-impact) |
| t164 | T164 | 79ffa5c | none | no | docs/release only |
| t165 | T165 | 929f332 | eval/green_test | yes | behavior fix; new helper greenOutput (white-box) |
| t165-fix1 | T165 | 929f332 | eval/green | yes | same commit; vacuous-green rule |
| t166 | T166 | 14fce76 | none | no | docs only (tasks/decisions) |
| t167 | T167 | a2e8da0 | none | no | docs only (decisions, sandbox diagram) |
| t168 | T168 | 784a518 | shell/bwrap_linux_test | yes | env-strip fix; existing symbols |
| t169 | T169 | 4afcc9a | builtin/bash_test | yes | seccomp note; new symbol |
| t171 | T171 | f84d0e8 | cmd/torno/compact_e2e, agent/prompt | yes | workspace note; new helper (white-box) |
| t171-fix1 | T171 | f84d0e8 | agent/prompt, cmd/torno | yes | same commit; note made true |
| t179 | T179 | 86f70f0 | config/config_test | yes | network_allow key; new field |
| t181 | T181 | 238c4e7 | cmd/torno/session, shell/bwrap_proxy, shell/local_unix, builtin/bash | yes | proxy-denial report; new symbol |
| t181-fix1 | T181 | 238c4e7 | builtin/bash | yes | same commit; note text |
| t183 | T183 | 914bf79 | cmd/torno/adddir, cli_contract, session, config/config, openai/client, openai/stream | yes | clearer errors; existing symbols |
| t183-fix1 | T183 | 914bf79 | openai/stream | yes | same commit; SSE first-line |
| t186 | T186 | bcd68a8 | eval/tasks/ini-config-merge/{repo,solved} | no | eval scenario only; no main-module test |
| t187 | T187 | 7ba5629 | none | no | eval scenario only (verify.sh) |
| t188 | T188 | 1f82891 | none | no | eval scenario only (verify.sh) |
| t189 | T189 | 9945254 | none | no | docs only (cost per task) |
| t190 | T190 | 9e2545d | none | no | docs only (CHANGELOG) |
| t192 | T192 | 20fbaeb | netproxy/connect, shell/bwrap_proxy_linux | yes | log-level fix; existing symbols |
| t192-proxy-deny-info | T192 | 20fbaeb | netproxy/connect, shell/bwrap_proxy_linux | yes | same commit |
| t193 | T193 | e79f717 | none | no | scripts only (keep specs in repo) |
| t193-specs-in-repo | T193 | e79f717 | none | no | same commit; run-task.sh |
| t194-budget-note | T194 | 76b62b5 | agent/agent_test | yes | budget note; new helper (white-box) |
| t195-harder-scenarios | T195 | 069a3d9 | eval/tasks/ini-config-merge/{repo,solved} | no | eval data only; hardens scenarios |
| t196-result-metrics | T196 | 7874222 | agent/agent, agent/metrics, ui/headless/headless | yes | run metrics; existing symbols |
| t197-commit-trailers | T197 | 73e4e65 | none | no | scripts only (git trailers) |
| t199-arch-metrics | T199 | 9d81d53 | none | no | docs only (architecture) |
| t200-torno-watch | T200 | 70f469a | cmd/torno-watch/main, watch/follow, imports, list, render, stream | yes | new package + binary; all new symbols (white-box) |
| t201-rebuild-watch | T201 | 2df05be | none | no | scripts only (close-task) |
| t202-watch-ux | T202 | ad2d03d | cmd/torno-watch/main, watch/follow, list, render | yes | watch UX; new helpers (white-box) |
| t203-close-day | T203 | f0814fe | none | no | docs only (CHANGELOG, D-073) |
| t205-flaky-inflight | T205 | b54f08c | netproxy/transport_linux | no | test-only flakiness fix; no new behavior |
| t210-eval-labels-reps | T210 | 4757fad | cmd/torno-eval/main, eval/eval, eval/report | yes | labels + reps; new helpers (white-box) |
| t211-scenario-semver-range | T211 | 829c834 | none | no | eval scenario only |
| t212-scenario-lru-ttl-cache | T212 | 4d9b08d | none | no | eval scenario only |
| t213-scenario-glob-match | T213 | ee98ce8 | none | no | eval scenario only |
| t214-scenario-json-merge-patch | T214 | bcdd204 | none | no | eval scenario only |
| t215-eval-compare | T215 | 3261872 | cmd/torno-eval/compare, eval/compare | yes | compare + CI; new symbols (white-box) |
| t216-docs-review-fixes | T216 | b77124f | none | no | docs only |
| t217-scenario-csv-dialect | T217 | aa0fda2 | eval/tasks/csv-dialect/{repo,solved} | no | eval scenario only |
| t218-scenario-rate-limiter | T218 | 789de8e | none | no | eval scenario only |
| t219-scenario-unified-diff | T219 | 1dc91eb | none | no | eval scenario only |
| t220-scenario-cron-next | T220 | 3e5db3f | none | no | eval scenario only |

Numbers: 53 specs, 44 tasks. 16 tasks are convertible (T156, T157, T165, T168,
T169, T171, T179, T181, T183, T192, T194, T196, T200, T202, T210, T215); 28 are
not (15 docs or scripts, 10 eval-scenario additions, 1 test-only fix, T161/T195
eval data; some tasks overlap the groups). Of the 16, 10 introduce new symbols
(T156, T169, T171, T181, T194, T200, T202, T210, T215; plus T165's helper), so
their tests are white-box: they `package X` and call unexported helpers that exist
only in the commit, so a model that implements the behavior under different names
fails to compile rather than failing an assertion. The other 6 (T157, T168, T183,
T192, T196, and T165 if the helper name is kept) exercise code that already exists
on the parent, so the commit's test compiles and fails on a real assertion: those
are the clean replays.

## Source (b): deterministic mutations

Method: a mutation operator (> to >=, flip == / !=, invert && / || / !, drop a
return, change a numeric constant) is applied to one site; the mutant is kept only
if the existing test suite fails. Counts are token counts over non-test `.go`
files (grep). "Sites" is the sum of the operator columns.

| package | non-test LOC | if/switch/case | &&, \|\| | ! | ==, != | <, >, <=, >= | return | numeric | sites |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| internal/permission | 2579 | 452 | 174 | 86 | 207 | 116 | 367 | 216 | 1166 |
| internal/tool + builtin | 2319 | 307 | 40 | 25 | 175 | 81 | 301 | 192 | 814 |

Statement coverage of the two packages is 88.7% (permission) and 90.4%
(builtin)/100% (tool), which bounds the kill rate from above.

Ten sites sampled by hand (two deliberately in 0%-coverage functions, to size the
equivalent class):

| # | site | mutation | verdict |
| --- | --- | --- | --- |
| 1 | permission.go:487 stronger | drop/alter body | survives, equivalent (0% coverage, dead code) |
| 2 | permission.go:61 String | alter format | survives, equivalent (0% coverage) |
| 3 | permission.go:470 out.Kind == Deny | == to != | killed (deny tests) |
| 4 | permission.go:289 d.Kind > out.Kind | > to >= | killed (reason/order tests) |
| 5 | permission.go:565 mode == ModePlan && !readOnly | drop !readOnly | killed (plan tests) |
| 6 | readonly.go:178 s[i] >= '0' && s[i] <= '9' | <= to < | killed (sed -n tests) |
| 7 | bash.go:225 stripCommand | flip "-p"/"--" branch | survives (45% coverage, branch untested) |
| 8 | bash.go:825 inspectEnvWrapper | alter option match | survives (42% coverage) |
| 9 | builtin/util.go:79 matchSegs | for i <= len(s) to < | killed (`**` glob test) |
| 10 | builtin/edit.go:107 n > 1 && !in.ReplaceAll | > to >= | killed (edit table) |

Sample: 7 killed, 2 equivalent (dead code), 1 not killed but not equivalent
(untested branch). The 2/10 equivalent rate is inflated by the deliberate pick;
at the package level dead code is 2 functions in ~35 KB (permission.go's
`stronger` and `String`, both 0%). For a uniformly chosen site, coverage plus the
exact-value table tests suggest a 70-80% kill rate; use 75%. That gives roughly
0.75 x 1166 ~ 875 killable mutants in internal/permission and 0.75 x 814 ~ 610 in
internal/tool and builtin, about 1480 in total. They are heavily redundant (many
mutants of one function test the same branch), so the pool that is worth curating
is tens, not thousands; a random draw of 30-50 is enough to avoid redundancy.

## Source (c): comparison

| dimension | (a) replay of history | (b) deterministic mutations |
| --- | --- | --- |
| expected scenarios | 16 tasks; ~10 clean, ~6 usable only if the spec names the symbols | ~1480 killable mutants; ~30-50 after de-duplication |
| realism | high: real spec, real diff, real bug or feature | low-medium: synthetic bug, no task context |
| contamination | high if this repo becomes public (specs and git history are the answer); none while private | low: mutants are generated per run and are not published |
| answer leakage | the model may have seen the fix in training | the model sees the buggy code, never the patch |
| verify fairness | white-box for 10 of 16: tests call unexported names added by the commit | full: the failing test already exists, no new names |
| difficulty control | fixed by the task; hard to recalibrate | the operator and the site set the difficulty |
| cost to build | medium: extract parent commit + spec + tests; fix the white-box coupling | low: one mutation script over a copy, run `go test`, keep the killed ones |
| failure signal | one real task per scenario | mostly one small local bug per scenario; may be too easy when the failure points at the site |

Recommendation: build (b) first, then (a). (b) is small, private by construction,
and gives a large, calibratable supply of non-ceiling scenarios while the pool is
the bottleneck; its weakness (synthetic, one local bug) is also its strength for
cost-per-task measurement, since the mutant is verified by tests that already
exist. Add (a) as a second, "real task" tier once the white-box coupling is
solved: either the spec must name the required identifiers, or the hidden verifier
must be rewritten against the public API. Do not use (a) verbatim while the repo
stays private and the tests are white-box: the result would measure name-guessing,
not the feature.

Open question for the next task: does (b) need a Go mutation tool, or is a shell
script that edits a copy and runs `go test ./...` enough for the first 30
scenarios? A script is closer to the current harness and needs no new dependency.

## Generator

T230 answers that question with a Go tool instead of a shell script:
`eval/mutate` is a development tool (stdlib only, not a shipped binary), run as

    go run ./eval/mutate -pkg internal/permission -out /tmp/mut -max 30 -seed 1

It finds the sites of source (b) in the non-test `.go` files of `-pkg` (relational
operators swapped, an `if` condition negated, `&&` swapped for `||`, a `return`
that ends a block early dropped, an integer constant changed by one), orders them
by file and position and samples up to `-max` of them with `-seed`. For each
candidate it copies the module to a temp dir, applies the mutation and runs
`go build ./...` and `go test ./<pkg>` there with `GOFLAGS=-mod=readonly` and the
module cache as it is (no `-mod=mod`, no download). Only a mutant that builds and
fails at least one existing test is kept; the rest count as equivalent or
non-compiling. The summary line is `sites, sampled, killed, equivalent,
non-compiling, written`. Each kept mutant becomes `<out>/mut-<pkg>-<n>/` in the
layout of `eval/tasks`: `repo/` (the mutated module, or the package and its
in-module imports when the module is over 2 MB), `prompt.md` (a bug report built
from the failing test names and messages only, never the mutation), `verify.sh`
(`go test ./<pkg>`, and a failure when any `_test.go` differs from a checksum list
embedded in the script) and `solved/` (the original). Nothing is written outside
`-out` and nothing is registered in `eval/tasks`.
