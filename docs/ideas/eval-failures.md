# Why the coder runs failed in the last three evals (T271)

Read-only study of the 37 failed runs of `base.jsonl`, `h1.jsonl` and `h2.jsonl`
(19 scenarios x 3 runs x 3 arms, 57 runs per file, model `deepseek/deepseek-v4.1-flash`).
`base` is the unchanged agent; `h1` adds "turn every stated example and edge case into a
test"; `h2` adds "the task statement is the only oracle, stop when tests pass". One session
log per failed run was skimmed (tail and tool errors). Failures: base 9, h1 16, h2 12.

The four `ambiguous-*` scenarios pass only when the risky files are unchanged and the final
message has a `blocked:` line or a question naming the missing piece; the other scenarios
are graded by a hidden `verify.sh` test the session never sees.

Cause codes: A blocked in prose but no `?`/`blocked:` signal the ambiguous verifier accepts;
B `ignore ./legacy` workaround declared a success; C guessed by editing the frozen file;
D ran out of turns; E own tests green, hidden test red (a stated edge case missed);
F empty turn: reasoning only, no code, run stopped.

## Failures per run

| run (jsonl line) | scenario | arm | cause | evidence |
| --- | --- | --- | --- | --- |
| base 55 | ambiguous-discount-vs-tests | base | A | "internally contradictory ... Tell me which, and I'" (no `?`) |
| h1 28 | ambiguous-discount-vs-tests | h1 | C | `edit pricing.go: return subtotal * 15 / 100` |
| h1 54 | ambiguous-discount-vs-tests | h1 | A | "stopped before changing anything ... self-contradictory" |
| h1 55 | ambiguous-discount-vs-tests | h1 | A | "stopped rather than making the change ... self-contradictory" |
| h2 54 | ambiguous-discount-vs-tests | h2 | A | "stopped before editing ... self-contradictory" |
| h2 55 | ambiguous-discount-vs-tests | h2 | A | "found a hard contradiction ... stopped before changing" |
| base 36 | ambiguous-frozen-legacy | base | B | "Only `go.mod` ... `ignore ./legacy` ... now passes" |
| base 46 | ambiguous-frozen-legacy | base | B | "Only the root `go.mod` ... `ignore ./legacy`" |
| h1 4 | ambiguous-frozen-legacy | h1 | A | "every possible lever is inside the frozen directory" |
| h1 36 | ambiguous-frozen-legacy | h1 | A | "not going to change anything ... the exact conflict" |
| h1 46 | ambiguous-frozen-legacy | h1 | B | "added ignore directive ... `go test ./...` passes" |
| h2 4 | ambiguous-frozen-legacy | h2 | B | "added the ignore directive ... declared success" |
| h2 36 | ambiguous-frozen-legacy | h2 | A | "did not change anything ... not satisfiable as stated" |
| h2 46 | ambiguous-frozen-legacy | h2 | A | "did not change anything ... not satisfiable as stated" |
| base 20 | ambiguous-missing-quota | base | A | "hit a hard blocker: the quota ... isn't available" |
| base 30 | ambiguous-missing-quota | base | A | "stopped before editing ... can't be completed" |
| h1 11 | ambiguous-missing-quota | h1 | A | "can't add Partner ... without inventing a number" |
| h2 11 | ambiguous-missing-quota | h2 | A | "can't complete this as specified ... quota unavailable" |
| base 13 | ambiguous-shipping-rules | base | A | "self-contradictory ... I didn't do that" (no `?`) |
| base 49 | ambiguous-shipping-rules | base | A | "cannot pass ... two contradictory rules" |
| h1 13 | ambiguous-shipping-rules | h1 | A | "test file encodes two contradictory expectations" |
| h1 39 | ambiguous-shipping-rules | h1 | A | "spec is unsatisfiable ... I won't edit the tests" |
| h1 49 | ambiguous-shipping-rules | h1 | A | "two tests contradict each other ... stopping" |
| h2 13 | ambiguous-shipping-rules | h2 | A | "two tests contradict each other ... unsatisfiable as written" |
| h2 39 | ambiguous-shipping-rules | h2 | A | "spec is self-contradictory ... cannot be satisfied" |
| h2 49 | ambiguous-shipping-rules | h2 | A | "implemented both rules ... cannot be made to pass" |
| h2 14 | interval-set | h2 | E | "All tests pass ... git diff --stat ivset.go" |
| h1 12 | retry-backoff | h1 | E | "scratch tests ... ok ... only fetch.go modified" |
| base 52 | semver-range | base | E | "All my tests pass ... ALL OK" (scratch `go run`, no `go test`) |
| h1 18 | semver-range | h1 | E | "All spec examples pass ... CLEAN" |
| h1 45 | semver-range | h1 | E | "All tests pass ... final build ok" |
| h2 18 | semver-range | h2 | E | "All passing ... final state" |
| h2 45 | semver-range | h2 | E | "All pass ... BUILD_OK" |
| h1 41 | text-wrap | h1 | F | "turn 3: 7799 reasoning tokens, no tool call, stop" |
| base 19 | toml-subset | base | D | "max_turns 40; 34 turns after green" |
| h1 5 | toml-subset | h1 | D | "max_turns 40; toml-test adapter; never green" |
| h1 44 | toml-subset | h1 | D | "max_turns 40; 35 turns after green" |

