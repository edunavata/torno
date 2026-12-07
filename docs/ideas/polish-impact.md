# Did the core-polish milestone cut tool failures and wasted turns? (T155)

Analysis only, no code change. Data: every torno session file under
`~/.local/state/torno/sessions/<dir>/<id>.jsonl` whose `meta` record is before the
snapshot; one JSON object per line, format in docs/architecture.md ("Session format").
Numbers produced by `docs/ideas/logstats/impact.py` (`python3 -I
docs/ideas/logstats/impact.py`), which extends the T91 scripts and reuses their
normalisation, denial texts and turn-limit heuristic.

Periods, by the time of the session's first record:

- BEFORE: before 2026-12-07T01:00:00Z, the T91 baseline.
- MID: 2026-12-07T01:00:00Z up to 2026-12-07T17:23:49Z, wave 0/1 fixes under the old
  permission modes.
- AFTER: from 2026-12-07T17:23:49Z, T129 merged (profiles `plan`/`ask`/`edit`, bash
  auto-allowed in the sandbox, no `--allow` rules in run-task and eval).

Sources: `runtask` (`-home-edu-code-torno-t<N>`), `eval` (`-tmp-torno-eval-*`), `manual`
(everything else). Snapshot: 2026-12-07T19:40:00Z, 830 session files with a meta record,
newest first record 2026-12-07T19:37:17Z. Records written after the snapshot are ignored,
so the numbers below are reproducible from the same log directory.

Caveats:

- The task mix differs between periods. BEFORE eval ran the older scenarios (the
  `dedupe.go` scenario alone replayed across many sessions); AFTER eval is dominated by
  the harder scenarios imported later (T140, T153 Exercism). AFTER also uses different
  models: BEFORE eval had nine (top `gemma-4-31b-it:free` 28, `nemotron-3.5-super-vl:free`
  24); AFTER eval has six (`deepseek-v4.1-flash` 94, `glm-5.3-flash` 94,
  `gemini-3-flash-preview` 49, `qwen3-coder-next` 46, `minimax-m3.1-flash` 46, `kimi-k3`
  27). Run-task is stable (`deepseek-v4.1-flash`: 104 of 129 BEFORE, 13 of 13 AFTER).
- AFTER run-task is small: 13 sessions, 423 model calls. AFTER manual is tiny: 6
  sessions. Only the eval column supports a before/after comparison.
- Sessions before T114 have no `end` record. There the turn-limit share is the T91
  heuristic: the last record is a tool result and the turn count is exactly 50, 60, 80 or
  100. END (wide) adds 30 and 40 for reference; END is the number used below.
- A non-zero exit from bash is a tool `is_error`, so failing tests count as tool errors
  (class "test or build output"): the eval error rate measures the tasks as much as the
  harness.

## 1. Size

| period | source | sessions | model calls | tool calls | calls/session |
| --- | --- | ---: | ---: | ---: | ---: |
| BEFORE | runtask | 129 | 4901 | 6617 | 37.99 |
| BEFORE | eval | 134 | 1499 | 1612 | 11.19 |
| BEFORE | manual | 68 | 666 | 934 | 9.79 |
| MID | runtask | 35 | 1124 | 1520 | 32.11 |
| MID | eval | 71 | 805 | 933 | 11.34 |
| MID | manual | 18 | 185 | 267 | 10.28 |
| AFTER | runtask | 13 | 423 | 562 | 32.54 |
| AFTER | eval | 356 | 3926 | 4011 | 11.03 |
| AFTER | manual | 6 | 29 | 38 | 4.83 |

## 2. Denied tool calls and non-denial tool errors

Per 100 tool calls and per 100 model calls.

| period | source | denied | /100 tool calls | /100 model calls | errors | /100 tool calls | /100 model calls |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| BEFORE | runtask | 839 | 12.68 | 17.12 | 209 | 3.16 | 4.26 |
| BEFORE | eval | 363 | 22.52 | 24.22 | 62 | 3.85 | 4.14 |
| BEFORE | manual | 127 | 13.60 | 19.07 | 20 | 2.14 | 3.00 |
| MID | runtask | 38 | 2.50 | 3.38 | 30 | 1.97 | 2.67 |
| MID | eval | 180 | 19.29 | 22.36 | 33 | 3.54 | 4.10 |
| MID | manual | 39 | 14.61 | 21.08 | 3 | 1.12 | 1.62 |
| AFTER | runtask | 0 | 0.00 | 0.00 | 18 | 3.20 | 4.26 |
| AFTER | eval | 24 | 0.60 | 0.61 | 341 | 8.50 | 8.69 |
| AFTER | manual | 9 | 23.68 | 31.03 | 2 | 5.26 | 6.90 |

