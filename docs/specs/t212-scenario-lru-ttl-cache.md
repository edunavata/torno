paths: eval/tasks/lru-ttl-cache/** eval/tasks/scenarios.go
T212 eval: new discriminating scenario `lru-ttl-cache` (R4 in docs/ideas/eval-strategy.md: grow the pool of scenarios that separate cheap models; read section 4 and eval/tasks/retry-backoff as the reference of the target difficulty).

Create eval/tasks/lru-ttl-cache/ with the layout of the other scenarios: repo/ (a small Go module, stdlib only, that builds, with a realistic starting point spread over at least two files), prompt.md (precise rules with examples, every requirement stated, ending with "Keep the module building with `go build ./...` and add no dependencies."), verify.sh (hidden tests written into the module then `go test`), solved/ (reference solution). Add "lru-ttl-cache" to Names in eval/tasks/scenarios.go in alphabetical order.

The scenario: repo/ has a package cache with a plain map-based Cache[K comparable, V any] with Get and Set. Task: make it a size-bounded LRU with per-entry TTL behind an injectable clock: Set(k, v, ttl) (ttl 0 means no expiry), Get refreshes recency only for unexpired entries, expired entries count as absent and are evicted lazily, Len counts only live entries, an OnEvict callback with the reason (capacity, expired, replaced, deleted) called outside the lock, safe for concurrent use (hidden tests run with -race).

Difficulty target: a strong model needs 20 to 40 tool calls; cheap models should fail some of the stated edge cases. Hidden tests check only stated rules, many edge cases, table-driven.
Done when: `go test ./eval/tasks/...` (solved passes, repo fails) and `make check` pass.

Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one `test(eval): ... (T212)` line.
