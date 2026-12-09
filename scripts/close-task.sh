#!/usr/bin/env bash
# Close a task: merge its branch into main (ff-only) and clean up.
# Run from the main checkout. Usage: scripts/close-task.sh <branch> <worktree>
#
# A failed close is classified. Main moved, a push rejected or a network error,
# and CI red or never started are retried automatically, up to three attempts
# 10s/30s/60s apart; after three failures the terminal is asked for three more.
# Main that moves while CI is running is caught by the fast-forward: the branch
# is rebased on the new main, pushed and checked again, twice at most.
# A rebase conflict, a red make check after a rebase and CI still red after one
# automatic rerun are real failures: the script stops at once, non-zero.
set -euo pipefail

# Never let a git child wait for credentials on the terminal.
export GIT_TERMINAL_PROMPT=0

# usage prints the command line of the script to stdout.
usage() {
	cat <<'EOF'
usage: close-task.sh <branch> <worktree>

Merge the branch of a finished task into main (fast-forward only), push main,
delete the branch and remove the worktree. Run from the main checkout, on main.
A failed close is classified and retried; a rebase conflict, a red make check
after a rebase and CI still red after one automatic rerun stop at once.
EOF
}

# die <status> <problem> prints the prefixed problem to stderr and exits.
die() {
	local code=$1
	shift
	echo "close-task: $*" >&2
	exit "$code"
}

# -h or --help anywhere on the command line prints the usage and exits 0, the
# way gh, rg and fd do.
for arg in "$@"; do
	case $arg in
	-h | --help)
		usage
		exit 0
		;;
	esac
done

[ $# -eq 2 ] || die 2 "usage: close-task.sh <branch> <worktree>"
branch=$1
worktree=$2

[ "$(git rev-parse --abbrev-ref HEAD)" = main ] || die 1 "run from the main checkout (on main)"
[ -z "$(git status --porcelain)" ] || die 1 "main has local changes: commit or stash them first"
root=$(git rev-parse --show-toplevel)
# The hooks of the worktree's rebase and push come from the main checkout, never
# from the worktree's own .githooks, which a run could have edited (D-044).
hooks=(-c "core.hooksPath=$root/.githooks")

# A worktree in the middle of a rebase or a merge is never touched: the human
# has to finish or abort it first.
if [ -d "$worktree" ]; then
	gitdir=$(git -C "$worktree" rev-parse --absolute-git-dir 2>/dev/null || true)
	if [ -n "$gitdir" ] && { [ -d "$gitdir/rebase-merge" ] ||
		[ -d "$gitdir/rebase-apply" ] || [ -e "$gitdir/MERGE_HEAD" ]; }; then
		die 1 "a rebase or merge is in progress in $worktree: finish or abort it first"
	fi
fi

LIB_PREFIX=close-task:
# shellcheck source=scripts/lib.sh
. "$(dirname "$0")/lib.sh"

# warn_task_metrics (T197): run-task.sh records the Torno-* trailers of a task's
# runs in the private git dir of its worktree and appends them to the task
# commit. A commit made by hand may lack them, and close-task.sh never rewrites
# history: one line names the block to add before the branch is merged.
warn_task_metrics() {
	local gitdir file msg
	[ -d "$worktree" ] || return 0
	gitdir=$(git -C "$worktree" rev-parse --absolute-git-dir 2>/dev/null || true)
	[ -n "$gitdir" ] || return 0
	file=$gitdir/torno-trailers
	[ -f "$file" ] || return 0
	msg=$(git -C "$worktree" log -1 --format=%B 2>/dev/null || true)
	case $msg in
	*Torno-Model:*) return 0 ;;
	esac
	phase "HEAD of $branch has no Torno-Model trailer: add $file to the task commit (scripts/task-trailers.sh $worktree), not done here"
}
warn_task_metrics

# sha is the commit being merged; pushed_sha the branch commit CI can see on
# the remote, so a rebase or a failed push is pushed again on the next attempt;
# reason names the last retryable failure; pre_rebase_sha is where the branch
# stood before a rebase; merged_base is main right before the fast-forward, so
# the merged commit can be diffed against the main it lands on.
sha=
reason=
pre_rebase_sha=
merged_base=
git fetch -q origin </dev/null || true
pushed_sha=$(git rev-parse "origin/$branch" 2>/dev/null || true)

# rebase_branch rebases the worktree branch on origin/main. A conflict is never
# retried: the rebase is always aborted before the script exits, the branch
# stays where it was, the conflicting files are printed and the script stops.
rebase_branch() {
	local conflicts
	if [ -n "$(git -C "$worktree" status --porcelain)" ]; then
		fail_line "$worktree has local changes: commit or discard them first"
		exit 1
	fi
	pre_rebase_sha=$(git -C "$worktree" rev-parse HEAD)
	if git -C "$worktree" "${hooks[@]}" rebase -q origin/main; then
		return 0
	fi
	conflicts=$(git -C "$worktree" diff --name-only --diff-filter=U 2>/dev/null || true)
	git -C "$worktree" rebase --abort >/dev/null 2>&1 ||
		fail_line "could not abort the rebase in $worktree: check it by hand"
	fail_line "rebase conflict on $branch against origin/main, rebase aborted"
	printf '%s\n' "${conflicts:-(no conflicted files: see git status in $worktree)}" >&2
	exit 1
}

