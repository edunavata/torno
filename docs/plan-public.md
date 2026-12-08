# Plan: making torno public (T252 audit)

Read-only audit, 2026-12-08, against origin/main 40326f6. No file was changed except this one. Secret values are
never copied here: any future finding is reported as commit, path, line, kind and first 4 characters.
Tasks of the plan start at T253 (T252 is this audit).

## 1. Findings

### 1.1 Full history

Scope: 289 commits reachable from all refs (all of them are on origin; no local-only commit), 1807 blobs (20 MB),
`git log --all -p` (159k added lines), all blobs by size, every path ever deleted. Tools: regex scan with a script
(gitleaks, trufflehog and git-filter-repo are not installed).

| Item | Result | Evidence | Severity |
| --- | --- | --- | --- |
| API keys: `sk-or-`, `sk-`, `ghp_`, `github_pat_`, `AKIA`, `xox`, private keys | none | only `sk-or-...` in a README example and a fake `sk-x` in a config test | none |
| `Authorization: Bearer`, `api_key = ...` | only test fixtures | `Bearer secret-key` in httptest handlers, `api_key = "sk-x"` in a "must be rejected" config test | none |
| High-entropy strings | none | the only long mixed-case strings are `go.sum` hashes (root, `large-models-search`, `mut-permission-adddir`) | none |
| `.env`, `*.pem`, `*.jsonl`, `.torno/`, `torno-results/`, `.claude/settings.local.json` | never committed | path scan of every deleted and live path; `.gitignore` already lists `.env` and `settings.local.json` | none |
| Binaries, large blobs | none | no png/zip/exe/vendor/node_modules; largest blob 581 KB (below) | none |
| Session-log digest in history | present, deleted at HEAD | `docs/ideas/t91-session-facts.md` (blob f3b225c, 581 KB; commits 2e49336, 1a8f0d1): stats of 314 session logs, tool inputs, 1093 `/home/edu/code/torno-tNN` paths, no secret (the one `env \| grep api_key` line masks values with `sed`) | low |
| Home paths and worktree names | many in history, 6 files at HEAD | `/home/edu/code/torno-tNN` etc. (about 40 distinct paths, 49x `/home/edu/code/agente`); at HEAD in `eval/mutate/testdata/gotest/panic.json` (5 lines), `docs/specs/t193*.md` (4), `docs/ideas/turns-after-green.md`, `t91-digest.md`, `logstats/an.py` | low: reveals the Linux username `edu`, which is already the GitHub handle prefix |
| Personal data | author email | 286 commits `Edu González <edunavata@gmail.com>`; 1 merge as `Eduardo González Fernández <75089732+...@users.noreply.github.com>`; dependabot commits | accepted as the public git identity (brief); decision D1 below |
| Other emails, hostnames, IPs | none real | `eval@torno.invalid`, `*@example.com`, RFC1918 test IPs, `noreply@anthropic.com` in trailers | none |
| Eval results with prompts and session paths | not tracked | results go to `~/torno-results/` (outside the repo, `cmd/torno-eval` `resultsDir`); the `--jsonl` default is under `$HOME` | none (but see .gitignore in 4) |
| Deleted files | no sensitive one | `cmd/torno/uuid.go`, `internal/checkpoint`, `internal/session/snapshot*`, `scripts/{commit-msg,doc-edit,ship-task}.sh`, `docs/specs/{t111..t115,t66a,t66b,plan-t66}.md`, `docs/ideas/t91-session-facts.md` | none |
| Remote refs | 14 branches, 4 tags, `refs/pull/1,2` (dependabot) | `git ls-remote`; the dependabot branches do not contain the heldout commit | note |
| Repo today | PRIVATE, 0 forks, 0 stars, no secrets or variables in Actions, no webhooks, no deploy keys | `gh api repos/edunavata/torno` | good |

