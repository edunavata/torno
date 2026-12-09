paths: internal/shell/bwrap_proxy_linux_test.go

# A sandbox test should not leave core dumps (T277)

internal/shell/bwrap_proxy_linux_test.go has a table row `{"SIGSEGV", "kill -SEGV $$", 139}` that makes bash dump core on every `make check`; on the maintainer's desktop each dump spawns a crash-reporter process that stays alive. Replace the signal with one that terminates without a core dump and still proves the same thing (the exit code of a command killed by a signal is 128+N): use SIGTERM, `kill -TERM $$`, exit code 143, and rename the row. Check the rest of the repo's tests for any other `kill -SEGV`, `kill -ABRT`, `kill -QUIT`, `kill -BUS`, `kill -FPE`, `kill -ILL` or `kill -SYS` and report them without changing files outside paths:.

Done when: the test passes and no core-dumping signal is sent by that file; `make check` passes.

Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one `type(scope): ... (Tn)` line.
