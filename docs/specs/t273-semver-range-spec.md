paths: eval/tasks/dev/semver-range/**, docs/ideas/eval-failures.md
read_paths: /tmp/claude-1000/s/230605531832/scratchpad/evals ~/.local/state/torno/sessions

# semver-range: spec defect or hard case? (T273)

docs/ideas/eval-failures.md (cause E) shows semver-range failing in every arm: in 5 runs the model's own tests were green and the hidden check (eval/tasks/dev/semver-range/verify.sh) still failed. Failed runs: the semver-range rows with pass false in /tmp/claude-1000/s/230605531832/scratchpad/evals/{base,h1,h2}.jsonl; each has session_path.

Task:
1. Find which hidden check each failed run broke: copy each run's final source (rebuild it from the edit/write calls in its session, or reason from the code) and compare with verify.sh and the hidden test. Name the subtest and the behaviour.
2. Decide for each behaviour: is it stated in prompt.md (or derivable without guessing)? If NOT stated, the spec is defective: add the missing rule to prompt.md in one or two sentences, without giving away the implementation, and keep the canary. If it IS stated, change nothing in the scenario: it is a hard case.
3. Add a short "semver-range" section to docs/ideas/eval-failures.md with the finding and what changed.

Done when: the failing hidden check of each of the 5 runs is named; prompt.md is changed only if a behaviour was unstated; solved/ still passes and repo/ still fails (existing tests in eval/tasks); `make check` passes.

Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one `type(scope): ... (Tn)` line.
