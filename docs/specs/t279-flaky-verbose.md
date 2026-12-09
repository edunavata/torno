paths: internal/ui/headless/*_test.go

# Flaky TestNoVerboseUnchanged/json (T279)

CI failed on main: internal/ui/headless TestNoVerboseUnchanged/json compares stdout with verbose off and on byte for byte, and the result JSON carries "duration_ms", which differed (4 vs 0) between the two runs. Make the test compare the outputs with the timing fields (duration_ms, model_ms, tool_ms) normalized, or inject a fixed clock if the code under test already accepts one; do not change non-test code. Check the other subtests and tests in the package for the same timing comparison and fix them the same way.

Done when: `go test -race -count=20 -run TestNoVerboseUnchanged ./internal/ui/headless` passes; `make check` passes.

Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one `type(scope): ... (Tn)` line.