Blocking finding of the history: none for secrets. The one real leak is not a credential but the 4 heldout
scenarios (1.2).

### 1.2 Heldout scenarios

| Item | Result |
| --- | --- |
| Where | `eval/tasks/heldout/` (45 files: README + 4 `ambiguous-*` scenarios, each with prompt, repo, solved, verify.sh) |
| History | added by ae5e218 (T231); the root by 65f7f89 (T237). 9 commits since T231 contain them, `v0.4.0` contains them, `v0.1.0`-`v0.3.0` do not |
| Names also in code | `eval/tasks/scenarios.go` `Heldout` list; `new-scenario.sh heldout`; `Makefile` `SHELL_SCRIPTS` wildcard; `tasks_test.go`, `meta_test.go`; `docs/eval.md`, `docs/cli-contract.md:111`, `docs/specs/t231-ambiguous-scenarios.md` |
| Already exposed | to the model providers: D-079 chose "trust OpenRouter", so any heldout run sent the prompts to a provider. Whether they were ever run is not in the repo |
| If the repo goes public as is | they are public, searchable and trainable: not heldout any more. Retire to dev (no rewrite) or purge (rewrite) |

### 1.3 Licenses

| Item | State | Action |
| --- | --- | --- |
| Repo LICENSE | none (`licenseInfo: null`, no file, README does not mention a license) | without one the code is all rights reserved: nobody may legally use it. Edu picks (D2); proposal MIT (same as Exercism notice, toml); Apache-2.0 if he wants a patent grant |
| `BurntSushi/toml` v1.6.0 | MIT (Copyright 2013 TOML authors) | linked into the binary: ship the notice |
| `mvdan.cc/sh/v3` v3.15.0 | BSD-3-Clause (Copyright 2016 Daniel Martí) | the release binaries (`torno-linux-*`) are binary redistribution: BSD-3 requires the copyright notice and the license text in the docs shipped with them |
| Test-only modules in `go.sum` | go-cmp, go-quicktest/qt, kr/pretty, rogpeppe/go-internal: not in `go.mod`, not linked | no action |
| Exercism | `eval/tasks/EXERCISM-NOTICE.md` has the full MIT text, source commit 514d499, 10 `exercism-*` scenarios (stub, hidden tests inside verify.sh, `.meta/example.go` as solved) | MIT is satisfied by the notice. Unverified: per-exercise `source` credits in some instructions (kata and blog origins); they are in the upstream files copied verbatim. Keep the notice and add a one-line pointer in `eval/tasks/dev/README` (new) |
| Copied code in `eval/tasks/dev/` | `mut-permission-adddir` (227 files) and `large-*` copy torno's own packages (own copyright, covered by the LICENSE); canary string inside | no third-party code. No vendor directory, no binary, no image in the tree |
| Third-party text | `docs/ideas/*` quote short passages of OpenRouter docs, SWE-bench and papers (links given) | acceptable as quotation; no change |

### 1.4 Workflows (`.github/`)

| Item | State | Verdict |
| --- | --- | --- |
| Triggers | `ci.yml`: `push` on `**` and weekly `schedule`; `release.yml`: `push` of tags `v*.*.*`. No `pull_request`, no `pull_request_target`, no `workflow_run` | safe today, but a fork PR runs no CI at all (the jobs also carry `if: github.event_name == 'push'`) |
| Secrets | none referenced; release uses `github.token` | no secret can leak to a fork |
| Permissions | `ci.yml` top-level `contents: read`; `release.yml` `contents: write` (only on tag push, needs push access); repo default workflow token is `read`, cannot approve PRs | good; make `release.yml` write permission job-level |
| Third-party actions | only `actions/checkout@v6`, `actions/setup-go@v7` (tags, not SHA); `govulncheck@v1.10.0` through `go run` (pinned by version); `repo setting sha_pinning_required: false` | pin by SHA, keep dependabot (`github-actions` ecosystem updates SHA pins) |
| Fork PR risk after the flip | with `pull_request` (not `_target`) a fork gets a read-only token and no secrets; `make test` runs fork-controlled code on an ephemeral runner | acceptable; set "require approval for all outside collaborators" |
| Self-hosted runners | none | good |
| Billing | the last runs on main (48167932751, and t248-gate-fixes 48168005887, 48168128252) failed in 1-2 s on all 4 jobs: "The job was not started because recent account payments have failed or your spending limit needs to be increased". Not a code failure; the previous runs (T246, T247, v0.4.0 tag) were green | public repos use standard runners free: expect to clear once public. Until then main is unverified: do not treat the last commits as green |
| Branch protection | unavailable while private on this plan (HTTP 403) | enable after the flip |

