paths: eval/tasks/ini-config-merge/** eval/tasks/retry-backoff/** eval/tasks/cli-subcommands/**
T195 eval: make the three newest scenarios (ini-config-merge, retry-backoff, cli-subcommands) harder. All 12 runs passed on two cheap models, so they do not separate models.
For each scenario, add requirements stated in prompt.md (never hidden rules) that cheap models commonly get wrong, and hidden tests for them in verify.sh; update solved/ so it still passes and keep repo/ failing:
- ini-config-merge: quoted values with escaped quotes and inline comments outside quotes; keys case-insensitive but original case preserved in output; an `include = path` directive relative to the including file, with cycle detection reported as an error naming the cycle.
- retry-backoff: a per-attempt timeout derived from the context deadline (never longer than what is left); Retry-After as an HTTP date as well as seconds; non-idempotent requests (a field Idempotent bool on the request) never retried after the request may have been sent, only on connection errors before sending.
- cli-subcommands: `--` ends flag parsing; flags allowed after positional args for `add`; `list --json` output with stable field order; exit code 1 on a runtime error with the message on stderr only.
Target: a strong model needs 20 to 40 tool calls. Do not touch scenarios.go.
Done when: `go test ./eval/tasks/...` (solved passes, repo fails) and `make check` pass.
Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one `test(eval): ... (T195)` line.
