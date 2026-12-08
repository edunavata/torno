paths: LICENSE THIRD_PARTY_NOTICES.md README.md
T257 license: MIT for torno (Edu's choice, 2026-12-08).
1. LICENSE: the standard MIT text, "Copyright (c) 2026 Edu González".
2. THIRD_PARTY_NOTICES.md: the dependencies linked into the release binaries, with their full license texts taken from the module cache (go env GOMODCACHE; read the LICENSE file of github.com/BurntSushi/toml and of mvdan.cc/sh/v3 at the versions in go.mod; if the cache is not readable, stop with blocked: and say which file). Also a short section pointing to eval/tasks/EXERCISM-NOTICE.md for the Exercism-derived scenarios (MIT).
3. README.md: a "License" section at the end: MIT, see LICENSE; third-party notices in THIRD_PARTY_NOTICES.md.
Done when `make check` passes.
Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one line `commit: docs: ... (T257)`.
