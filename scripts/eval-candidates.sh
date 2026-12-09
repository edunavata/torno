#!/usr/bin/env bash
# Eval candidates (T274): one Markdown row per run-task run that showed a failure
# signal, so real failures can later become eval scenarios. Usage:
#   scripts/eval-candidates.sh --task N --slug SLUG [--turns T --max-turns M]
#       [--exit C] [--check pass|fail] [--gate pass|fail] [--escalated]
#       [--fix-round] [--cost D] [--parent SHA] [--repo DIR] [--file PATH]
#   scripts/eval-candidates.sh --manual N SLUG REASON
#
# scripts/run-task.sh calls the first form from an EXIT trap, at the end of every
# run, pass or fail, with the values it already has. The manual form records one
# task that had to fix what an earlier one broke, when it is noticed later.
#
# The rows land in eval/candidates.local.md, a git-ignored file next to the rules
# (eval/candidates.md), so a run never leaves a change in the main checkout and
# close-task.sh is never blocked by a row (T282). A missing local file is created
# with the table header.
#
# The script never fails its caller: an unwritable candidates file, a repo
# without cost data and every other problem print one warning line and exit 0, so
# the trap of run-task.sh cannot turn them into the failure of a run.
set -euo pipefail

LIB_PREFIX=eval-candidates:
# shellcheck source=scripts/lib.sh
. "$(dirname "$0")/lib.sh"

# candidates_header is what a new local candidates file starts with: a title and
# the table header the rows append below. The rules and the promoted rows stay in
# eval/candidates.md.
candidates_header='# Eval candidates (local)

Rows appended by scripts/eval-candidates.sh (T274), one per run that showed a
failure signal. This file is git-ignored: the main checkout stays clean. A row
promoted during the weekly review is recorded by hand in eval/candidates.md.

| date | task | signals | cost | parent | status |
| --- | --- | --- | --- | --- | --- |'

# usage prints the command line of the script to stdout.
usage() {
	cat <<'EOF'
usage: scripts/eval-candidates.sh --task N --slug SLUG [flags]
       scripts/eval-candidates.sh --manual N SLUG REASON

--task N             task id of the run, e.g. 55 or 94b
--slug SLUG          branch slug of the run
--turns T            largest num_turns of the runs of the task (a run that ends
                     on the limit reports num_turns == the limit)
--max-turns M        the run's --max-turns: T >= M is "out of turns"
--exit C             exit status of the last torno run; anything but 0 is a
                     signal, no signal when it is left out
--check pass|fail    make check result
--gate pass|fail     gate result
--escalated          the --escalate-model session ran
--fix-round          the fresh session after max turns ran
--cost D             total cost of the task's runs, in dollars
--parent SHA         the commit the run started from, written to the row
--repo DIR           repository of the cost data (default: the repo of the
                     current directory); the candidates file defaults to
                     DIR/eval/candidates.local.md
--file PATH          the candidates file (default DIR/eval/candidates.local.md),
                     created with the table header when it is missing
--manual N SLUG REASON
                     append one row for a task that had to fix what an earlier
                     one broke, with the signal "manual: REASON"

The rows go to eval/candidates.local.md, a git-ignored file, so the main
checkout stays clean; eval/candidates.md keeps the rules and the rows promoted
during the weekly review. One row is appended when at least one signal fires: out
of turns, torno exit C, make check failed, gate failed, escalated, fix round,
cost above 3x the median of the last 20 Torno-Cost values of the repo (skipped
when there is no such data), or a manual reason. A bad command line prints one
"eval-candidates: <problem>" line and "run 'scripts/eval-candidates.sh -h' for
usage" to stderr, and exits 64.
EOF
}

