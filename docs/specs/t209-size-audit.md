paths: docs/ideas/size-audit.md
T209 audit: size and dead code across the repo (pillar 4, now "small and understandable", D-075). Read-only: write only docs/ideas/size-audit.md.
1. Lines of Go per package (production vs tests), from `go list` and wc, as a table, largest first; scenario copies under eval/ counted separately.
2. Dead code: run `go vet ./...` and, if available offline, `staticcheck -checks U1000 ./...` or `deadcode ./...` (do not install anything; if neither tool is present, find unexported functions with no reference using grep over the package, and say the method used). List each candidate with file:line and whether it is really unused (check tests and build tags).
3. Duplication: functions or blocks repeated across packages (e.g. path handling, JSON helpers), with locations.
4. Packages with more than one job, or exported API with a single caller.
5. Recommendations ranked by lines saved and risk, each one line; nothing is changed in this task.
Under 150 lines, tables first. Follow AGENTS.md. When the file is written and `make check` passes, write the summary and stop. Finish with one line `commit: docs(ideas): ... (T209)`.
