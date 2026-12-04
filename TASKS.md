# Tasks

One task = one prompt = one branch = one commit. Status: [ ] pending, [x] done.
Tool: CC = Claude Code (Sonnet), OC = OpenCode (free), Chat = claude.ai (Opus).

## H0. Repository
- [x] T0 Skeleton, CI, and AGENTS.md (manual)

## H1. Provider and read-only loop (docs/design.md §4)
- [x] T1 internal/config: layered TOML and config.example.toml (OC)
- [x] T2 internal/llm: types and Provider and Stream interfaces (CC)
- [x] T3 internal/llm/openai: SSE client, retries, usage, and cost (CC, after T2)
- [x] T4 internal/llm/catalog: model catalog with 24h cache (OC, after T2)
- [x] T5 internal/tool and builtin: Tool, Registry, truncation; read, glob, grep (OC)
- [x] T6 internal/agent: loop, events, cancellation (CC, after T2 and T5)
- [x] T7 internal/ui/headless and cmd/torno: -p mode, slog logs (OC, after T6)
- [x] T9 provider errors: classification, retry policy owned by agent, model fallback (CC)
- [x] T8 Milestone review against the "done" criteria (Chat)
