paths: internal/eval/**, cmd/torno-eval/**, docs/cli-contract.md

# compare: say what the CI can and cannot see (T276)

An external review of internal/eval/compare.go found the statistics correct but easy to misread. Keep the method (two-stage bootstrap, seeds, sign test) exactly as it is; only add reporting.

Task, in the text output of `torno-eval compare` (and the JSON output if compare has one):
1. After the effect line, print the minimum detectable effect: `detectable: only effects of about ±X pp or more` where X is half the width of the 95% CI of the pass effect, in percentage points, rounded to the nearest whole point. When the verdict is "no difference detected", the verdict line adds `(smaller effects are not visible with this sample)`.
2. Print how many bootstrap iterations were valid: `bootstrap: N of M iterations valid` for the pass effect and for the cost ratio, and when fewer than 95% are valid add `(CI from a subset)`.
3. Where cost per pass is printed per arm, add a note that it covers only scenarios each arm solved at least once, while the ratio covers all paired scenarios; one short line is enough.
4. Update docs/cli-contract.md if it documents the compare output.

Done when: table-driven tests cover the detectable line, the valid-iterations line including the subset note, and the verdict suffix; existing compare tests still pass; `make check` passes.

Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one `type(scope): ... (Tn)` line.
