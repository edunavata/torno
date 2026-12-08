paths: eval/mutate/**
T236 eval/mutate: better bug reports in generated prompts.
A generated prompt.md for a panicking mutant showed only stack-frame lines ("/tmp/torno-mutate-NNN/mod/.../adddir_test.go:220 +0x158 fp=... sp=... pc=...") and no test name. Build the report from the `go test` output this way:
1. Run the package tests with `-json` (go test -json) and collect, per failed test, its name and its output lines.
2. Report up to 3 failed tests: for each, "--- FAIL: TestName" followed by at most 6 meaningful lines of its output: keep lines with "_test.go:NN:" messages, "panic:" lines and "got"/"want" lines; drop goroutine headers, stack frames (lines matching `\+0x[0-9a-f]+` or ` fp=0x`), "created by", "exit status" and "FAIL" summary lines.
3. Never include the temporary directory: rewrite paths to be relative to the module root.
4. If nothing meaningful remains for a test, say "TestName fails (no message; run the test to see it)".
Keep the rest of the generator unchanged. Tests: table tests of the filter on recorded `go test -json` output samples in eval/mutate/testdata (one assertion failure, one panic with a long stack, one build of several failing tests), asserting the exact report.
Done when tested and `make check` passes.
Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one line `commit: fix(eval): ... (T236)`.
