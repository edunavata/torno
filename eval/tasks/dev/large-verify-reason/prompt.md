# Name the failed hidden tests in the reason of a failed run

`internal/eval/eval.go` is the harness that runs one evaluation scenario and
turns the output of `verify.sh` into the one-line reason a person reads.

When `verify.sh` fails, the reason has to say what failed. Today it misnames
the hidden tests: a run that fails a test called `TestHiddenFoo` is reported as
`test TestHiddenFoo failed`, and a run that fails an ordinary test is reported
as if it had failed a hidden one.

Fix the reason so that:

- A run whose failed tests are all named `TestHidden...` reads
  `hidden test TestHiddenFoo failed` (plural `hidden tests` when several fail).
- A run whose failed tests are not all hidden reads `test TestFoo failed`, or
  `tests TestFoo, TestBar failed` when several fail.
- At most 3 failed test names are listed; more than 3 adds
  `, +N more` after the last one (for example
  `tests TestA, TestB, TestC, +2 more failed`).
- Everything else stays as it is: the build-failure reason
  (`build failed: main.go:3:9: ...`), the exit-code reason
  (`verify.sh exit 7: boom`) and the plain `verify.sh failed`.

Keep the module building with `go build ./...` and add no dependencies. Other
files name the leading tests too, so read the file before you change it.
