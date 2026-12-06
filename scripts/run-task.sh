#!/usr/bin/env bash
# Run one task (Tn) end to end: its own worktree, one or two torno sessions,
# make check outside torno, a report copied to the clipboard, then close the
# task or hand it to a stronger agent. Usage:
#   scripts/run-task.sh N SLUG SPEC_FILE [--model M] [--max-turns T]
# N is the task number (55 for T55), SLUG the branch slug (t55-<slug>).
set -euo pipefail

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

# phase prints a phase line of the run.
phase() { color_line '1;36' "run-task: $*"; }

# ok_line prints a step that succeeded.
ok_line() { color_line '1;32' "run-task: $*"; }

# fail_line prints a step that failed.
fail_line() { color_line '1;31' "run-task: $*"; }

# ask prints a question in bold yellow, after a blank line and a separator, and
# reads the answer into answer.
ask() {
	printf '\n%s\n' "$rule" >&2
	if [ "$color" -eq 1 ]; then
		printf '\033[1;33m%s\033[0m ' "$1" >&2
	else
		printf '%s ' "$1" >&2
	fi
	read -r answer || answer=
}

rule=$(printf -- '-%.0s' {1..60})

usage() {
	cat >&2 <<'EOF'
usage: scripts/run-task.sh N SLUG SPEC_FILE [--model M] [--max-turns T]
  N           task number, e.g. 55
  SLUG        task slug, e.g. run-task-script
  SPEC_FILE   file holding the task prompt
  --model     model alias or raw vendor/name (default deepseek/deepseek-v4.1-flash,
              override with TORNO_TASK_MODEL)
  --max-turns model calls per run (default 100)
EOF
	exit 2
}

if [ $# -lt 3 ]; then usage; fi
n=$1
slug=$2
spec=$3
shift 3
model=${TORNO_TASK_MODEL:-deepseek/deepseek-v4.1-flash}
max=100
while [ $# -gt 0 ]; do
	case $1 in
	--model)
		if [ $# -lt 2 ]; then usage; fi
		model=$2
		shift 2
		;;
	--max-turns)
		if [ $# -lt 2 ]; then usage; fi
		max=$2
		shift 2
		;;
	*) usage ;;
	esac
done

if ! [[ $n =~ ^[0-9]+$ ]]; then usage; fi
if ! [[ $slug =~ ^[a-z0-9][a-z0-9-]*$ ]]; then usage; fi
if ! [[ $max =~ ^[1-9][0-9]*$ ]]; then usage; fi
if [ ! -f "$spec" ]; then
	echo "run-task: no such spec file: $spec" >&2
	exit 1
fi
spec=$(readlink -f -- "$spec")
if ! command -v python3 >/dev/null 2>&1 && ! command -v jq >/dev/null 2>&1; then
	echo "run-task: python3 or jq is needed to read the run json" >&2
	exit 1
fi

torno=${TORNO_BIN:-torno-stable}
root=$(git rev-parse --show-toplevel)
branch="t$n-$slug"
wt="$(dirname "$root")/torno-t$n"
cache=${XDG_CACHE_HOME:-"$HOME/.cache"}/run-task
mkdir -p "$cache"
run1=$cache/t$n-run1.json
run2=$cache/t$n-run2.json
check_log=$cache/t$n-check.txt
diffstat=$cache/t$n-diffstat.txt
report=$cache/t$n.txt
spec_text=$(<"$spec")

common=(--model "$model" --permission-mode acceptEdits --max-turns "$max"
	--allow 'Bash(make check)' --allow 'Bash(go *)' --output-format json)

# json_field prints one top-level field of a headless json result, strings as
# they are (newlines included).
json_field() {
	local file=$1 key=$2
	if command -v python3 >/dev/null 2>&1; then
		python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))[sys.argv[2]])' "$file" "$key"
	else
		jq -r --arg k "$key" '.[$k]' "$file"
	fi
}

# exit_reason names the headless exit codes (internal/ui/headless).
exit_reason() {
	case $1 in
	0) echo ok ;;
	2) echo max-turns ;;
	3) echo permission-denied ;;
	130) echo cancelled ;;
	*) echo error ;;
	esac
}

# run_torno runs one session in the worktree: the json result goes to the cache,
# the logs to the terminal. Sets run_code.
run_code=0
run_torno() {
	local prompt=$1 out=$2
	set +e
	(cd "$wt" && "$torno" -p "$prompt" "${common[@]}") >"$out"
	run_code=$?
	set -e
	if [ ! -s "$out" ]; then
		echo "run-task: no json result in $out (exit $run_code)" >&2
		exit 1
	fi
}

# set_run_info <json> <exit code> sets run_info for the report.
run_info=
set_run_info() {
	run_info="turns=$(json_field "$1" num_turns) cost=\$$(json_field "$1" total_cost_usd) exit=$2 ($(exit_reason "$2"))"
}

# set_commit_subject <summary> sets subject to the last Conventional Commits
# subject of the summary, with the task id appended when the model left it out.
subject=
set_commit_subject() {
	local found
	found=$(printf '%s\n' "$1" |
		grep -E '^(feat|fix|refactor|test|docs|chore|style|perf|build|ci)(\([^)]*\))?: .+' |
		tail -n 1 || true)
	if [ -n "$found" ]; then
		case $found in
		*"(T$n)"* | *"(t$n)"*) ;;
		*) found="$found (T$n)" ;;
		esac
	fi
	subject=$found
}

