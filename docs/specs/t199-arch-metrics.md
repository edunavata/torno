paths: docs/architecture.md
T199 docs: document the metrics wave (T194, T196, T197) in docs/architecture.md.
Add a subsection "### Run metrics and budget note (T194, T196, T197)" after the "Network egress through the proxy (milestone N)" subsection. One Mermaid `flowchart TD` and 3 to 5 plain lines, verified against the code (internal/agent/agent.go budgetNote/budgetClose/budgetLine, internal/agent/metrics.go, internal/ui/headless/headless.go, scripts/run-task.sh, scripts/task-trailers.sh):
- the agent loop counts model time, tool time, tool calls and errors per tool, retries, fallback;
- at 80% of max_turns (limit >= 5) or max_cost, one budget line is armed and appended once to the next tool result;
- at the end, the result JSON carries the metrics;
- run-task.sh reads the run JSON(s) and writes the trailer block to the worktree's git dir; the task commit gets the trailers (Torno-Model resolved id, Torno-Alias, Torno-Runs, Torno-Turns, Torno-Cost, Torno-Duration, Torno-Session, Torno-Gate).
Mermaid node ids must not be reserved words (class, end, style, click, subgraph, graph, default, linkStyle, classDef); use ids like `loop1`, `armnote`. Quote labels with parentheses or special characters.
Follow AGENTS.md. Do not edit other files. When `make check` passes, write the summary and stop. Finish with one `docs(architecture): ... (T199)` line.
