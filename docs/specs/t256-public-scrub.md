paths: docs/** .gitignore opencode.json eval/mutate/testdata/gotest/panic.json eval/mutate/*_test.go
read_paths: <scratch>
T256 docs: scrub before the repo goes public (docs/plan-public.md, Edu OK 2026-12-08).
1. Add the audit as docs/plan-public.md: copy <scratch>/plan-public.md verbatim.
2. Replace personal absolute paths at HEAD: every <path> in tracked files under docs/ (specs and ideas) becomes a neutral form (~/code/agente -> the repo root, e.g. "<repo>/", and torno-tNN worktrees -> ../torno-tNN; <specs dir> for the old specs directory). Do not change any meaning. In eval/mutate/testdata/gotest/panic.json replace the home prefix with /root/go/pkg/mod, and make sure the eval/mutate tests still pass (fix expected values in the test only if they encode the prefix).
3. Fix links to the deleted docs/ideas/t91-session-facts.md: point them to docs/ideas/t91-digest.md if that covers it, else drop the link and keep the text.
4. .gitignore: add .claude/worktrees/, .torno/ and torno-results/.
5. Delete opencode.json.
Do not edit TASKS.md, docs/decisions.md or AGENTS.md.
Done when docs/ideas/logstats/an.py:6:    s=re.sub(r'<path>/\S+','<path>',s); s=re.sub(r'\d+','N',s); return s[:110]
docs/ideas/t91-digest.md:12:normalised (`<path>/code/torno-*` -> `<wt>`, `/tmp/torno-eval-*` -> `<tmp>`,
docs/ideas/turns-after-green.md:211:  - T18 bash: grep -rn "func Flock" -A 12 <path>/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.27.0.linux-amd64/sr
docs/specs/t193-specs-in-repo.md:2:read_paths: <specs dir> <scratch>
docs/specs/t193-specs-in-repo.md:5:2. Import the old specs: copy every file of <specs dir>/ to docs/specs/legacy/ unchanged, and every <scratch>/t1*.md whose name matches t<digits>.md or t<digits>-fix<digit>.md to docs/specs/ unchanged with the same name.
docs/specs/t193.md:2:read_paths: <specs dir> <scratch>
docs/specs/t193.md:5:2. Import the old specs: copy every file of <specs dir>/ to docs/specs/legacy/ unchanged, and every <scratch>/t1*.md whose name matches t<digits>.md or t<digits>-fix<digit>.md to docs/specs/ unchanged with the same name.
eval/mutate/testdata/gotest/panic.json:9:{"Time":"2026-12-08T19:51:00.781087156+01:00","Action":"output","Package":"example.com/probe","Test":"TestPanic","Output":"\t<path>/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.27.4.linux-amd64/src/testing/testing.go:2125 +0x232\n"}
eval/mutate/testdata/gotest/panic.json:11:{"Time":"2026-12-08T19:51:00.781091116+01:00","Action":"output","Package":"example.com/probe","Test":"TestPanic","Output":"\t<path>/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.27.4.linux-amd64/src/testing/testing.go:2128 +0x329\n"}
eval/mutate/testdata/gotest/panic.json:13:{"Time":"2026-12-08T19:51:00.781093196+01:00","Action":"output","Package":"example.com/probe","Test":"TestPanic","Output":"\t<path>/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.27.4.linux-amd64/src/runtime/panic.go:859 +0x125\n"}
eval/mutate/testdata/gotest/panic.json:23:{"Time":"2026-12-08T19:51:00.781103336+01:00","Action":"output","Package":"example.com/probe","Test":"TestPanic","Output":"\t<path>/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.27.4.linux-amd64/src/testing/testing.go:2195 +0xea\n"}
eval/mutate/testdata/gotest/panic.json:25:{"Time":"2026-12-08T19:51:00.781106026+01:00","Action":"output","Package":"example.com/probe","Test":"TestPanic","Output":"\t<path>/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.27.4.linux-amd64/src/testing/testing.go:2260 +0x4d4\n"} returns nothing outside docs/plan-public.md (which documents them) and go vet ./...
go build ./...
GOOS=darwin go build ./...
go test -race ./...
ok  	github.com/edunavata/torno/cmd/torno	3.485s
ok  	github.com/edunavata/torno/cmd/torno-eval	4.089s
ok  	github.com/edunavata/torno/cmd/torno-watch	1.008s
ok  	github.com/edunavata/torno/eval/mutate	1.182s
ok  	github.com/edunavata/torno/eval/tasks	16.843s
ok  	github.com/edunavata/torno/internal/agent	1.572s
ok  	github.com/edunavata/torno/internal/cli	1.009s
ok  	github.com/edunavata/torno/internal/compact	(cached)
ok  	github.com/edunavata/torno/internal/config	1.293s
ok  	github.com/edunavata/torno/internal/eval	12.612s
ok  	github.com/edunavata/torno/internal/id	(cached)
ok  	github.com/edunavata/torno/internal/instructions	1.012s
ok  	github.com/edunavata/torno/internal/llm	(cached)
ok  	github.com/edunavata/torno/internal/llm/backoff	(cached)
ok  	github.com/edunavata/torno/internal/llm/catalog	(cached)
ok  	github.com/edunavata/torno/internal/llm/openai	1.345s
ok  	github.com/edunavata/torno/internal/netproxy	2.326s
ok  	github.com/edunavata/torno/internal/permission	1.146s
ok  	github.com/edunavata/torno/internal/scratch	(cached)
ok  	github.com/edunavata/torno/internal/session	1.036s
ok  	github.com/edunavata/torno/internal/shell	11.065s
ok  	github.com/edunavata/torno/internal/tool	(cached)
ok  	github.com/edunavata/torno/internal/tool/builtin	2.522s
ok  	github.com/edunavata/torno/internal/ui/headless	1.043s
ok  	github.com/edunavata/torno/internal/watch	1.059s
ok  	github.com/edunavata/torno/scripts	5.522s passes.
Follow AGENTS.md. When `make check` passes and the items are covered, write the summary and stop. Finish with one line `commit: docs: ... (T256)`.

## Fix rounds

Fix round 1 for T256 in this worktree. `git grep -n "<home>" -- ':!docs/plan-public.md'` still lists 13 lines. Fix every one; touch only those files:
- docs/specs/t193-specs-in-repo.md, docs/specs/t193.md, docs/specs/t256-public-scrub.md: in read_paths lines and the text, <home>/code/specs -> <specs dir>, /tmp/claude-1000/... -> <scratch>, any other <home>/... -> <path>.
- docs/ideas/logstats/an.py line 6: the regex must match any home: r'/home/[^/\s]+/\S+'.
- docs/ideas/t91-digest.md line 12: write /home/<user>/code/torno-* instead.
- docs/ideas/turns-after-green.md line 211: <home>/go/pkg/mod -> $GOMODCACHE.
- eval/mutate/testdata/gotest/panic.json: replace <home>/ with /root/ on every line (lines 9, 11, 13, 23, 25 and any other); then run `go test ./eval/mutate/` and fix the expected values in eval/mutate tests only if they contain that prefix.
Then check `git grep -n "<home>" -- ':!docs/plan-public.md'` prints nothing and `make check` passes. Summarize in one bullet and stop. End with: commit: docs: scrub personal paths and internal files before going public (T256)