## 2. History rewrite: recommendation

| Option | What changes | Verdict |
| --- | --- | --- |
| A. No rewrite, retire the 4 heldout to dev | nothing in history; 4 scenarios move to `dev/` | recommended |
| B. `git filter-repo --path eval/tasks/heldout --invert-paths` | the last 11 commits (since T237) get new hashes; `v0.4.0` and its release/tag move; CHANGELOG compare links and hashes quoted in docs break; `t248-gate-fixes`, 14 remote branches and the 3 local worktrees must be reset; every clone must be redone | not recommended |
| C. Full rewrite (heldout, `t91-session-facts.md`, gmail via mailmap) | all 289 hashes and all 4 tags change | only if Edu says D1 = hide the gmail |

Why A. There is no secret to remove. The rewrite is irreversible for existing clones (the main checkout, `.claude/worktrees/*`, the dependabot
branches) and GitHub keeps `refs/pull/*` and cached objects reachable by hash until Support purges them, so a rewrite cannot guarantee
that the 4 scenarios disappear anyway. Four ambiguous scenarios are cheap to rewrite (T231 cost a Sonnet task), so the clean fix is to
treat them as burned, move them to `dev/` and build the real heldout where it never enters this history (section 3). The rewrite
is cheapest today (0 forks, 0 stars, private), so if Edu wants any of: gmail hidden, `/home/edu` paths gone, the t91 digest gone,
do all of it in one pass (option C) before the flip, never twice. Cost of C: about 1 h of the lead, plus recreating tags v0.1.0-v0.4.0 and
the 4 GitHub releases.

## 3. Heldout location

Rule from D-078: private heldout scenarios, never inspected. D-078 rejected a private repo "for friction, and nobody sees yet"; that
changes the day the repo is public (D-078 and D-079 need a new decision, see T254).

| Option | Privacy | Cost and friction | Verdict |
| --- | --- | --- | --- |
| Separate private repo `edunavata/torno-heldout`, cloned at `../torno-heldout` | full: content, names and prompts never appear in the public history or objects | one more clone; public CI cannot run it (it skips); a scenario write needs the lead because torno/agents work inside one worktree | recommended |
| Git submodule | content private, but `.gitmodules` publishes the private URL and every commit SHA; `git clone --recurse-submodules`, `actions/checkout` with submodules and every fork fail on it | extra friction for every contributor and CI, no gain over a sibling checkout | no |
| Encrypted folder (age, git-crypt, sops) in this repo | ciphertext is public forever: a later key leak or cipher break discloses every scenario retroactively; sizes and file names (git-crypt) leak; decrypting in CI needs a secret | worst of the three for a benchmark whose value is secrecy | no |

Concrete changes (all behind T254; nothing needs a change in the torno-eval code):

