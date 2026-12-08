paths: internal/config/** internal/agent/** cmd/torno/** README.md docs/cli-contract.md docs/design.md docs/architecture.md
T249 config: coder becomes the default model with glm-flash as its fallback (Edu, 2026-12-08, D-082), and the fallback price ceiling rises from $0.40 to $0.50 per 1M output tokens to allow it (Edu's decision; D-021/D-024 changed).
Evidence: on the 15 discriminating scenarios coder passes 88.9% vs glm-flash 53.3%, effect +0.36, 95% CI [0.11, 0.58], sign test p 0.02, cost per passed run $0.032 vs $0.038.
1. internal/agent/retry.go: MaxFallbackCompletionPrice = 0.50e-6. Update its comment and every doc or comment that states $0.40 (grep for 0.40 and "0.40"), including docs/design.md with a "> Changed: 2026-12-08, ceiling $0.50 so glm-flash can back coder (Edu)" line next to D-021/D-024 text. The rule itself stays: no fallback above the ceiling, never from free to paid.
2. Built-in/example config (internal/config/config.example.toml and wherever the built-in default lives): default_model = "coder"; coder gets fallback = ["glm-flash"]; glm-flash keeps fallback = ["mimo-flash"]. Fix the comments that call glm-flash the default and the one that says coder is over the ceiling.
3. README.md, docs/cli-contract.md, docs/architecture.md: wherever they name the default model or the ceiling.
Tests: the ceiling test (a fallback at $0.50 is kept, one at $0.51 dropped), and the config tests for the default alias and the coder chain.
Done when tested and `make check` passes.
Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one line `commit: feat(config): ... (T249)`.
