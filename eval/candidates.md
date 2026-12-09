# Eval candidates

Raw data of the `run-task.sh` runs that showed a failure signal (T274): one row
per run, appended by `scripts/eval-candidates.sh` at the end of every run, pass
or fail. A row is not a task and changes nothing by itself; a later review
promotes the reproducible ones to scenarios. The manual form,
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

| date | task | signals | cost | parent | status |
| --- | --- | --- | --- | --- | --- |
