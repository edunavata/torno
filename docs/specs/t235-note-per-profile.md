paths: internal/agent/prompt.go internal/agent/prompt_test.go cmd/torno/main.go cmd/torno/*_test.go docs/ideas/prompt-audit.md
T235 fix: the workspace note must be true per profile (found by Edu after T228, which only checked edit).
A run with `--permission-mode ask -p` showed the model told three false things by internal/agent/prompt.go (WorkspaceNote, scratchNote, NetworkNote): (1) the scratch note says /tmp is "shared by file tools and bash", but in ask (and plan) bash cannot write anywhere, /tmp included; (2) the network note lists the allowlist, but in ask and plan bash cannot use the network in -p (only edit with the sandbox auto-allows bash; plan never has network, D-065); (3) the ask note says "read-only calls run", and the model took `go test`/`go vet` as read-only: in ask they are denied in -p.
Make the note depend on the profile and on autoBash:
- scratch line: in edit with autoBash, "/tmp is a private scratch directory for this session, shared by the file tools and bash, deleted when the session ends"; otherwise "/tmp is a private scratch directory for the file tools (write needs approval in ask); bash cannot write there".
- network line: only when bash can actually reach it (edit with autoBash and the proxy active); otherwise omit the allowlist.
- ask note: say explicitly that only read-only commands run in -p (ls, cat, grep, git log/status/diff and similar) and that builds, tests (go test, go vet, make), writes and network are denied in -p.
Find where cmd/torno appends NetworkNote and pass what is needed. Table test per profile (plan, ask, edit with autoBash, edit without autoBash) x proxy on/off asserting presence or absence of each line. Add a row "F6 ... fixed (T235)" to docs/ideas/prompt-audit.md describing this finding.
Done when tested and `make check` passes.
Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one line `commit: fix(agent): ... (T235)`.

## Fix rounds

Fix round 1 for T235 in this worktree. Change only internal/agent/prompt.go and internal/agent/prompt_test.go. No scratch files, no cd.
scratchPlanNote is not exact: in plan, bash runs in a sandbox where /tmp stays writable (Edu checked `touch /tmp/x` in plan: it works), while the file tools' write and edit are denied. Replace it with: "/tmp is a private scratch directory for this session; in plan bash may write there, the file tools may not, and nothing else is writable." Update the test. Keep `make check` green. Summarize in one bullet and stop. End with: commit: fix(agent): workspace note true per profile (T235)
