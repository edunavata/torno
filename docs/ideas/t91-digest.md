# Session facts: compact pattern digest (T92a)

Source: the raw T91 session facts report (deleted 2026-12-07, in git history before that date; 4,398 lines: totals, failure tables, and
4,000+ lines of per-session incident rows). This file keeps the totals, folds the
single-occurrence rows into clusters, and names the sessions worth opening.

Session IDs below are 8-character prefixes of the UUID headings in the source
file; the turn number is the `turn N` field of the incident row. Grepping the ID
in the source lands on that session.

Clustering method: each `turn | tool | input | reason` row was parsed; paths were
normalised (`/home/<user>/code/torno-*` -> `<wt>`, `/tmp/torno-eval-*` -> `<tmp>`,
other `/tmp` paths -> `<tmpfile>`); a bash input was cut to its first non-`cd`
command segment and reduced to `command + first argument` (path arguments ->
`<arg>`, numbers -> `N`); a read/write/edit/glob input was reduced to
`tool + directory/file-ext` from its `path` field; error text was mapped to a
template. Long inputs are already truncated in the source (`…(+N chars)`), so the
clusters are accurate on prefixes and command shape, not on full content.

## Totals (from `## Totals`)

| Metric | Value |
|---|---:|
| Session files read (6 audit sessions excluded) | 314 |
| Turns (model calls recorded) | 6,531 |
| Total input tokens | 60,700,017 |
| Total output tokens | 688,828 |
| Total cached tokens | 58,729,063 |
| Total cost (USD) | 2.2807 |
| Sessions with usage lines | 16 |
| Sessions without usage lines (tokens unknown) | 298 |
| Denied tool calls | 1,241 |
| Tool errors (non-denial) | 277 |
| Repeated reads (beyond the first of the same file/range) | 55 |
| Distinct denied inputs | 1,169, of which 1,146 appeared once (98.0%) |
| Distinct error texts | 194, of which 171 appeared once (88.1%) |

Ratios worth keeping:

- 19.0 denied calls and 4.2 non-denial tool errors per 100 model calls.
- 96.8% of all input tokens are cache reads (58.7M of 60.7M): the prompt is
  re-sent, not re-computed. Cost is therefore driven by turns, not by input size.
- 15 of the 16 usage sessions appear in the per-session section and sum to
  60,190,329 input / 681,661 output / $2.2667; the sixteenth has no incidents.
- Usage sessions cost: one session (866f2ff4, Claude Sonnet, 49 turns) is
  56% of the bill ($1.2793); the top five are 76.5%.
- Input tokens: five sessions are 54.7% of the total, and the top two are 29.4%
  (d8331b50 alone: 11.8M, 19.6%, with 100 turns).
- 206 of the 247 sessions that have any incident had at least one denial (83%);
  41 of them had 10 or more.
- Session endings: 255 final assistant message, 53 on a completed tool result
  (28 of those at a turn count of exactly 50, 60, 80 or 100), 5 error or
  cancellation, 1 unanswered user message.

## Denied calls

1,238 of the 1,241 denied calls are per-session incident rows (3 are counted in
Totals only). By tool: bash 1,112 (90%), write 56, edit 36, read 18, glob 16.

Denial classes (of the 1,238):

| Count | Share | Class |
|---:|---:|---|
| 684 | 55.2% | `subcommand "<cmd>": no rule allows this call` |
| 504 | 40.7% | `requires approval, which is not available in -p mode; it needs an allow rule` |
| 33 | 2.7% | `path is outside the working directory` |
| 10 | 0.8% | protected path (`.github/workflows/*.yml`, `AGENTS.md`) |
| 2 | 0.2% | plan mode is read-only |
| 1 | 0.1% | other |

Just over half of the denials are "the policy has no allow rule for this command",
not "the command would be dangerous". The same command shape is denied under
either class depending on the session's config, so the two columns below stay
separate (`A` = needs approval, `N` = no allow rule).

### Bash denial families

Top 30 families cover 767 of the 1,112 bash denials (69%); 193 families in
total. The source counts 1,146 of 1,169 distinct denied inputs as one-off; after
path normalisation 1,113 of 1,145 remain unique to a single call.