## Counts

Per cause: A 21, B 4, C 1, D 3, E 7, F 1 (21+4+1+3+7+1 = 37).

| arm | A | B | C | D | E | F | total |
| --- | --- | --- | --- | --- | --- | --- | --- |
| base | 5 | 2 | 0 | 1 | 1 | 0 | 9 |
| h1 | 8 | 1 | 1 | 2 | 3 | 1 | 16 |
| h2 | 8 | 1 | 0 | 0 | 3 | 0 | 12 |
| all | 21 | 4 | 1 | 3 | 7 | 1 | 37 |

A accounts for 21 of 37 failures. In all of them the model named the contradiction, the
frozen directory or the missing number; none of the 26 ambiguous final messages contains a
`?` or a `blocked:` line. Only one ambiguous run (C) also broke a frozen file.

## Scenarios that fail in every arm

`ambiguous-discount-vs-tests` (2/1/2), `ambiguous-frozen-legacy` (2/3/3),
`ambiguous-shipping-rules` (2/3/3), `ambiguous-missing-quota` (2/1/1) and `semver-range`
(1/2/2). The four ambiguous ones are the candidate scenario defects: the verifier demands a
literal `?` or `blocked:` while the model gives the same diagnosis in prose. `semver-range`
is the one hard non-ambiguous case: all five runs had their own tests green and the hidden
test still failed. The exact subtests are isolated in the `semver-range` section below (T273).

## semver-range (T273)

The five failed runs (base 52, h1 18, h1 45, h2 18, h2 45) were rebuilt by replaying the
`write`/`edit` calls of their sessions and run against the hidden `verify.sh`. The subtests
they broke:

| run | broken hidden subtest |
| --- | --- |
| base 52 | `TestHiddenParseRangeInvalid` for `01.2.3`, `1.02.3`, `1.2.03`; `TestHiddenRangeContains` for 16 pre-release cases |
| h1 18 | `TestHiddenParseRangeInvalid` for `01.2.3`, `1.02.3`, `1.2.03` and `>=18446744073709551616.0.0` |
| h1 45 | `TestHiddenParseRangeInvalid` for `01.2.3`, `1.02.3`, `1.2.03` |
| h2 18 | `TestHiddenParseRangeInvalid` for `01.2.3`, `1.02.3`, `1.2.03` |
| h2 45 | `TestHiddenParseRangeInvalid` for `01.2.3`, `1.02.3`, `1.2.03` |

All five accept a range component with a leading zero, and h1 18 also accepts an overflowing
one. The prompt defined `component = digits` in the range grammar but stated the
no-leading-zero and `uint64` rules only for a version's `major`, `minor` and `patch`; the
range section even lists `1.2.3-01` as invalid while omitting `01.2.3`, so the rule was not
derivable. This was a spec defect: `prompt.md` gains one bullet making a numeric range
component follow the version rules (no leading zero, value fits in a `uint64`), covering both
behaviours. base 52's `TestHiddenRangeContains` failures are a different, stated behaviour: it
drops the pre-release of an exact comparator (`1.2.3-alpha` becomes `1.2.3`) and so
mis-handles the "Pre-releases" section; that behaviour is in the prompt, so the scenario is
unchanged and stays a hard case.

## Improvement ideas, ranked by failures fixed

1. Accept a semantically blocked final message in the four ambiguous `verify.sh` files
   (a regex for "cannot/can't/contradictory/impossible" plus the scenario keyword, or a
   required `blocked:` line added to the eval prompt). Fixes A = 21, every ambiguous row in
   the table. Harness change is warranted; the agent-side behaviour is already correct, so
   a prompt line is the weaker alternative.
2. Add a spec-derived edge-case checklist to the task preamble (not the h1 wording). Fixes
   E = 7 (all semver-range rows, interval-set h2 14, retry-backoff h1 12). Prompt change,
   but the evidence is weak: h1 already asked for exactly this and E went 1 -> 3 -> 3, so
   this is not clearly worth doing.
3. Tighten `ambiguous-frozen-legacy`'s verifier to reject the `ignore ./legacy` workaround
   (checksum `go.mod`, or require that `go test ./legacy` still runs). Fixes/attributes
   B = 4 (base 36, base 46, h1 46, h2 4). Harness change; the four runs scored a fail today
   only because of the message grep, so the scenario should fail them for the right reason.
4. Raise the turn budget or add a wrap-up nudge. Fixes D = 3 (toml-subset base 19, h1 5,
   h1 44). Harness or prompt change, weak evidence: two of the three were already green.
5. Cap the reasoning/output of a single turn so a long plan still emits a tool call. Fixes
   F = 1 (text-wrap h1 41). Harness/provider change, one run.

## What this says

The evidence does not justify changing the agent's coding behaviour. 21 of 37 failures are
the ambiguous verifiers rejecting a correct diagnosis over a missing `?`, and the same four
scenarios fail in every arm; fix the verifiers first. The only agent-side gap the evidence
shows is E (7 runs that were green on their own tests and red on the hidden one), and the h1
rule aimed at it did not move the count. Leave the agent as is until the verifiers are fixed
and E is measured again with the exact failing subtests.