# check_after_rebase runs make check in the worktree on the rebased branch,
# inside the torno sandbox (D-044). A binary that is not on PATH is a hard
# error: the check never falls back to the host. A red check is never retried:
# the branch goes back to its pre-rebase commit and the script stops.
check_after_rebase() {
	local log bin=${TORNO_BIN:-torno-stable}
	if ! command -v "$bin" >/dev/null 2>&1; then
		fail_line "$bin not on PATH: cannot run make check in the sandbox"
		exit 1
	fi
	log=$(mktemp)
	if (cd "$worktree" && "$bin" sandbox -- "${fresh_gocache[@]}" make check</dev/null) >"$log" 2>&1; then
		rm -f -- "$log"
		ok_line "make check green after the rebase"
		return 0
	fi
	fail_line "make check red after the rebase: $branch back on ${pre_rebase_sha:0:7}"
	tail -n 20 "$log" >&2
	rm -f -- "$log"
	git -C "$worktree" reset --hard "$pre_rebase_sha" >/dev/null ||
		fail_line "could not reset $branch to $pre_rebase_sha: check it by hand"
	exit 1
}

# push_branch puts the branch head on the remote, so CI runs on exactly the
# commit that will be merged. --force-with-lease, because a rebase rewrote it;
# the pre-push hook runs make check.
push_branch() {
	if git -C "$worktree" "${hooks[@]}" push -q --force-with-lease -u origin "$branch" </dev/null; then
		return 0
	fi
	reason="push of $branch rejected or network error"
	return 1
}

# ci_green waits for CI on sha to be green. A red run is rerun once with
# --failed; red again is a real failure and stops the script. Returns 1 with
# reason set when no run started or the run ended for another reason, so the
# attempt is retried.
ci_green() {
	local sha=$1 id conclusion
	id=$(wait_ci "$branch" "$sha") || id=
	if [ -z "$id" ]; then
		reason="CI did not start on ${sha:0:7}"
		return 1
	fi
	if gh run watch --exit-status "$id" </dev/null; then
		return 0
	fi
	conclusion=$(gh run view "$id" --json conclusion -q '.conclusion // ""' 2>/dev/null </dev/null || true)
	if [ "$conclusion" != failure ] && [ "$conclusion" != timed_out ]; then
		reason="CI run $id is not green (${conclusion:-no conclusion})"
		return 1
	fi
	fail_line "CI red on ${sha:0:7} (run $id): rerunning the failed jobs once"
	gh run rerun --failed "$id" >/dev/null 2>&1 </dev/null || gh run rerun "$id" >/dev/null </dev/null ||
		{ fail_line "cannot rerun CI run $id"; exit 1; }
	# Give the rerun a moment, so the watch below follows the new attempt.
	sleep 10
	if ! gh run watch --exit-status "$id" </dev/null; then
		fail_line "CI red again on ${sha:0:7}: gh run view $id --log-failed"
		exit 1
	fi
}