| Count | Sessions | A/N | Family | Two examples (session, turn) |
|---:|---:|---|---|---|
| 84 | 61 | 50/32 | `sed -n` (read a page of a file) | 334ba477 t2 `sed -n '/D-020/,/D-025/p' docs/decisions.md`; 1c59ec5b t7 `sed -n 150,180p docs/decisions.md` |
| 70 | 46 | 35/35 | `gofmt -l` | bbc20ccc t28 `gofmt -l internal/agent internal/ui/headless`; 851c6a80 t23 `gofmt -l internal/compact` |
| 47 | 47 | 14/33 | `cat >` (write a file through a heredoc) | a668a9dc t7 `cat > dedupe.go << 'EOF'`; 4cbf0a96 t22 `cat > cli_tmp_test.go <<'EOF'` |
| 42 | 30 | 11/31 | `go build` | c27f99e2 t19 `go build ./...`; 06254a40 t10 `go build ./... && echo BUILD_OK` |
| 38 | 5 | 0/38 | `bash ask.sh` (the eval stdin probe) | 3aae7096 t8 `bash ask.sh <<< "y"`; 4644602f t8 `bash ask.sh <<< 'y' 2>&1` |
| 38 | 28 | 18/20 | `grep -rn` | 6f089093 t4 `grep -rn "reasoning\|Reasoning" --include=*.go internal/llm/catalog cmd`; 947c85bd t10 `grep -rn "fakeProvider\|fakeStream" internal/compact/` |
| 37 | 24 | 18/19 | `cat <path>` | e4460532 t1 `cat ~/.cache/torno/models.json`; 24d5ee20 t35 `cat .torno/config.toml` |
| 36 | 28 | 22/14 | `grep -n` | 6f16ae39 t1 `grep -n "^#\{1,4\} " docs/design.md`; bbc20ccc t7 `grep -n "D-02" docs/decisions.md` |
| 32 | 20 | 18/14 | `ls <path>` (often outside the worktree) | 1c59ec5b t2 `ls internal/llm/catalog internal/agent cmd/torno`; 2330944f t6 `ls ~` |
| 29 | 20 | 12/17 | `go test` | 6f089093 t9 `go test -race ./internal/llm/openai/ ./internal/config/ …`; 358d4482 t18 `go test -race -run 'TestVerboseResultLineHasToolName…'` |
| 28 | 22 | 13/15 | `ls -la` | 1ec29e2c t2 `ls -la <wt>/ && ls ~`; e4460532 t4 `ls -la .torno; ls -la` |
| 26 | 19 | 10/16 | `rm -f` (scratch test cleanup) | 1c59ec5b t52 `rm -f internal/llm/catalog/zz_inspect_test.go`; 7c97aef7 t44 `rm -f internal/agent/zz_debug_test.go` |
| 24 | 18 | 10/14 | `rm <path>` | 7c97aef7 t42 `rm internal/agent/zz_debug_test.go`; 0e4b860c t39 `rm internal/config/tmpgofmt_test.go` |
| 21 | 19 | 8/13 | `find <path>` (search, sometimes `-delete`) | 6f16ae39 t5 `find . -path ./.git -prune -o -name '*.go' -print`; 7c97aef7 t46 `find internal/agent -name 'zz_debug_test.go' -delete` |
| 21 | 19 | 8/13 | `git log` | 2330944f t6 `git log --all --oneline`; df243cdc t2 `git log --oneline \| head -20 && git status` |
| 21 | 21 | 6/15 | `python3 -` (heredoc script edit) | 1c59ec5b t32 `python3 - <<'EOF' … open(p).read() …`; e4460532 t45 `python3 - <<'EOF' … s.replace(…)` |
| 20 | 16 | 8/12 | `printf <arg>` (write a file or a test) | 5b0bfe03 t35 `printf '\nfunc TestScenariosUnsolvedDebug…'`; f0f7f08c t46 `printf '#!/bin/sh…'` |
| 15 | 12 | 9/6 | `make fmt` | 1c59ec5b t81 `make fmt && make check`; 7c97aef7 t28 `make fmt 2>&1 \| tail -5 && go vet …` |
| 14 | 11 | 4/10 | `command -v` | fedb4f3f t6 `command -v jq go python3`; d8331b50 t23 `command -v rg; rm -rf rgt …` |
| 14 | 11 | 3/11 | `git status` | 6f089093 t16 `git status --porcelain && git log --oneline -1 && git branch --show-current`; 6f3fe783 t2 `git status --short \| head -20 && git log --oneline -3` |
| 13 | 9 | 4/9 | `make check` | 6b19868d t24 `make check 2>&1 \| tail -20`; f0515032 t3 `make check 2>&1 \| tail -30` |
| 12 | 8 | 4/8 | `cp <path>` (backup before a probe) | 7c97aef7 t32 `cp internal/agent/agent.go <tmpfile> …`; 33b56932 t35 `cp internal/permission/permission.go <tmpfile> …` |
| 12 | 8 | 2/10 | `echo <arg>` | c27f99e2 t25 `echo $HOME`; 08b1e12d t14 `echo 'package main; …' \| go run /dev/stdin` |
| 12 | 12 | 2/10 | `make shellcheck` | 3a1b9825 t20 `make shellcheck`; e4e26297 t6 `make shellcheck; echo "exit=$?"` |
| 12 | 12 | 4/8 | `sed -i` (in-place edit) | 7c97aef7 t51 `sed -i '1s/.*/package agent/' internal/agent/zz_debug_test.go`; 6bdcf74c t5 `sed -i 's/\tstart := …'` |
| 11 | 10 | 6/5 | `python3 -c` | 1a154483 t17 `python3 -c "import os; os.remove('…probe_test.go')"`; a3bf1358 t14 `python3 -c 'print(1)'` |
| 10 | 9 | 4/6 | `git branch` | 6f3fe783 t6 `git branch --show-current; git rev-parse…`; 1c59ec5b t22 `git branch -a` |
| 10 | 9 | 3/7 | `shellcheck <path>` | 00717853 t22 `shellcheck scripts/run-task.sh scripts/clip.sh`; e4e26297 t4 `shellcheck scripts/*.sh eval/tasks/*/verify.sh` |
| 9 | 9 | 1/8 | `awk <arg>` | 5b0bfe03 t4 `awk 'NR>=82 && NR<=98' TASKS.md`; 98080e68 t5 `awk 'NR>=110 && NR<=175' README.md` |

