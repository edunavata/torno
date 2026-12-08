paths: internal/shell/bwrap_linux.go internal/shell/*_test.go internal/netproxy/connect.go internal/netproxy/connect_test.go
T192 egress proxy refusals must not print on stderr in -p runs.
torno sends slog records at WARN and above to stderr (cmd/torno/main.go, errLevel) and everything to the log file. The proxy logs each refusal as `net.deny` at WARN (internal/shell/bwrap_linux.go logProxyEvent, and the default reporter in internal/netproxy/connect.go), so a -p run prints `time=... level=WARN msg=net.deny ...` on stderr, although the model already gets the refusal in the bash result. Change both to log net.deny at INFO (net.allow stays DEBUG). Keep message names and fields. Update tests that assert the level.
Done when: tests assert INFO for net.deny in both places; `make check` passes.
Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes, write the summary and stop. Finish with one `fix(shell): ... (T192)` line.
