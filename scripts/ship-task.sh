#!/usr/bin/env bash
# Ship an approved task in one step: commit the worktree with the given message
# (plus the attribution line), rebase on origin/main, push, wait for green CI
# (again if main moved meanwhile), then close the task into main.
# Run from the main checkout. Usage: scripts/ship-task.sh <worktree> <message-file>
# Idempotent: after a failure, fix the cause and run it again.
set -euo pipefail

[ $# -eq 2 ] || { echo "usage: $0 <worktree> <message-file>" >&2; exit 2; }
wt=$(cd "$1" && pwd)
msg=$2
trailer='Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>'

[ "$(git rev-parse --abbrev-ref HEAD)" = main ] || { echo "run from the main checkout" >&2; exit 1; }
branch=$(git -C "$wt" rev-parse --abbrev-ref HEAD)
case $branch in main | HEAD) echo "worktree is not on a task branch: $branch" >&2; exit 1 ;; esac

# ci waits for the CI run of the worktree's HEAD and fails unless it is green.
ci() {
	local sha id=""
	sha=$(git -C "$wt" rev-parse HEAD)
	for _ in $(seq 60); do
		id=$(gh run list --branch "$branch" --commit "$sha" --limit 1 --json databaseId -q '.[0].databaseId')
		[ -n "$id" ] && break
		sleep 5
	done
	[ -n "$id" ] || { echo "no CI run for $sha after 5 minutes" >&2; exit 1; }
	gh run watch "$id" --exit-status >/dev/null || { echo "CI red on ${sha:0:7}: gh run view $id --log-failed" >&2; exit 1; }
	echo "CI green on ${sha:0:7}"
}

if [ -n "$(git -C "$wt" status --porcelain)" ]; then
	[ -s "$msg" ] || { echo "message file $msg is missing or empty" >&2; exit 1; }
	git -C "$wt" add -A
	{
		cat "$msg"
		grep -qF "$trailer" "$msg" || printf '\n%s\n' "$trailer"
	} | git -C "$wt" commit -q -F -
	git -C "$wt" log --oneline -1
fi

# Rebase first, so CI runs once on the base that will be merged.
rebase() {
	git fetch -q origin
	git merge-base --is-ancestor origin/main "$branch" && return 0
	git -C "$wt" rebase -q origin/main || { echo "rebase conflict in $wt: resolve, then rerun" >&2; exit 1; }
}
rebase
# The pre-push hook runs make check. --force-with-lease: a rerun after a rebase.
git -C "$wt" push -q --force-with-lease -u origin "$branch"
ci

git fetch -q origin
if ! git merge-base --is-ancestor origin/main "$branch"; then # main moved during CI
	rebase
	git -C "$wt" push -q --force-with-lease origin "$branch"
	ci
fi

scripts/close-task.sh "$branch" "$wt"