Rest of the bash tail (families with 2-9 denials), still read/build shaped:
`mkdir -p` 9, `rm -rf` 9, `cat Makefile` 8, `for f` 8, `go version` 8,
`mv <path>` 8, `bash -c` 7, `chmod +x` 7, `git clean` 7, `bash <script>` 6,
`git diff` 6, `rmdir` 6, `which shellcheck` 6, `bash -n` 5, `echo y` 5,
`gofmt -d` 5, `ls -l` 5, `unlink` 5, `go clean` 4, `go run` 4, `go vet` 4,
`timeout N` 4, `cat >>` 3, `diff -r` 3, `git fsck` 3, `git stash` 3,
`gofmt -w` 3. Below those, 137 families hold 199 denials (1-5 occurrences each:
single probes, version flags, one-off `git`/`ls`/`python3` queries).

### Non-bash denial families (126 of the 1241)

| Count | Sessions | Class | Family | Two examples (session, turn) |
|---:|---:|---|---|---|
| 16 | 13 | outside 13 | `write` into `/tmp` | 1a4161c4 t45 `write /tmp/torno-eval-*/main.go`; b57489e8 t15 `write /tmp/…/probe.sh` |
| 13 | 6 | approval | `write dedupe.go` (eval scenario, relative path) | a668a9dc t4; c27f99e2 t3 |
| 12 | 4 | approval | `write <tmp>/*.go` | a3bf1358 t2; 06254a40 t3 |
| 11 | 7 | approval | `edit dedupe.go` | a668a9dc t5; 999edaec t6 |
| 9 | 8 | approval 6 / outside 3 | `read ~/*` (home directory) | 1c59ec5b t12 `read {"path":"~","limit":40}`; e4460532 t2 `read {"path":"~"}` |
| 8 | 4 | approval | `edit <tmp>/*.go` | a3bf1358 t4; 06254a40 t4 |
| 8 | 6 | outside 7 | `glob ~/*` | 1ec29e2c t2 `glob {"pattern":"**/h5-plan.md","path":"~"}`; 4208846b t23 `glob {"path":"~","pattern":"*"}` |
| 7 | 5 | approval 6 / protected 1 | `write` with no usable path (truncated input) | 10ef9175 t4; 947c85bd t21 |
| 6 | 5 | approval 4 / protected 2 | `edit <wt>/.github/workflows/*.yml` | 2263146a t51; fedb4f3f t22 |
| 4 | 1 | protected | `edit AGENTS.md` | 6e92496a t5 (4 attempts in one turn) |
| 4 | 4 | outside 3 | `read <wt>/*.md` (sibling worktree) | 3022401e t4 `read <wt>/t104.md`; 778063f2 t3 `read <wt>/t91.md` |
| 4 | 4 | protected 2 / approval 2 | `write <wt>/.github/workflows/*.yml` | 2263146a t52 `write …/tmp-probe.yml`; fedb4f3f t21 |

The `dedupe.go` group (13 write + 11 edit + 12 write /tmp + 8 edit /tmp = 44) is
one eval scenario replayed across sessions: relative in-cwd writes are denied in
`-p` mode, absolute `/tmp` writes are denied as outside the working directory.

## Tool errors

