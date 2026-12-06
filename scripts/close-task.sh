#!/usr/bin/env bash
# Close a task: merge its branch into main (ff-only) and clean up.
# Run from the main checkout. Usage: scripts/close-task.sh <branch> <worktree>
#
# A failed close is classified. Main moved, a push rejected or a network error,
# and CI red or never started are retried automatically, up to three attempts
# 10s/30s/60s apart; after three failures the terminal is asked for three more.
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

# A worktree in the middle of a rebase or a merge is never touched: the human
# has to finish or abort it first.
if [ -d "$worktree" ]; then
	gitdir=$(git -C "$worktree" rev-parse --absolute-git-dir 2>/dev/null || true)
	if [ -n "$gitdir" ] && { [ -d "$gitdir/rebase-merge" ] ||
		[ -d "$gitdir/rebase-apply" ] || [ -e "$gitdir/MERGE_HEAD" ]; }; then
		die 1 "a rebase or merge is in progress in $worktree: finish or abort it first"
	fi
fi

# Colors only on a terminal and when NO_COLOR is unset.
color=0
if [ -z "${NO_COLOR+x}" ] && [ -t 2 ]; then
	color=1
fi

# color_line <sgr> <text> prints text to stderr in the given color, or plain
# when colors are off.
color_line() {
	if [ "$color" -eq 1 ]; then
		printf '\033[%sm%s\033[0m\n' "$1" "$2" >&2
	else
		printf '%s\n' "$2" >&2
	fi
}

# phase prints a phase line of the close.
phase() { color_line '1;36' "close-task: $*"; }

# ok_line prints a step that succeeded.
ok_line() { color_line '1;32' "close-task: $*"; }

# fail_line prints a step that failed.
fail_line() { color_line '1;31' "close-task: $*"; }

# ask prints a question in bold yellow, after a blank line and a separator, and
# reads the answer into answer. Answers come from the terminal, falling back to
# stdin when there is no /dev/tty (same helper as run-task.sh).
ask() {
	printf '\n%s\n' "$rule" >&2
	if [ "$color" -eq 1 ]; then
		printf '\033[1;33m%s\033[0m ' "$1" >&2
	else
		printf '%s ' "$1" >&2
	fi
	if { exec 3</dev/tty; } 2>/dev/null; then
		read -r answer <&3 || answer=
		exec 3<&-
	else
		read -r answer || answer=
	fi
}

rule=$(printf -- '-%.0s' {1..60})

# sha is the commit being merged; pushed_sha the branch commit CI can see on
# the remote, so a rebase or a failed push is pushed again on the next attempt;
# reason names the last retryable failure; pre_rebase_sha is where the branch
# stood before a rebase.
sha=
reason=
pre_rebase_sha=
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
	if git -C "$worktree" rebase -q origin/main; then
		return 0
	fi
	conflicts=$(git -C "$worktree" diff --name-only --diff-filter=U 2>/dev/null || true)
	git -C "$worktree" rebase --abort >/dev/null 2>&1 ||
		fail_line "could not abort the rebase in $worktree: check it by hand"
	fail_line "rebase conflict on $branch against origin/main, rebase aborted"
	printf '%s\n' "${conflicts:-(no conflicted files: see git status in $worktree)}" >&2
	exit 1
}

# check_after_rebase runs make check in the worktree on the rebased branch. A
# red check is never retried: the branch goes back to its pre-rebase commit and
# the script stops.
check_after_rebase() {
	local log
	log=$(mktemp)
	if (cd "$worktree" && make check </dev/null) >"$log" 2>&1; then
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
	if git -C "$worktree" push -q --force-with-lease -u origin "$branch" </dev/null; then
		return 0
	fi
	reason="push of $branch rejected or network error"
	return 1
}

# ci_id waits up to five minutes for a CI run on sha and prints its database id,
# or nothing when no run starts.
ci_id() {
	local sha=$1 id=''
	for _ in $(seq 60); do
		id=$(gh run list --branch "$branch" --commit "$sha" --limit 1 \
			--json databaseId -q '.[0].databaseId // ""' </dev/null)
		[ -n "$id" ] && break
		sleep 5
	done
	printf '%s\n' "$id"
}

# ci_green waits for CI on sha to be green. A red run is rerun once with
# --failed; red again is a real failure and stops the script. Returns 1 with
# reason set when no run started or the run ended for another reason, so the
# attempt is retried.
ci_green() {
	local sha=$1 id conclusion
	id=$(ci_id "$sha")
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

	# Push main: a rejection means main moved under us, a network error is
	# worth one more try. Both put local main back on origin/main, so the next
	# attempt starts from a clean fast-forward.
	if ! git merge --ff-only "$branch" >/dev/null; then
		fail_line "cannot fast-forward main to $branch: main is not on $branch, check the main checkout"
		exit 1
	fi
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
