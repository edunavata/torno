#!/usr/bin/env bash
# Task metrics of one torno task run (T197): the Torno-* git trailers of the
# runs of a task, so usage becomes eval data. Usage:
#   scripts/task-trailers.sh <worktree>
#   scripts/task-trailers.sh --render [--gate pass|fail] [--model M] <json>...
#
# run-task.sh renders the block after the last run of a task, records it in the
# worktree's private git dir (<absolute git dir>/torno-trailers, never a tracked
# file) and appends it to the task commit. The first form prints that recorded
# block, for an orchestrator committing by hand: append it to its message file,
# or pass every line to `git commit --trailer ...`. The second form renders the
# block from the headless result json of the runs, one file per run in order.
set -euo pipefail

LIB_PREFIX=task-trailers:
# shellcheck source=scripts/lib.sh
. "$(dirname "$0")/lib.sh"

# usage prints the command line of the script to stdout.
usage() {
	cat <<'EOF'
usage: scripts/task-trailers.sh <worktree>
       scripts/task-trailers.sh --render [--gate pass|fail] [--model M] [--cheat V] <json>...

<worktree>        print the Torno-* block run-task.sh recorded in the private git
                  dir of that worktree (never a tracked file)
--render          render the block from the headless result json of every run,
                  one file per run, in the order they ran
--gate pass|fail  the gate verdict the task ended on (--render, required)
--model M         the alias the last run was started with: the model of the
                  block when its json names none, and Torno-Alias when it does
--cheat V         record that the gate failed on a cheat as Torno-Cheat: V
                  (--render); left out when the run had no cheat

The block is one trailer per line, in this order: Torno-Model (the resolved model
id of the last json), Torno-Alias (only when it differs from --model), Torno-Runs,
Torno-Turns, Torno-Cost (4 decimals), Torno-Duration, Torno-Session (only when
the last json has one), Torno-Gate and Torno-Cheat (only with --cheat). Needs
python3 or jq to read the json.
EOF
}

# die <problem> prints the problem and the usage hint to stderr and exits 64.
die() {
	echo "task-trailers: $1" >&2
	echo "run 'scripts/task-trailers.sh -h' for usage" >&2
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

# field <json> <key> prints one top-level value of a headless result json,
# strings as they are, and nothing when the key is missing or null. Invalid
# json or a missing file fails, so the caller can tell the two apart.
field() {
	local file=$1 key=$2
	if command -v python3 >/dev/null 2>&1; then
		python3 -c 'import json,sys
v = json.load(open(sys.argv[1])).get(sys.argv[2])
if v is not None:
    print(v)' "$file" "$key"
	else
		jq -r --arg k "$key" \
			'if has($k) and (.[$k] != null) then .[$k] else empty end' "$file"
	fi
}

# sum_runs <json>... prints "turns cost duration" on one line: the sum of the
# num_turns, of the total_cost_usd (six decimals, rounded to four by the caller)
# and of the seconds of every run (its duration_ms, whole seconds).
sum_runs() {
	local turns=0 cost=0 duration=0 t c d f
	for f in "$@"; do
		t=$(field "$f" num_turns)
		c=$(field "$f" total_cost_usd)
		d=$(field "$f" duration_ms)
		turns=$(awk -v a="$turns" -v b="${t:-0}" 'BEGIN { printf "%d", a + b }')
		cost=$(awk -v a="$cost" -v b="${c:-0}" 'BEGIN { printf "%.6f", a + b }')
		duration=$(awk -v a="$duration" -v b="${d:-0}" 'BEGIN { printf "%d", a + int(b / 1000) }')
	done
	printf '%s %s %s\n' "$turns" "$cost" "$duration"
}

# render_block <gate> <alias> <cheat> <json>... prints the trailer block of the
# runs, one trailer per line. The model is the resolved model id of the last run
# json: the model that answered, which differs from the alias the run was started
# with when the provider or a fallback resolved it. <alias> is that alias: it is
# used as the model when the last json names none (a json written by hand, or one
# of a run that never reached the model), and it becomes Torno-Alias when the json
# names a different model. Torno-Session is left out when the last json has no
# session_id, and Torno-Cheat when <cheat> is empty.
render_block() {
	local gate=$1 alias=$2 cheat=$3
	shift 3
	local -a files=("$@")
	local last=${files[${#files[@]} - 1]}
	local totals turns cost duration model session
	totals=$(sum_runs "${files[@]}")
	read -r turns cost duration <<<"$totals"
	cost=$(awk -v c="$cost" 'BEGIN { printf "%.4f", c }')
	model=$(field "$last" model)
	session=$(field "$last" session_id)
	printf 'Torno-Model: %s\n' "${model:-$alias}"
	if [ -n "$model" ] && [ -n "$alias" ] && [ "$model" != "$alias" ]; then
		printf 'Torno-Alias: %s\n' "$alias"
	fi
	printf 'Torno-Runs: %s\n' "${#files[@]}"
	printf 'Torno-Turns: %s\n' "$turns"
	printf 'Torno-Cost: %s\n' "$cost"
	printf 'Torno-Duration: %ss\n' "$duration"
	[ -z "$session" ] || printf 'Torno-Session: %s\n' "$session"
	printf 'Torno-Gate: %s\n' "$gate"
	[ -z "$cheat" ] || printf 'Torno-Cheat: %s\n' "$cheat"
}

# recorded_block <worktree> prints the block run-task.sh recorded in the private
# git dir of the worktree. A path that is not a worktree, and a worktree without
# the file, are errors.
recorded_block() {
	local wt=$1 gitdir file
	gitdir=$(git -C "$wt" rev-parse --absolute-git-dir 2>/dev/null || true)
	if [ -z "$gitdir" ]; then
		fail_line "not a git worktree: $wt"
		exit 1
	fi
	file=$gitdir/torno-trailers
	if [ ! -f "$file" ]; then
		fail_line "no $file: run-task.sh records the metrics after the last run"
		exit 1
	fi
	cat "$file"
}

mode=record
gate=
model=
cheat=
args=()
while [ $# -gt 0 ]; do
	case $1 in
	--render)
		mode=render
		shift
		;;
	--gate)
		{ [ $# -ge 2 ] && [[ $2 != -* ]]; } || die '--gate needs a value'
		gate=$2
		shift 2
		;;
	--model)
		{ [ $# -ge 2 ] && [[ $2 != -* ]]; } || die '--model needs a value'
		model=$2
		shift 2
		;;
	--cheat)
		{ [ $# -ge 2 ] && [[ $2 != -* ]]; } || die '--cheat needs a value'
		cheat=$2
		shift 2
		;;
	-*) die "unknown option: $1" ;;
	*)
		args+=("$1")
		shift
		;;
	esac
done

if [ "$mode" = render ]; then
	[ "${#args[@]}" -ge 1 ] || die '--render needs at least one run json'
	case $gate in
	pass | fail) ;;
	'') die '--render needs --gate pass|fail' ;;
	*) die "--gate must be pass or fail: $gate" ;;
	esac
	render_block "$gate" "$model" "$cheat" "${args[@]}"
	exit 0
fi
if [ -n "$gate" ] || [ -n "$model" ] || [ -n "$cheat" ]; then
	die '--gate, --model and --cheat need --render'
fi
[ "${#args[@]}" -eq 1 ] || die 'a worktree path is the only argument'
recorded_block "${args[0]}"
