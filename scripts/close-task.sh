#!/usr/bin/env bash
# Close a task: merge its branch into main (ff-only) and clean up.
# Run from the main checkout. Usage: scripts/close-task.sh <branch> <worktree>
set -euo pipefail

[ $# -eq 2 ] || { echo "usage: $0 <branch> <worktree>" >&2; exit 2; }
branch=$1
worktree=$2

[ "$(git rev-parse --abbrev-ref HEAD)" = main ] || { echo "run from the main checkout" >&2; exit 1; }
[ -z "$(git status --porcelain)" ] || { echo "main has local changes: stop and ask" >&2; exit 1; }

git fetch -q origin
sha=$(git rev-parse "$branch")

# CI must be green on exactly the commit being merged.
run=$(gh run list --branch "$branch" --limit 1 --json conclusion,headSha -q '.[0] | "\(.conclusion) \(.headSha)"')
[ "$run" = "success $sha" ] || { echo "CI not green on $sha (latest run: ${run:-none})" >&2; exit 1; }

git merge-base --is-ancestor origin/main "$branch" || { echo "rebase needed: origin/main advanced" >&2; exit 1; }

git merge --ff-only "$branch"
git push origin main
[ "$(git rev-parse origin/main)" = "$sha" ] || { echo "origin/main != $branch after push" >&2; exit 1; }

git push origin --delete "$branch"
git worktree remove "$worktree"
git branch -d "$branch"
echo "closed $branch at ${sha:0:7}"