# die <problem> prints the problem and the usage hint to stderr and exits 64
# (EX_USAGE, the code torno itself returns for a bad command line).
die() {
	echo "eval-candidates: $1" >&2
	echo "run 'scripts/eval-candidates.sh -h' for usage" >&2
	exit 64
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

mode=run
task=
slug=
reason=
turns=
max_turns=
exit_code=
check=
gate=
escalated=0
fix_round=0
cost=
parent=
repo=
file=
while [ $# -gt 0 ]; do
	case $1 in
	--manual)
		[ $# -ge 4 ] || die '--manual needs N, SLUG and REASON'
		mode=manual
		task=$2
		slug=$3
		reason=$4
		shift 4
		;;
	--task)
		{ [ $# -ge 2 ] && [[ $2 != -* ]]; } || die '--task needs a value'
		task=$2
		shift 2
		;;
	--slug)
		{ [ $# -ge 2 ] && [[ $2 != -* ]]; } || die '--slug needs a value'
		slug=$2
		shift 2
		;;
	--turns)
		{ [ $# -ge 2 ] && [[ $2 != -* ]]; } || die '--turns needs a value'
		turns=$2
		shift 2
		;;
	--max-turns)
		{ [ $# -ge 2 ] && [[ $2 != -* ]]; } || die '--max-turns needs a value'
		max_turns=$2
		shift 2
		;;
	--exit)
		{ [ $# -ge 2 ] && [[ $2 != -* ]]; } || die '--exit needs a value'
		exit_code=$2
		shift 2
		;;
	--check)
		{ [ $# -ge 2 ] && [[ $2 != -* ]]; } || die '--check needs a value'
		check=$2
		shift 2
		;;
	--gate)
		{ [ $# -ge 2 ] && [[ $2 != -* ]]; } || die '--gate needs a value'
		gate=$2
		shift 2
		;;
	--escalated)
		escalated=1
		shift
		;;
	--fix-round)
		fix_round=1
		shift
		;;
	--cost)
		{ [ $# -ge 2 ] && [[ $2 != -* ]]; } || die '--cost needs a value'
		cost=$2
		shift 2
		;;
	--parent)
		{ [ $# -ge 2 ] && [[ $2 != -* ]]; } || die '--parent needs a value'
		parent=$2
		shift 2
		;;
	--repo)
		{ [ $# -ge 2 ] && [[ $2 != -* ]]; } || die '--repo needs a value'
		repo=$2
		shift 2
		;;
	--file)
		{ [ $# -ge 2 ] && [[ $2 != -* ]]; } || die '--file needs a value'
		file=$2
		shift 2
		;;
	-*) die "unknown option: $1" ;;
	*) die "unexpected argument: $1" ;;
	esac
done

[[ $task =~ ^[0-9]+[a-z]?$ ]] || die "N must be a task id: $task"
[[ $slug =~ ^[a-z0-9][a-z0-9-]*$ ]] ||
	die "invalid SLUG: $slug (lowercase letters, digits and -)"
case $check in
pass | fail | '') ;;
*) die "--check must be pass or fail: $check" ;;
esac
case $gate in
pass | fail | '') ;;
*) die "--gate must be pass or fail: $gate" ;;
esac
if [ "$mode" = manual ]; then
	[ -n "$reason" ] || die '--manual needs a non-empty REASON'
fi

# The repo of the cost data and the file the row goes to. Without --repo the
# repo of the current directory is used, so the manual form needs no path. The
# rows go to the git-ignored local file, so the main checkout stays clean (T282).
if [ -z "$repo" ]; then
	repo=$(git rev-parse --show-toplevel 2>/dev/null) || repo=
	[ -n "$repo" ] || repo=$PWD
fi
file=${file:-$repo/eval/candidates.local.md}

# cost_median <repo> prints the median of the cost values run-task.sh keeps in
# the Torno-Cost trailers of the last 20 task commits of the repo, and nothing
# (a non-zero status) when the repo has no such data or is not a git repo.
cost_median() {
	local repo=$1
	git -C "$repo" log -n 20 --grep='^Torno-Cost:' \
		--format='%(trailers:key=Torno-Cost,valueonly)' 2>/dev/null |
		awk 'NF { print $1 }' | sort -g |
		awk '{ v[NR] = $1 + 0 }
END {
	if (NR == 0) exit 1
	if (NR % 2) {
		print v[(NR + 1) / 2]
		exit 0
	}
	printf "%.6f\n", (v[NR / 2] + v[NR / 2 + 1]) / 2
}'
}

# --- signals -------------------------------------------------------------
# Every value run-task.sh passes is optional: a signal whose value is missing is
# skipped, and a run without a single signal leaves no row. --turns is the
# largest num_turns of the task's runs, so "out of turns" fires as soon as one
# run ended on the limit, even when a later session finished the task.
signals=()
if [ -n "$turns" ] && [ -n "$max_turns" ] &&
	awk -v t="$turns" -v m="$max_turns" 'BEGIN { exit !(m > 0 && t >= m) }'; then
	signals+=('out of turns')
fi
if [ -n "$exit_code" ] && [ "$exit_code" -ne 0 ]; then
	signals+=("torno exit $exit_code")
fi
if [ "$check" = fail ]; then
	signals+=('make check failed')
fi
if [ "$gate" = fail ]; then
	signals+=('gate failed')
fi
if [ "$fix_round" -eq 1 ]; then
	signals+=('fix round')
fi
if [ "$escalated" -eq 1 ]; then
	signals+=('escalated')
fi
if [ -n "$cost" ]; then
	if median=$(cost_median "$repo") && [ -n "$median" ] &&
		awk -v c="$cost" -v m="$median" 'BEGIN { exit !(c > 3 * m) }'; then
		signals+=('cost > 3x median')
	fi
fi
if [ "$mode" = manual ]; then
	signals+=("manual: $reason")
fi
if [ "${#signals[@]}" -eq 0 ]; then
	exit 0
fi

# signal_list joins the signals with ", " for the row; the list never contains a
# "|", which would break the Markdown table.
signal_list=
for s in "${signals[@]}"; do
	signal_list=${signal_list:+$signal_list, }$s
done

# cost_cell keeps the four decimals of Torno-Cost, or "-" when the run cost is
# not part of the call (the manual form).
cost_cell=-
if [ -n "$cost" ]; then
	cost_cell=$(awk -v c="$cost" 'BEGIN { printf "$%.4f", c + 0 }')
fi

# parent is the commit the run started from, so a promoted scenario can be
# reproduced from it; without --parent the current HEAD is named instead.
if [ -z "$parent" ]; then
	if ! parent=$(git -C "$repo" rev-parse --short HEAD 2>/dev/null); then
		parent=-
	fi
fi
[ -n "$parent" ] || parent=-

# A missing candidates file is created with the table header, parent directory
# included; when that fails the row is lost and the caller sees one warning.
if [ ! -f "$file" ]; then
	if ! {
		mkdir -p -- "$(dirname -- "$file")" &&
			printf '%s\n' "$candidates_header" >"$file"
	}; then
		fail_line "cannot create $file: the row of T$task $slug was not recorded"
		exit 0
	fi
fi
if ! printf '| %s | T%s %s | %s | %s | %s | new |\n' \
	"$(date -u +%Y-%m-%d)" "$task" "$slug" "$signal_list" "$cost_cell" "$parent" >>"$file"; then
	fail_line "cannot append to $file: the row of T$task $slug was not recorded"
	exit 0
fi
phase "candidate T$task $slug: $signal_list ($file)"
