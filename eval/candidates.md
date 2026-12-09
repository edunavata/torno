# Eval candidates

Rules of the eval candidate backlog (T274). The raw data is the local file
`eval/candidates.local.md` next to this one: one row per `run-task.sh` run that
showed a failure signal, appended by `scripts/eval-candidates.sh` at the end of
every run, pass or fail. The local file is git-ignored, so a row never dirties
the main checkout, and the script creates it with the table header when it is
missing. A row is not a task and changes nothing by itself; the rows promoted
during the weekly review are recorded by hand below. The manual form,
`scripts/eval-candidates.sh --manual N SLUG "reason"`, records a task that had to
fix what an earlier one broke.

Signals (a row is written when at least one fires):

- `out of turns`: a run ended on `--max-turns`.
- `torno exit <C>`: the last `torno` run did not exit 0 (max cost, loop detected,
  a denied streak, ...).
- `make check failed`.
- `gate failed`: a changed file outside `paths:`, a named test missing or red, or
  the eval smoke check broken.
- `fix round`: the fresh session after max turns ran.
- `escalated`: the retry session with `--escalate-model` ran.
- `cost > 3x median`: the run cost more than three times the median of the last
  20 `Torno-Cost` values of the task commits (`git log`); left out when there is
  no such data.
- `manual: <reason>`: a task that had to fix what an earlier one broke.

Promotion rule: a row becomes a scenario only when it is reproducible from the
parent commit named in the row, checkable by a test, and the failure is the
model's or torno's and not a bad spec. A bad spec is fixed in the spec instead,
never by promoting a scenario for it. Review 15 minutes a week, promote at most
2 or 3 rows, and calibrate the promoted scenarios in a batch of about 5.
Promoted scenarios go to `eval/tasks/dev`; the private heldout is unchanged.

## Promoted candidates

Written by hand during the weekly review, one line per row of the local file
that became a scenario; the signals are copied from that row.

| date | task | signals | scenario |
| --- | --- | --- | --- |
