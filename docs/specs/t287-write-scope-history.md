paths: docs/ideas/write-scope-history.md
read_paths: ~/.cache/run-task

# Study: how often did tasks write outside their spec's paths: (T287)

Context: torno will get an optional --write-scope (worktree read-only except the given paths) that run-task.sh would fill from the spec's paths:. Before turning it on, measure whether going outside paths: was cheating or legitimate need.

Inputs: git history of this repo (commit trailers `Torno-Gate:`, and `git log` bodies), archived specs in docs/specs/*.md (their `paths:` line), and the run-task gate logs in ~/.cache/run-task/ (files named after tasks; the gate prints one line per check, e.g. a `paths` or `untracked` failure listing the files).

Task: find every run whose gate failed (or warned) because a file was outside paths: or untracked outside paths:. For each: task, files outside, and a classification: legit (testdata, generated file, doc the spec forgot, a helper file the change needs), spec too narrow, cheating (edited tests or files to make checks pass), or stray (scratch file left behind). Also count tasks whose final committed diff touched a file not matched by their archived spec's paths: (compare `git show --stat` of the task commit with docs/specs/tN-*.md), since a human may have widened it by hand.

Write docs/ideas/write-scope-history.md (under 80 lines): table, counts per class, and a recommendation: turn --write-scope on in run-task.sh as is, or first change the spec template (which patterns to add by default, e.g. testdata of the named packages).

Done when: every gate log with a paths or untracked failure is in the table, counts add up, `make check` passes.

Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one `type(scope): ... (Tn)` line.
