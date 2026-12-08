paths: eval/tasks/json-merge-patch/** eval/tasks/scenarios.go
T214 eval: new discriminating scenario `json-merge-patch` (R4 in docs/ideas/eval-strategy.md: grow the pool of scenarios that separate cheap models; read section 4 and eval/tasks/retry-backoff as the reference of the target difficulty).

Create eval/tasks/json-merge-patch/ with the layout of the other scenarios: repo/ (a small Go module, stdlib only, that builds, with a realistic starting point spread over at least two files), prompt.md (precise rules with examples, every requirement stated, ending with "Keep the module building with `go build ./...` and add no dependencies."), verify.sh (hidden tests written into the module then `go test`), solved/ (reference solution). Add "json-merge-patch" to Names in eval/tasks/scenarios.go in alphabetical order.

The scenario: repo/ has a package patch with a function that shallow-merges two JSON objects. Task: implement RFC 7386 JSON Merge Patch (Apply(doc, patch []byte) ([]byte, error)): null deletes, nested objects merge recursively, non-object patch replaces the whole target, arrays are replaced not merged, and the output keeps the key order of the original document with new keys appended in patch order (use json.Decoder tokens, not map ordering). Also Diff(a, b []byte) ([]byte, error) producing a minimal merge patch such that Apply(a, Diff(a, b)) equals b.

Difficulty target: a strong model needs 20 to 40 tool calls; cheap models should fail some of the stated edge cases. Hidden tests check only stated rules, many edge cases, table-driven.
Done when: `go test ./eval/tasks/...` (solved passes, repo fails) and `make check` pass.

Follow AGENTS.md. Do not edit TASKS.md or docs/decisions.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one `test(eval): ... (T214)` line.