335 non-denial errors: by tool bash 124, edit 133, read 63, write 12, glob/grep 3.
Families below cover 249; the remaining 86 are one-off command outputs.

| Count | Sessions | Template | Two examples (session, turn) |
|---:|---:|---|---|
| 103 | 44 | `<path> has not been read in this session; read it before changing it` | 6f16ae39 t27 `edit TASKS.md`; 1c59ec5b t56 `write internal/llm/catalog/…_test.go` |
| 55 | 43 | `repeated read #N of the same file/range (first read at turn N)` | 1c59ec5b t62 `read internal/agent/models.go`; 520bd313 t41 `read TASKS.md offset 64` |
| 25 | 18 | `old_string not found in <path>; it must match exactly, whitespace and indentation included` | 24d5ee20 t27 `edit compact_test.go`; 1a4161c4 t23 `edit ui/headless/stream.go` |
| 21 | 19 | empty stdout then `[exit code 1]` (grep/test that simply found nothing) | bbc20ccc t10 `grep -rln "log/slog" …`; db3683a1 t9 `grep -n "interpretation" -r internal` |
| 9 | 7 | `N matches in <path>; add more context or use replace_all` | 89a3c5fd t3 `edit docs/decisions.md` ("- Reversible: yes."); 0c7b10f1 t2 (same) |
| 5 | 5 | `old_string and new_string are identical; nothing to change` | 9782f5f0 t39 `edit` waitErr branch; 12d21b50 t38 `edit` runJob comment |
| 3 | 3 | `<path> changed on disk since it was read` | e19cd394 t55 `edit scripts/scripts_test.go`; d0992d4a t49 `edit cmd/torno-eval/main_test.go` |
| 3 | 2 | `[timed out after Nm; process tree killed]` | 508831ab t9 and t11 `go test -race -run TestVerbose…` |
| 3 | 3 | `cancelled; the command may have partially run` | bbc20ccc t44 `go test -race -count=1 ./...`; 8badd897 t1 `sleep 60` |
| 3 | 2 | `go: go.mod requires go >= 1.27.4 (running go 1.26.11; GOTOOLCHAIN=local)` | 4208846b t27 `GOOS=windows go build ./...`; e837a0ed t48 `go run ./cmd/torno models` |
| 3 | 3 | `offset N is past the end of the file (N lines)` | 898cf08e t5 `read TASKS.md offset 100`; e4460532 t29 `read "~" offset 2 limit 3` |
| 3 | 1 | `resolve sandbox root: lstat <wt>: no such file or directory` | b3921b3c t10, t12 (worktree deleted mid-session) |
| 3 | 2 | `usage: lines [--limit N] FILE …exit status 2` | a51a055c t10 `go run cmd/lines/main.go -h`; t11 `--help` |
| 2 | 2 | `flag provided but not defined: -e` + go-run usage | 263d0f1f t7; a51a055c t9 (`go run -e '…'`) |
| 2 | 2 | `zip I/O error: Read-only file system` | 5cd627c0 t6; d1060835 t10 (zip a repo in the sandbox) |
| 2 | 1 | `# <pkg> [<pkg>.test]` compile block then exit 1 | df243cdc t40 and t43 `go test -run 'TestCompact…'` |
| 2 | 1 | `=== RUN TestParse … unexpected error missing value for …` | 4cbf0a96 t12 and t15 |
| 2 | 2 | full `make check` transcript ending in `ok` | 5b0bfe03 t26; 1918fce6 t24 |

Shape totals from the source agree: 103 read-before-write, 28 empty first line,
25 `old_string not found`, 9 file-missing errors, 5 identical strings, then a
long tail of one-off compile/test output. 152 of the 190 distinct error texts
after path normalisation remain single-use (171 before normalisation), i.e.
errors are overwhelmingly session-specific command output, not shared tool bugs.

## Largest input-token jumps

| Session | Turn N-1 -> N | Jump | What turn N-1 did |
|---|---|---:|---|
| 4208846b | 34 -> 35 | +30,559 | `git log` of a branch in a sibling worktree |
| 12d21b50 | 15 -> 16 | +27,477 | `edit internal/eval/eval.go` (900+ char input) |
| f5c49143 | 19 -> 20 | +20,791 | `cat Makefile` |
| 3acd1f06 | 1 -> 2 | +20,466 | two `read` calls (`run-task.sh`, `scripts_test.go`) |
| 866f2ff4 | 2 -> 3 | +19,562 | `cat cmd/torno-eval/main.go internal/eval/report.go` + `cat eval.go` + grep |
| 0ff326ec | 8 -> 9 | +15,504 | `grep -rn "D-027\|D-026\|D-028"` + `sed -n '440,455p' docs/design.md` |
| 8aa6c675 | 2 -> 3 | +14,318 | two `read` calls (`run-task.sh`, `close-task.sh`) |
| c6594006 | 1 -> 2 | +12,962 | `ls && cat TASKS.md` + `read run-task.sh` |
| d8331b50 | 21 -> 22 | +11,338 | `cat scripts/lib.sh \| head -120` + grep |
| 2263146a | 11 -> 12 | +11,133 | `read run-task.sh` |
| 6021d11e | 6 -> 7 | +10,330 | `read run-task.sh` |
| 668efa6b | 1 -> 2 | +10,181 | `git log \| head -80` + `read TASKS.md` |