| File | Change |
| --- | --- |
| `cmd/torno-eval/main.go` | none: `--tasks DIR` already takes any root and the default stays `eval/tasks/dev`. Run: `torno-eval --tasks ../torno-heldout/tasks --models ...`. The `--tier` filter works because heldout names are not in `Smoke`. Only update the help text line, and keep D-079 (ZDR rule) in force: the privacy rule matters more once the repo is public |
| `eval/tasks/new-scenario.sh` | `heldout` writes to `${TORNO_HELDOUT_DIR:-<repo root>/../torno-heldout/tasks}`; fail with a clear message if that directory does not exist or if it resolves inside this work tree (guard against writing heldout content into the public repo); `dev` unchanged |
| `eval/tasks/scenarios.go` | delete the `Heldout` list (the names are information too) and reword the package comment; the private repo discovers scenarios by listing the directory |
| `eval/tasks/tasks_test.go`, `meta_test.go` | the heldout checks (well-formed, solved passes, repo fails, meta and canary) stay in the public package but run against `TORNO_HELDOUT_DIR` and `t.Skip` when it is unset. One implementation, executed by `TORNO_HELDOUT_DIR=../torno-heldout/tasks go test ./eval/tasks` before any heldout run |
| `Makefile` | remove `eval/tasks/heldout/*/verify.sh` from `SHELL_SCRIPTS`; shellcheck of the private verify.sh runs in the private repo |
| `eval/tasks/heldout/` | delete (4 scenarios retired to dev: T253) |
| CI | no change and no secret: do not give public CI a token for the private repo (a PAT in a public repo's secrets is the exact exposure to avoid). The heldout check runs on Edu's machine |
| Private repo | README with the D-074 protocol and the D-079 privacy rule, `tasks/<name>/` same layout, a `Makefile` target that calls the public test, its own canary check |
| Docs | `docs/eval.md` "Held-out scenarios", `docs/cli-contract.md` line 111 (the held-out root is outside this repo), `docs/plan-measurement.md`, README Evaluation, `docs/decisions.md` new D-0xx (supersedes the D-078 alternative), `eval/tasks/heldout/README.md` content moves to the private repo |

The 4 current heldout scenarios must be retired to `dev/` if the history is not rewritten: they are public from the flip. Move them with
`git mv`, add the 4 names to `Names` (they are discriminating, not Smoke), keep `TORNO_FINAL` handling (it lives in the harness, not in the root).
Do not report their results as heldout results. New heldout scenarios: written by Claude (D-078) straight into the sibling repo.

## 4. Internal files

| Path | Verdict | Reason |
| --- | --- | --- |
| `docs/specs/` (129 files) | keep | process evidence, `scripts/run-task.sh` and D-067 require specs in the repo; no secret; "Edu" and `/home/edu/code/specs` in 4 files (scrub the paths in T256); `t231-ambiguous-scenarios.md` stays (it names no scenario content) |
| `docs/ideas/` (25 files) | keep, scrub | decisions cite them 90+ times; no secret. T256: remove `/home/edu` paths (3 files), fix the dangling link to the deleted `t91-session-facts.md`; `logstats/*.py` are marked unreviewed Python: keep with the header, they are already reproducible notes |
| `docs/decisions.md`, `plan-*.md`, `workflow.md`, `design.md` | keep | the project's reasoning; "Edu" appears 100+ times as the decider: fine for a personal project |
| `TASKS.md` (288 lines) | keep | task log and history; no private data |
| `AGENTS.md` | keep, edit (lead, protected) | contributors and agents need it; reword "not Edu" to "not the maintainer", keep the rest |
| `.claude/agents/torno-lead.md` | delete from the public tree (lead, protected) | operator profile: "Edu is vibecoding", Spanish and delegation policy; it is user-level configuration. Keep it in `~/.claude/agents/` |
| `.claude/settings.json` | keep or delete (lead): no secret | allows `make check` and force-with-lease on `t*` branches; harmless but noise for contributors. Proposal: keep, add a comment line in AGENTS.md saying it is the maintainer's agent config |
| `.claude/worktrees/` | untracked and not ignored | not tracked today (3 worktrees on disk). Add `.claude/worktrees/` to `.gitignore` so `git add -A` never picks up a nested checkout |
| `.torno/`, `torno-results/` | none tracked | add both to `.gitignore` as a guard (session logs and result JSONL carry prompts and paths) |
| `.githooks/pre-push`, `scripts/` | keep | internal workflow, no private paths; `torno-stable` is optional |
| `opencode.json` | delete | config of another tool pointing at a free model; unrelated to torno, no value to contributors |
| `.vscode/` | already ignored | local only |
| Scratch in the main checkout | `torno-lead.md` (6.4 KB, untracked, never committed) | delete or keep outside the repo before the flip; never `git add` it |
| `eval/mutate/testdata/gotest/panic.json` | edit | recorded output has `/home/edu/go/pkg/mod/...`; replace the prefix (the test compares structure, check it) |

## 5. Tasks

Executors: torno (cheap model, N0-N1), Sonnet (N2 security or tricky), lead (protected paths `.github/`, `.githooks/`, `AGENTS.md`, `.claude/`,
and anything outside the worktree). Cost: estimates, not measurements (a torno task on coder is about $0.05-0.30; Sonnet $1-3; lead is session time).

| Id | Task | Paths | Risk | Executor | Cost |
| --- | --- | --- | --- | --- | --- |
| T253 | Retire the 4 heldout to `dev/`: git mv, `Names`, drop `Heldout` and its tests and README, Makefile wildcard | `eval/tasks/**`, `Makefile` | low | torno | $0.15 |
| T254 | Heldout out of tree: `new-scenario.sh` env path and guard, `TORNO_HELDOUT_DIR` in the scenario tests, torno-eval help text, docs, new decision | `eval/tasks/*`, `cmd/torno-eval/main.go`, `docs/eval.md`, `docs/cli-contract.md`, `docs/decisions.md` | medium (contract doc) | torno, review by lead | $0.30 |
| T255 | Create the private repo `torno-heldout`, README, first 4-6 new heldout scenarios written by Claude, run T254's check | outside this repo | low | lead | Sonnet $3 + 1 h |
| T256 | Docs scrub: `/home/edu` paths (6 files), dangling `t91-session-facts` links, `.gitignore` (`.claude/worktrees/`, `.torno/`, `torno-results/`), delete `opencode.json`, `eval/tasks/dev/README` pointer to the Exercism notice | `docs/**`, `.gitignore`, `eval/mutate/testdata`, root | low | torno | $0.15 |
| T257 | LICENSE (Edu's choice D2), `THIRD_PARTY_NOTICES.md` (toml MIT, mvdan/sh BSD-3 full texts), README License section; release workflow copies both into `dist/` | `LICENSE`, `THIRD_PARTY_NOTICES.md`, `README.md`; `release.yml` by lead | low | torno + lead for `.github/` | $0.10 |
| T258 | Public-facing docs: `SECURITY.md` (how to report a sandbox escape; torno is a security-relevant tool), short `CONTRIBUTING.md` (make check, branch naming, no force on main), README status note | root | low | torno | $0.15 |
| T259 | CI for the public repo: add `pull_request` (never `pull_request_target`), fix the `if: github.event_name == 'push'` conditions, job-level `permissions`, SHA-pin `checkout`, `setup-go` and the dependabot config for SHA pins, `release.yml` write permission at job level | `.github/**` | medium | lead | lead |
| T260 | Agent config: delete `.claude/agents/torno-lead.md` (keep a user-level copy), reword "Edu" in AGENTS.md, decide on `.claude/settings.json` | `.claude/`, `AGENTS.md` | low | lead | lead |
| T261 | Decision D1/D3 and (only if chosen) the one-pass rewrite with filter-repo: mailmap, heldout path, t91 digest; recreate tags and releases; reset all local clones and worktrees | whole repo history | high (irreversible) | lead, Edu's explicit OK | 1-2 h |
| T262 | Repo settings by Edu: fix billing, flip visibility, "require approval for all outside collaborators", secret scanning and push protection, private vulnerability reporting, branch protection on main, disable unused features (wiki already off); rerun CI on main and the last 3 branches | GitHub UI | medium | Edu | 30 min |
| T263 | Final pre-flip scan on the final state: rerun this audit's regex scan on the tree and all refs, `go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...`, `go list -m all`, `gh run list` green; attach the output to the PR | read-only | low | torno or lead | $0.05 |

Order: T253, T254 (together or in sequence), T256, T257, T258, then T259 and T260 (lead), T255 in parallel, then decisions D1-D3, T261 only if chosen, T263, T262 last.

## 6. Risks

| Risk | Impact | Mitigation |
| --- | --- | --- |
| Heldout leaks through the public history | scenarios no longer heldout, results inflated | T253 (retire) and T254/T255 (new ones live elsewhere); never write a heldout scenario inside a worktree of this repo (script guard) |
| History rewrite breaks clones and hashes | tags, CHANGELOG links, docs citing commit ids, dependabot PR refs | prefer option A; if C, one pass before the flip, announce nothing (no one has a clone yet except the maintainer's worktrees) |
| Gmail address in 286 commits | spam and scraping once public | D1; GitHub "keep my email private" does not edit old commits; only option C removes it |
| Fork PR runs untrusted code on CI | none with secrets, but spends free minutes | `pull_request` only, read-only token, approval for outside collaborators |
| CI never verified after the billing failures | unknown red main | T262 reruns main; T263 asserts green before announcing |
| No LICENSE at the flip | code visible but unusable, contributors blocked | T257 in the same step as the flip |
| Sandbox tool published with an unreported escape | reputational and user harm | SECURITY.md (T258), private vulnerability reporting (T262), say in README that bwrap is the boundary and that the project is personal |
| Heldout prompts sent to a retaining provider | privacy rule D-079 is only "trust OpenRouter" | until the `zero_retention` task exists, run heldout only with the 4 aliases the doc lists and ask Edu for the OpenRouter account setting (open question of `eval-privacy.md`) |
| Exercism attribution challenged | low | notice file already present; add the dev/ README pointer; if in doubt delete the 10 exercism scenarios (they are Smoke only, outside model selection) |

## 7. Go / no-go checklist (Edu)

Decisions:
- [ ] D1: is the gmail in every commit acceptable? Yes = no rewrite. No = option C (T261) before the flip.
- [ ] D2: license: MIT (proposal) or Apache-2.0?
- [ ] D3: confirm: no history rewrite for the heldout, the 4 become dev scenarios (option A).
- [ ] D4: confirm: the heldout lives in the private repo `torno-heldout` next to this one, not a submodule, not encrypted.
- [ ] D5: `.claude/agents/torno-lead.md` leaves the public tree; `opencode.json` is deleted.
- [ ] D6: keep `docs/ideas/`, `docs/specs/` and `TASKS.md` public.

Gates (all must be checked before the visibility switch):
- [ ] T253-T260 merged on main; `make check` green locally on main.
- [ ] LICENSE and `THIRD_PARTY_NOTICES.md` exist and the release workflow ships them.
- [ ] `eval/tasks/heldout/` is gone; `TORNO_HELDOUT_DIR=../torno-heldout/tasks go test ./eval/tasks` passes on Edu's machine.
- [ ] T263 scan output clean: no secret, no `/home/edu` outside the accepted list, no heldout name in the tree.
- [ ] Billing fixed or the repo is public, CI green on main, `v0.4.0` release assets present, `go install github.com/edunavata/torno/cmd/torno@latest` works from a clean machine.
- [ ] First 48 hours after the flip: watch issues and PRs, dependabot, and the Actions tab for unexpected runs.

No-go if any of: a scan hit in T263, CI red for a code reason, no LICENSE, or the main checkout still holds an unreviewed `git add` of scratch files.
