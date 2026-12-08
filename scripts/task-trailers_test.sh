#!/usr/bin/env bash
# Self-check of scripts/task-trailers.sh (T197): it renders the Torno-* block of
# fake run json files, shows it, checks every trailer against the expected block,
# and reads a recorded block back from the private git dir of a throwaway
# worktree. Run by hand: scripts/task-trailers_test.sh
set -euo pipefail

# The expected lines of the errors are compared byte for byte: no colors.
export NO_COLOR=1

here=$(dirname "$(readlink -f -- "$0")")
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT

# fail <problem> prints the problem to stderr and exits 1.
fail() {
	echo "task-trailers_test: $1" >&2
	exit 1
}

# expect <what> <got> <want> fails unless the two values are equal.
expect() {
	[ "$2" = "$3" ] || fail "$1:
$2
want:
$3"
}

# Two runs of one task: the second one has no model, so its trailer comes from
# --model (the model the run was started with) and takes the session from the
# last json. 42s + 31s = 73s, 0.2134 + 0.04 = 0.2534.
cat >"$tmp/run1.json" <<'EOF'
{"type":"result","subtype":"success","num_turns":15,"total_cost_usd":0.2134,"duration_ms":42000,"model":"deepseek/deepseek-v4.1-flash","session_id":"01HZZZ","session_path":"/tmp/run1.jsonl","result":"done"}
EOF
cat >"$tmp/run2.json" <<'EOF'
{"type":"result","subtype":"success","num_turns":7,"total_cost_usd":0.04,"duration_ms":31500,"session_id":"02HYYY","session_path":"/tmp/run2.jsonl","result":"done"}
EOF

want='Torno-Model: escalate/model
Torno-Runs: 2
Torno-Turns: 22
Torno-Cost: 0.2534
Torno-Duration: 73s
Torno-Session: 02HYYY
Torno-Gate: pass'
got=$("$here/task-trailers.sh" --render --gate pass --model escalate/model \
	"$tmp/run1.json" "$tmp/run2.json")
expect 'the block of two runs' "$got" "$want"
printf 'block of a fake run json:\n%s\n' "$got"

# The last json names the resolved model id, which differs from the alias the run
# was started with: the alias follows Torno-Model as Torno-Alias. A last json that
# names the alias itself adds no Torno-Alias line.
cat >"$tmp/resolved.json" <<'EOF'
{"type":"result","subtype":"success","num_turns":3,"total_cost_usd":0.05,"duration_ms":9000,"model":"deepseek/x","session_id":"03HXXX","session_path":"/tmp/resolved.jsonl","result":"done"}
EOF
want='Torno-Model: deepseek/x
Torno-Alias: coder
Torno-Runs: 1
Torno-Turns: 3
Torno-Cost: 0.0500
Torno-Duration: 9s
Torno-Session: 03HXXX
Torno-Gate: pass'
got=$("$here/task-trailers.sh" --render --gate pass --model coder \
	"$tmp/resolved.json")
expect 'the block of a resolved model with its alias' "$got" "$want"
printf 'block of a resolved model:\n%s\n' "$got"

want_same='Torno-Model: deepseek/x
Torno-Runs: 1
Torno-Turns: 3
Torno-Cost: 0.0500
Torno-Duration: 9s
Torno-Session: 03HXXX
Torno-Gate: pass'
got=$("$here/task-trailers.sh" --render --gate pass --model deepseek/x \
	"$tmp/resolved.json")
expect 'the block of a json naming the alias' "$got" "$want_same"

# A cheat that failed the gate is recorded as Torno-Cheat after Torno-Gate.
want_cheat='Torno-Model: deepseek/x
Torno-Runs: 1
Torno-Turns: 3
Torno-Cost: 0.0500
Torno-Duration: 9s
Torno-Session: 03HXXX
Torno-Gate: fail
Torno-Cheat: tests'
got=$("$here/task-trailers.sh" --render --gate fail --model deepseek/x --cheat tests \
	"$tmp/resolved.json")
expect 'the block of a run that failed the gate on a cheat' "$got" "$want_cheat"
printf 'block of a cheat:\n%s\n' "$got"

# A json like the one of a hand-written run: no model, no session_id, no
# duration_ms. The model falls back to --model, the session trailer is left out
# and the duration is 0s. The cost keeps four decimals.
cat >"$tmp/plain.json" <<'EOF'
{"type":"result","subtype":"success","num_turns":2,"total_cost_usd":0.01,"result":"done","session_path":"/tmp/plain.jsonl"}
EOF
want='Torno-Model: deepseek/deepseek-v4.1-flash
Torno-Runs: 1
Torno-Turns: 2
Torno-Cost: 0.0100
Torno-Duration: 0s
Torno-Gate: fail'
got=$("$here/task-trailers.sh" --render --gate fail --model deepseek/deepseek-v4.1-flash \
	"$tmp/plain.json")
expect 'the block of a json without model or session' "$got" "$want"

# The block run-task.sh recorded is printed back from the worktree's private git
# dir, and a worktree without it is an error.
mkdir -p "$tmp/wt"
git -C "$tmp/wt" init -q -b main || fail 'git init failed'
gitdir=$(git -C "$tmp/wt" rev-parse --absolute-git-dir) || fail 'git rev-parse failed'
printf '%s\n' "$want" >"$gitdir/torno-trailers"
got=$("$here/task-trailers.sh" "$tmp/wt")
expect 'the recorded block' "$got" "$want"

rm -f -- "$gitdir/torno-trailers"
if got=$("$here/task-trailers.sh" "$tmp/wt" 2>&1); then
	fail 'a worktree without torno-trailers exited 0'
fi
expect 'the error of a worktree without the block' "$got" \
	"task-trailers: no $gitdir/torno-trailers: run-task.sh records the metrics after the last run"

# A bad command line exits 64 with one line and the usage hint.
if got=$("$here/task-trailers.sh" --render "$tmp/plain.json" 2>&1); then
	fail '--render without --gate exited 0'
fi
expect 'the error of --render without --gate' "$got" \
	"task-trailers: --render needs --gate pass|fail
run 'scripts/task-trailers.sh -h' for usage"

echo "task-trailers_test: PASS"