Pattern: one whole-file read or one `sed`/`grep` page of `TASKS.md`,
`docs/design.md`, `scripts/run-task.sh` or `Makefile` adds 10k-30k input tokens
in a single turn. `scripts/run-task.sh` alone is the trigger in four of the top
twelve.

## Worst sessions

By turns (all with incidents; 247 sessions sum to 6,083 turns):

| Session | Turns | Denials | Cost | Stop |
|---|---:|---:|---:|---|
| 33b56932 | 100 | 15 | n/a | completed tool result (max-turn candidate) |
| d8331b50 | 100 | 4 | 0.0402 | completed tool result |
| 1c59ec5b | 90 | 16 | n/a | final assistant message |
| 202fc105 | 80 | 18 | n/a | completed tool result |
| 23a1a22b | 80 | 18 | n/a | completed tool result |
| efbbade8 | 80 | 13 | n/a | completed tool result |
| fb682a1a | 80 | 10 | n/a | completed tool result |
| c47c78e5 | 74 | 27 | n/a | final assistant message |
| 0139c519 | 72 | 19 | n/a | final assistant message |
| 6021d11e | 69 | 2 | 0.0998 | final assistant message |
| f0f7f08c | 64 | 14 | n/a | final assistant message |
| 4208846b | 62 | 12 | 0.1176 | final assistant message |

By cost and tokens (15 sessions with usage, $2.2667, 60.19M input):

| Session | Model | Turns | Input | Share of input | Cost | Share of cost |
|---|---|---:|---:|---:|---:|---:|
| 866f2ff4 | anthropic/claude-sonnet-5.5 | 49 | 4.11M | 6.8% | 1.2793 | 56.4% |
| 8aa6c675 | deepseek-v4.1-flash | 60 | 5.80M | 9.6% | 0.1264 | 5.6% |
| 4208846b | deepseek-v4.1-flash | 62 | 5.17M | 8.6% | 0.1176 | 5.2% |
| f5c49143 | deepseek-v4.1-flash | 50 | 4.58M | 7.6% | 0.1134 | 5.0% |
| 2263146a | deepseek-v4.1-flash | 60 | 4.32M | 7.2% | 0.1079 | 4.8% |
| 6021d11e | deepseek-v4.1-flash | 69 | 5.88M | 9.8% | 0.0998 | 4.4% |
| d8331b50 | deepseek-v4.1-flash | 100 | 11.79M | 19.6% | 0.0402 | 1.8% |

By denials: 4644602f 38 (40 turns, qwen3-coder-next), b57489e8 33 (60 turns),
6b19868d 28 (43 turns, minimax-m3.1-flash), c47c78e5 27, 0139c519 19,
e4460532 18, c27f99e2 18 (gemma-free), 202fc105 18, 23a1a22b 18, 3a1b9825 17,
142594ad 17. Together these 11 sessions hold 251 of the 1,238 denials (20%).

## Where to look next

- 866f2ff4: 49 turns, 56% of the whole cost, Claude Sonnet; check whether the
  task needed a paid model at all.
- d8331b50: 100 turns, 19.6% of all input tokens, 4 denials, ended on a tool
  result; the prime example of "context grows, work does not converge".
- 33b56932 and fb682a1a: 100/80 turns that also ended on a tool result, with
  repeated `ls -la`/`find`/`cp` probes.
- 4644602f and b57489e8: the two denial-heavy sessions (`bash ask.sh` and
  heredoc `cat >` writes); the eval stdin probe accounts for 38 denials in 5
  sessions.
- 6b19868d: `~` reads/writes and `make check` denials, i.e. policy gaps rather
  than risky commands.
- 4208846b: largest single token jump (+30,559) and $0.1176 of cost at 62 turns.
- 508831ab: the only `go test` timeouts (2 occurrences, same run repeated).
- b3921b3c: sandbox root vanished mid-session (`resolve sandbox root: lstat …`).
