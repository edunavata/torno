# Closing v0.5.0: state and what is left (2026-12-09)

Written when the session ran out of budget, so nothing is lost. Decisions are in docs/decisions.md (D-087 to D-096); the security fixes of the 2026-12-09 reviews are T275 to T285a.

## In main
- T275 to T284 and T285a: protected paths (one list, root removal, no symlink follow), seams fail closed, gate in the sandbox (-z paths, fresh GOCACHE), eval verify.sh in the sandbox, $HOME refused as a root, project config from the repo root, env allowlist, symlink-safe grep.
- Eval: compare prints the detectable effect; ambiguous and semver-range verifiers fixed; failures become candidates (eval/candidates.local.md).
- Hypotheses H1, H2, H3: none adopted (D-087 to D-089). torno is frozen after v0.5.0 (D-092).

## Running when this was written (check their branches)
- T285 (Sonnet, branch t285-sandbox-deny-depth): protected names at any depth reverted after each bash call; deny rules bind bash (Read deny hidden, Edit deny read-only plus revert of new matches); the gate also fails on deny-rule paths. Must reuse the os.Root `walk` of T285a (host cleanup never follows symlinks). Tests required: cat .env under Read(.env); sed -i under Edit deny; generated/new.go under Edit(generated/**); revert through a symlinked parent stays inside the root.
- T287 (torno, branch t287-write-scope-history): study of how often tasks wrote outside their spec's paths: (docs/ideas/write-scope-history.md).

## Left, in order
1. Merge T285 after review (security review by the lead, not torno).
2. T286 (Sonnet): optional `--write-scope <paths>` (Edu, approved for v0.5.0). Without it nothing changes. With it the worktree is read-only except the scope, and the file tools obey the same scope. Error to the model: "outside the write scope: <path>; allowed: <list>", so it can end with `blocked:`. run-task.sh fills it from paths: only after T287 says the legitimate exits are few; otherwise widen the spec template first. Decision to record: "torno enforces the scope; the gate re-checks it as redundancy".
3. Lead (protected path): .githooks/pre-push uses `env GOCACHE=/tmp/torno-gate-go-build` inside the sandbox and refuses, instead of running make check on the host, when torno-stable is missing.
4. Wave 4, parser simplification (I in Edu's plan): bash in ask mode runs in the read-only sandbox, commands with explicit --allow in the writable one; drop the read-only list and the bash path/symlink logic, keep the subcommand split for deny/ask. Needs a paid eval in ask mode (estimate first, Edu's OK). Recommended: after v0.5.0.
5. J: README "How it was built" (bridge experiment, commits and days, total and per task cost from the trailers, share of tasks that passed the gate first try, which areas had strong review, "versions mark plan milestones").
6. K: decisions for T283, T284, T285a, T285, T286 (texts in the implementers' reports; T285a: "host cleanup never follows symlinks inside the worktree").
7. L: an independent final review by a model that did not write the changes, on the seams, including "every host operation on the worktree after a model call".
8. Latent findings of the seams audit not yet handled: gate/CI definitions unprotected (Makefile, scripts/, go.mod, .gitattributes, .devcontainer, .idea, .cursor, GEMINI.md); shared go cache in interactive torno and pre-push; gitdir: target trusted; read confidentiality only for $HOME; no seccomp off amd64/arm64; raw model text to terminal and clipboard (OSC 52); project config can add a model alias.
9. Housekeeping: delete branch t270-h3-finish (H3 not adopted) and its worktree; the drkonqi crash reporters are gone since T277.

## Scoreboard of this stretch (torno, model coder)
- Code and studies: T270, T271, T272, T273, T274, T276, T277, T279, T281, T282 right first try; T274 had a design defect found later (fixed by T282).
- Docs: T281 decisions right first try; its architecture diagram needed one fix (the sandbox is not after the permission layer).
- Commit messages: written by the lead (D-009).
- Security work by Sonnet: T275 (had the symlink bug found by Edu, fixed in T285a), T278, T280, T283 (one fix round: nested sandbox), T284, T285a.