## 3. Endings and turns per session

END = sessions ending on the turn limit; WIDE = END plus the 30/40-turn heuristic
(histogram in the last column, one entry per session's last `end` reason).

| period | source | END | % sessions | WIDE | % sessions | tool-result end | % sessions | median turns | p90 turns | end reasons |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | --- |
| BEFORE | runtask | 30 | 23.3 | 33 | 25.6 | 43 | 33.3 | 35 | 60 | stop 1, cancelled 1 |
| BEFORE | eval | 0 | 0.0 | 2 | 1.5 | 13 | 9.7 | 9 | 20 | – |
| BEFORE | manual | 1 | 1.5 | 1 | 1.5 | 6 | 8.8 | 6 | 22 | – |
| MID | runtask | 18 | 51.4 | 18 | 51.4 | 0 | 0.0 | 31 | 50 | stop 16, max_turns 18, cancelled 1 |
| MID | eval | 0 | 0.0 | 0 | 0.0 | 12 | 16.9 | 9 | 21 | – |
| MID | manual | 2 | 11.1 | 2 | 11.1 | 3 | 16.7 | 4 | 30 | cancelled 2, stop 10, max_turns 2 |
| AFTER | runtask | 5 | 38.5 | 5 | 38.5 | 0 | 0.0 | 26 | 60 | stop 7, max_turns 5 |
| AFTER | eval | 8 | 2.2 | 8 | 2.2 | 2 | 0.6 | 9 | 20 | stop 344, length 1, max_turns 8 |
| AFTER | manual | 0 | 0.0 | 0 | 0.0 | 0 | 0.0 | 5 | 11 | stop 5, cancelled 1 |

## 4. Eval turns after the first green `go test` / `make check`

Same rule as internal/eval/green.go: the first bash `make check` or `go test` whose
result is not an error, then the assistant messages after it.

| period | sessions | reached green | % | median turns after | p90 turns after | turns after green | total turns | % turns after green |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| BEFORE | 134 | 66 | 49.3 | 3 | 11 | 305 | 1499 | 20.3 |
| MID | 71 | 38 | 53.5 | 3 | 9 | 175 | 805 | 21.7 |
| AFTER | 356 | 251 | 70.5 | 2 | 13 | 1275 | 3926 | 32.5 |

## 5. AFTER top 10 denial reasons

Normalised as in T91: `/tmp/torno-eval-*` to `<tmp>`, other `/tmp` to `<tmpfile>`, home
and system paths to `<path>`, numbers to `N`, bash inputs reduced to subcommand plus first
argument. Columns: count, sessions, of which eval, reason (tool, text).

| count | sessions | eval | reason |
| ---: | ---: | ---: | --- |
| 21 | 16 | 21 | write: path is outside the working directory |
| 2 | 1 | 2 | write: protected path (`<tmp>` only a human can change it; allow rules do not apply |
| 1 | 1 | 1 | grep: path is outside the working directory |
| 1 | 1 | 0 | bash: subcommand "git log": no rule allows this call |
| 1 | 1 | 0 | bash: subcommand "id": no rule allows this call |
| 1 | 1 | 0 | bash: subcommand "touch <arg>": no rule allows this call |
| 1 | 1 | 0 | bash: subcommand "curl -sS": no rule allows this call |
| 1 | 1 | 0 | edit: path is outside the working directory |
| 1 | 1 | 0 | bash: subcommand "make check": no rule allows this call |
| 1 | 1 | 0 | bash: subcommand "go test": no rule allows this call |

23 of the 24 eval denials are writes (21 to `/tmp` scratch files such as
`/tmp/torno-eval-checks/check_test.go` or `/tmp/check/main.go`, 2 to a protected path).

## 6. AFTER top 10 error texts

Columns: count, sessions, of which eval, tool, first line of the error text.

| count | sessions | eval | tool | text |
| ---: | ---: | ---: | --- | --- |
| 40 | 20 | 40 | edit | old_string not found in `<tmp>` it must match exactly, whitespace and indentation included |
| 18 | 18 | 18 | write | `<tmp>` has not been read in this session; read it before changing it |
| 17 | 2 | 17 | bash | --- FAIL: TestSolve (N.Ns) |
| 16 | 2 | 16 | bash | === RUN   TestMakeChain |
| 15 | 11 | 15 | edit | `<tmp>` has not been read in this session; read it before changing it |
| 15 | 2 | 15 | bash | === RUN   TestSolve |
| 12 | 12 | 9 | bash | [exit code N] |
| 12 | 6 | 12 | bash | bash: line N: cd: `<tmpfile>` No such file or directory |
| 11 | 1 | 11 | bash | Traceback (most recent call last): |
| 8 | 8 | 8 | bash | cp: cannot stat '`<tmpfile>` No such file or directory |

## 7. Non-denial errors by class

Classes assigned from the error text as in T91; counts with per-100-tool-call rate.

| period | source | classes (count, per 100 tool calls) |
| --- | --- | --- |
| BEFORE | runtask | read-before-write 94 (1.42); exit code only 63 (0.95); old_string not found 14 (0.21); test or build output 11 (0.17); missing path or argument 7 (0.11); identical strings 4 (0.06); other 4 (0.06); changed on disk 3 (0.05); multiple matches 3 (0.05); timeout 3 (0.05); cancelled 2 (0.03); repeated read 1 (0.02) |
| BEFORE | eval | test or build output 17 (1.05); exit code only 15 (0.93); old_string not found 12 (0.74); read-before-write 10 (0.62); multiple matches 3 (0.19); identical strings 2 (0.12); timeout 1 (0.06); changed on disk 1 (0.06); other 1 (0.06) |
| BEFORE | manual | exit code only 9 (0.96); multiple matches 3 (0.32); missing path or argument 3 (0.32); cancelled 2 (0.21); read-before-write 1 (0.11); other 1 (0.11); test or build output 1 (0.11) |
| MID | runtask | exit code only 12 (0.79); read-before-write 10 (0.66); old_string not found 4 (0.26); missing path or argument 2 (0.13); other 1 (0.07); test or build output 1 (0.07) |
| MID | eval | test or build output 15 (1.61); exit code only 6 (0.64); old_string not found 5 (0.54); read-before-write 4 (0.43); missing path or argument 1 (0.11); other 1 (0.11); identical strings 1 (0.11) |
| MID | manual | other 2 (0.75); missing path or argument 1 (0.37) |
| AFTER | runtask | exit code only 9 (1.60); read-before-write 5 (0.89); old_string not found 1 (0.18); other 1 (0.18); identical strings 1 (0.18); changed on disk 1 (0.18) |
| AFTER | eval | test or build output 123 (3.07); exit code only 109 (2.72); old_string not found 40 (1.00); read-before-write 33 (0.82); other 17 (0.42); missing path or argument 6 (0.15); changed on disk 6 (0.15); timeout 5 (0.12); identical strings 2 (0.05) |
| AFTER | manual | other 1 (2.63); identical strings 1 (2.63) |

## Appendix: incidents by tool, and the BEFORE/MID lists

| period | source | tool: results / denials / errors, errors per 100 |
| --- | --- | --- |
| BEFORE | runtask | bash 3369/779/84 2.49; edit 1383/14/112 8.10; read 1378/11/4 0.29; write 279/19/7 2.51; grep 175/0/2 1.14; glob 33/16/0 0.00 |
| BEFORE | eval | bash 761/305/33 4.34; read 272/1/0 0.00; edit 244/20/22 9.02; write 184/35/6 3.26; glob 139/2/0 0.00; grep 11/0/0 0.00; rungo 1/0/1 100.00 |
| BEFORE | manual | bash 443/113/12 2.71; read 317/8/4 1.26; edit 80/1/4 5.00; grep 56/0/0 0.00; glob 27/2/0 0.00; write 11/3/0 0.00 |
| MID | runtask | bash 660/37/13 1.97; read 431/0/1 0.23; edit 332/0/16 4.82; write 47/0/0 0.00; grep 37/0/0 0.00; outline 11/0/0 0.00; glob 2/1/0 0.00 |
| MID | eval | bash 486/172/22 4.53; read 158/2/1 0.63; edit 131/0/7 5.34; write 103/5/3 2.91; glob 45/0/0 0.00; grep 10/1/0 0.00 |
| MID | manual | read 124/1/2 1.61; bash 108/37/0 0.00; outline 10/0/0 0.00; edit 9/0/1 11.11; glob 8/1/0 0.00; grep 8/0/0 0.00 |
| AFTER | runtask | bash 227/0/9 3.96; read 145/0/0 0.00; edit 142/0/8 5.63; write 30/0/1 3.33; grep 14/0/0 0.00; outline 4/0/0 0.00 |
| AFTER | eval | bash 1808/0/240 13.27; edit 788/0/65 8.25; read 707/0/11 1.56; write 432/23/21 4.86; glob 149/0/0 0.00; grep 111/1/0 0.00; outline 12/0/0 0.00; run 3/0/3 100.00; finish 1/0/1 100.00 |
| AFTER | manual | bash 22/7/0 0.00; read 10/0/0 0.00; edit 4/2/2 50.00; glob 1/0/0 0.00; grep 1/0/0 0.00 |

BEFORE top 10 denials: bash approval-needed 426 (69 sessions); `sed -n` 50 (39); `cat` 44
(43); `bash <path>` 41 (5); write approval-needed 37 (17); `ls <arg>` outside cwd 34 (22);
`gofmt -l` 28 (22); edit approval-needed 27 (16); `rm -f` after a directory change 24 (18);
`ls -la` outside cwd 19 (15).

BEFORE top 10 errors: edit read-before-write 89 (33 sessions); `[exit code N]` 23 (21);
edit old_string-not-found in `<path>` 14 (10); in `<tmp>` 12 (9); identical strings 6 (6);
write read-before-write in `<path>` 6 (6); `N matches in <path>` 6 (6); read no such file 5
(2); edit read-before-write in `<tmp>` 5 (3); write read-before-write in `<tmp>` 5 (5).

MID top 10 denials: `rm <path>` 26 (18); `cat` 21 (21); `rm -f` 11 (8); `xargs wc` plan
read-only 7 (2); `grep -rn` 6 (6); `xargs wc` no rule 6 (5); write outside cwd 5 (4);
`ls <arg>` outside cwd 4 (3); `printf y\n` 4 (4); `rm <arg>` 4 (3).

MID top 10 errors: edit read-before-write in `<path>` 10 (6); `[exit code N]` 7 (5); edit
old_string-not-found in `<tmp>` 5 (4); bash `# example.com/cli` 5 (3); edit
old_string-not-found in `<path>` 4 (3); edit missing `path` 3 (2); read symbol plus offset
3 (2); `=== RUN TestSanity` 3 (2); write read-before-write in `<tmp>` 3 (3); `--- FAIL:
TestParse` 3 (1).

## Conclusions

- Denials collapsed where the sandbox covers bash: eval 22.52 to 0.60 per 100 tool calls
  (363 to 24 of 4011), run-task 12.68 to 0.00 (839 to 0 of 562). MID run-task was already
  2.50, so most of the drop is T129's auto-allow, not the wave 0/1 fixes.
- The whole "no rule allows this call" and "requires approval" class disappeared from the
  AFTER list (BEFORE had 426 approval-needed bash calls alone); what is left is a path
  rule: 21 of 24 eval denials are writes to `/tmp` scratch files and 2 to a protected
  path, plus one grep of `/tmp`.
- Non-denial tool errors rose in eval, 3.85 to 8.50 per 100 tool calls (62 to 341), but
  most of the rise is task outcome, not tool breakage: 123 test-or-build-output and 109
  exit-code-only, from the harder scenarios imported after the milestone. The tool-level
  part of the rise is 40 old_string-not-found and 33 read-before-write, and 33 of those 33
  are on `/tmp` scratch paths (18 write, 15 edit), i.e. the same outside-cwd scratch
  pattern.
- Run-task, the column that is not a benchmark, is flat on errors (3.16 to 3.20 per 100
  tool calls, 209 to 18) with read-before-write down (94 to 5, 1.42 to 0.89 per 100) and
  exit-code-only still the largest class (1.60 per 100). The read-before-write gate works;
  what remains is the model running commands whose non-zero exit is normal (grep that
  finds nothing, tests that fail).
- Turn counts did not improve: run-task median 35 to 26 but p90 60 to 60 on 13 sessions;
  eval median 9 and p90 20 unchanged. Sessions ending on the turn limit went from 23.3%
  to 38.5% in run-task (30/129 to 5/13, small sample, MID 51.4%) and eval now reports 8
  exact `max_turns` ends of 353 end records (2.2%).
- More eval sessions reach a green check (49.3% to 70.5%) but they waste more turns after
  it: 1275 of 3926 eval turns (32.5%) come after the first green `go test`/`make check`,
  against 305 of 1499 (20.3%) in BEFORE, with p90 11 to 13. Wasted turns are the metric
  the milestone did not move.
- Worth a task: the outside-cwd scratch write. 21 eval denials and 33 errors (40
  old_string-not-found on `<tmp>` included) come from the model writing verification files
  into `/tmp` instead of a writable path inside the cwd; either give eval sandboxes a
  scratch dir inside the working directory or teach the prompt where scratch files are
  allowed.
- Worth a task: check the eval scenario set before repeating this measurement. AFTER eval
  is a different and harder mix (356 sessions, Exercism scenarios) than BEFORE (134,
  `dedupe.go`-style), so the eval error rate compares task difficulty as much as harness
  behaviour; a scenario-pinned rerun of the two periods would separate them.