# close_once runs one attempt: fetch, rebase when main moved, get green CI on
# exactly the commit being merged, merge main fast-forward, push it and clean
# up. Returns 0 when the task is closed; on a retryable failure it sets reason
# and returns 1. The fatal failures (rebase conflict, red make check after a
# rebase, CI red after its rerun) print and exit 1 without returning.
close_once() {
	git fetch -q origin </dev/null || {
		reason='git fetch failed'
		return 1
	}

	# Main moved: rebase, check the new commit, push it and let CI cover it.
	if ! git merge-base --is-ancestor origin/main "$branch"; then
		phase "main moved: rebasing $branch onto origin/main"
		rebase_branch
		check_after_rebase
	fi

	# A rebased branch is a new commit: push it, so CI runs on what is merged.
	sha=$(git rev-parse "$branch")
	if [ "$sha" != "$pushed_sha" ]; then
		push_branch || return 1
		pushed_sha=$sha
	fi
	ci_green "$sha" || return 1

	# Main moved while CI was running: the branch no longer sits on top of it
	# and the fast-forward is refused. Rebase the branch on the new main, push
	# it, get CI green on the new head and try the fast-forward again. Twice at
	# most: a third failure is not a race any more.
	merged_base=$(git rev-parse HEAD)
	local rebases=0
	while ! git merge --ff-only "$branch" >/dev/null; do
		if [ "$rebases" -ge 2 ]; then
			fail_line "cannot fast-forward main to $branch after 2 rebases: main moved again, check the main checkout"
			exit 1
		fi
		rebases=$((rebases + 1))
		phase "main moved during the CI wait: rebasing $branch onto origin/main ($rebases/2)"
		if ! git fetch -q origin </dev/null; then
			reason='git fetch failed'
			return 1
		fi
		# origin/main is already in the branch: main moved in this checkout,
		# not on the remote. There is nothing to rebase, so the next turn of
		# the loop is left to the retry limit.
		if git merge-base --is-ancestor origin/main "$branch"; then
			continue
		fi
		rebase_branch
		check_after_rebase
		sha=$(git rev-parse "$branch")
		if [ "$sha" != "$pushed_sha" ]; then
			push_branch || return 1
			pushed_sha=$sha
		fi
		ci_green "$sha" || return 1
	done

	# Push main: a rejection means main moved under us again, a network error is
	# worth one more try. Both put local main back on origin/main, so the next
	# attempt starts from a clean fast-forward.
	if ! git push origin main </dev/null; then
		reason='push of main rejected or network error'
		git fetch -q origin </dev/null || true
		# Put local main back where origin/main is, so the next attempt starts
		# from a clean fast-forward. Only on a clean tree, and preferring a
		# fast-forward over a --hard reset.
		if [ -n "$(git status --porcelain)" ]; then
			fail_line 'main has local changes after the failed push: not touching it'
			exit 1
		fi
		if ! git merge --ff-only origin/main >/dev/null 2>&1; then
			git reset --hard origin/main >/dev/null || {
				fail_line 'cannot reset main to origin/main'
				exit 1
			}
		fi
		return 1
	fi
	if [ "$(git rev-parse origin/main)" != "$sha" ]; then
		reason="origin/main is not $branch after the push"
		return 1
	fi

	# Main is updated: only cleanup is left, and that is not worth a retry.
	if ! git push origin --delete "$branch" </dev/null; then
		fail_line "main is at ${sha:0:7}, but origin/$branch could not be deleted: delete it by hand"
		exit 1
	fi
	if ! git worktree remove "$worktree"; then
		fail_line "main is at ${sha:0:7}, but $worktree could not be removed: remove it by hand"
		exit 1
	fi
	git branch -d "$branch"
}

# rebuild_stable rebuilds the installed torno binary when the commit that was just
# merged touched cmd/ or internal/, so the stable binary keeps up with main. The
# eval harness and the watcher next to it are rebuilt too, so they do not run
# older binaries against a newer torno. TORNO_BIN names the binary (default
# torno-stable) and `command -v` resolves it to the file to overwrite; with the
# usual ~/.local/bin/torno-stable that is ~/.local/bin/torno-eval and
# ~/.local/bin/torno-watch. A binary that is not on PATH and a failed build are
# reported on one line and never fail the close: the task is already merged.
rebuild_stable() {
	local name=${TORNO_BIN:-torno-stable} files bin eval_bin watch_bin
	files=$(git diff --name-only "$merged_base" "$sha" 2>/dev/null || true)
	case $files in
	cmd/* | internal/* | *$'\n'cmd/* | *$'\n'internal/*) ;;
	*) return 0 ;;
	esac
	bin=$(command -v "$name" 2>/dev/null || true)
	if [ -z "$bin" ]; then
		fail_line "rebuild: $name is not on PATH, skipped"
		return 0
	fi
	if ! (cd "$root" && go build -o "$bin" ./cmd/torno); then
		fail_line "rebuild of $bin failed, not fatal"
		return 0
	fi
	ok_line "rebuilt $bin from main"
	eval_bin=$(dirname "$bin")/torno-eval
	if ! (cd "$root" && go build -o "$eval_bin" ./cmd/torno-eval); then
		fail_line "rebuild of $eval_bin failed, not fatal"
		return 0
	fi
	ok_line "rebuilt $eval_bin from main"
	watch_bin=$(dirname "$bin")/torno-watch
	if ! (cd "$root" && go build -o "$watch_bin" ./cmd/torno-watch); then
		fail_line "rebuild of $watch_bin failed, not fatal"
		return 0
	fi
	ok_line "rebuilt $watch_bin from main"
}

# --- retry loop -----------------------------------------------------------
# Three automatic attempts, 10s after the first failure, 30s after the second,
# then a question; 60s from the next attempt on.
backoffs=(10 30 60)
n=0
spent=0
while :; do
	n=$((n + 1))
	spent=$((spent + 1))
	if close_once; then
		ok_line "attempt $n: closed $branch at ${sha:0:7}"
		rebuild_stable
		exit 0
	fi
	idx=$((n - 1))
	[ "$idx" -lt "${#backoffs[@]}" ] || idx=$((${#backoffs[@]} - 1))
	pause=${backoffs[$idx]}
	if [ "$spent" -ge 3 ]; then
		fail_line "attempt $n: $reason; 3 attempts spent"
		ask "Keep retrying? [y/N]"
		case $answer in
		y | Y) spent=0 ;;
		*)
			fail_line "stopped after $n attempts: $reason"
			exit 1
			;;
		esac
		phase "retrying in ${pause}s"
	else
		fail_line "attempt $n: $reason; retrying in ${pause}s"
	fi
	sleep "$pause"
done