# 1. Worktree on a fresh branch from origin/main.
git -C "$root" fetch -q origin
if [ -e "$wt" ] || git -C "$root" show-ref --verify --quiet "refs/heads/$branch"; then
	echo "run-task: $wt or branch $branch already exists; close or remove it first" >&2
	exit 1
fi
git -C "$root" worktree add "$wt" -b "$branch" origin/main

# 2. First session.
phase "$torno run 1 in $wt (model $model, max $max turns)"
run_torno "$spec_text" "$run1"
code1=$run_code
last=$run1
last_code=$code1

# 3. On max turns, ONE fresh session: never --continue.
subtype=$(json_field "$run1" subtype)
if [ "$code1" -eq 2 ] || [ "$subtype" = error_max_turns ]; then
	phase "max turns reached, one fresh session"
	fresh="Task partially done by a previous session. Inspect git diff, re-read the spec below, complete what is missing, make check green, end with summary and Conventional Commits message.

$spec_text"
	run_torno "$fresh" "$run2"
	last=$run2
	last_code=$run_code
fi

# 4. make check outside torno.
phase "make check in $wt"
set +e
(cd "$wt" && make check) 2>&1 | tee "$check_log"
check_code=${PIPESTATUS[0]}
set -e
check_word=FAIL
if [ "$check_code" -eq 0 ]; then
	check_word=PASS
	ok_line "make check OK"
else
	fail_line "make check FAILED"
fi

# 5. Report, at most 60 lines: the json files and the logs hold the rest.
git -C "$wt" diff --stat >"$diffstat"
untracked=$(git -C "$wt" ls-files --others --exclude-standard)
summary=$(json_field "$last" result)
{
	echo "task: T$n ($branch)"
	echo "model: $model"
	echo "worktree: $wt"
	echo "spec: $spec"
	set_run_info "$run1" "$code1"
	echo "run1: $run_info"
	if [ "$last" = "$run2" ]; then
		set_run_info "$last" "$last_code"
		echo "run2: $run_info"
	fi
	echo "make check: $check_word"
	echo "git diff --stat:"
	head -n 12 "$diffstat"
	if [ -n "$untracked" ]; then
		echo "untracked:"
		printf '%s\n' "$untracked" | awk 'NR<=8'
	fi
	if [ "$check_code" -ne 0 ]; then
		echo "make check tail:"
		tail -n 20 "$check_log"
	fi
	if [ -n "$summary" ]; then
		echo "summary:"
		printf '%s\n' "$summary" | awk 'NR<=20'
	else
		echo "summary: (empty)"
	fi
	echo "logs: $cache/t$n-*.json $check_log"
} >"$report.tmp"
lines=$(wc -l <"$report.tmp")
if [ "$lines" -gt 60 ]; then
	head -n 59 "$report.tmp" >"$report"
	echo "... truncated; full run json and check log in $cache" >>"$report"
else
	mv -- "$report.tmp" "$report"
fi
rm -f -- "$report.tmp"

cat "$report"
"$root/scripts/clip.sh" <"$report" || phase "report is in $report"

# 6. Close the task, hand it over, or leave the worktree in place.
ask "Close $branch? [y/N] (e to escalate)"
case $answer in
y | Y)
	set_commit_subject "$summary"
	if [ -n "$subject" ]; then
		echo "commit message from the summary:" >&2
		printf '  %s\n' "$subject" >&2
		ask "use it? [Y/n]"
		case $answer in n | N) subject= ;; esac
	fi
	if [ -z "$subject" ]; then
		ask "commit message:"
		subject=$answer
	fi
	if [ -z "$subject" ]; then
		echo "run-task: no commit message, nothing committed" >&2
		exit 1
	fi

	git -C "$wt" add -A
	if git -C "$wt" diff --cached --quiet; then
		echo "run-task: nothing to commit" >&2
		exit 1
	fi
	git -C "$wt" commit -q -m "$subject"
	git -C "$root" fetch -q origin
	if ! git -C "$wt" rebase -q origin/main; then
		echo "run-task: rebase conflict in $wt: resolve it, then run scripts/ship-task.sh" >&2
		exit 1
	fi
	git -C "$wt" push -q -u --force-with-lease origin HEAD
	# CI needs a moment to start: wait, then watch the run of the pushed commit.
	sleep 20
	sha=$(git -C "$wt" rev-parse HEAD)
	id=
	tries=0
	while [ -z "$id" ] && [ "$tries" -lt 12 ]; do
		id=$(gh run list --branch "$branch" --commit "$sha" --limit 1 --json databaseId -q '.[0].databaseId // ""')
		if [ -z "$id" ]; then
			tries=$((tries + 1))
			sleep 10
		fi
	done
	if [ -z "$id" ]; then
		echo "run-task: no CI run for ${sha:0:7} after two minutes; watch it and run scripts/close-task.sh by hand" >&2
		exit 1
	fi
	gh run watch --exit-status "$id"
	(cd "$root" && scripts/close-task.sh "$branch" "$wt")
	;;
e | E)
	printf 'codex exec command for the same spec (not run):\n\n'
	printf 'cd %q && codex exec --sandbox workspace-write %q\n' "$wt" "$spec_text"
	;;
*)
	phase "left $wt on $branch"
	;;
esac
