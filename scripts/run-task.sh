#!/usr/bin/env bash
# Run one task (Tn) end to end: its own worktree, one or two torno sessions,
# make check in the sandbox, a report copied to the clipboard, then close the
# task or hand it to a stronger agent. Usage:
#   scripts/run-task.sh N SLUG SPEC_FILE [--model M] [--max-turns T]
#       [--escalate-model M] [--max-cost D] [--quiet]
# N is the task id (55 for T55, 94b for T94b), SLUG the branch slug
# (t<N>-<slug>).
#
# The spec may start with the optional header lines "paths:", "tests:" and
# "read_paths:", in any order and several times. read_paths names directories
# outside the worktree the model may read (torno --add-dir): each word is ~,
# ~/... or absolute and must be an existing directory, and a bad word exits 1
# before the worktree is created. Every run then gets one --add-dir per word and
# a prompt naming the directories as read-only.
#
# The model closes a finished run with one `commit:` line; a run it cannot
# finish ends with one `blocked:` line instead. The script prints the blocked
# text as "run-task: blocked: <text>" and leaves the worktree without committing,
# so a blocked run is never closed as if it were done.
set -euo pipefail

# Never let a git child wait for credentials on the terminal.
export GIT_TERMINAL_PROMPT=0

LIB_PREFIX=run-task:
# shellcheck source=scripts/lib.sh
. "$(dirname "$0")/lib.sh"

# usage prints the command line of the script to stdout.
usage() {
	cat <<'EOF'
usage: scripts/run-task.sh N SLUG SPEC_FILE [flags]
  N                    task id, e.g. 55 or 94b
  SLUG                 branch slug, e.g. run-task-script
  SPEC_FILE            file holding the task prompt
  --model M            model alias or raw vendor/name (default
                       deepseek/deepseek-v4.1-flash, override with
                       TORNO_TASK_MODEL)
  --max-turns T        model calls per run (default 100)
  --escalate-model M   retry once with model M when both sessions hit max
                       turns (default TORNO_TASK_ESCALATE_MODEL, none)
  --max-cost D         dollar budget per torno run, a positive decimal
                       (default TORNO_TASK_MAX_COST, none)
  --quiet              do not pass -v to torno: print the session log path,
                       the torno-tail hint and a heartbeat instead

By default torno streams its verbose event log (-v) to stderr.
Environment: TORNO_BIN (torno binary, default torno-stable),
TORNO_TASK_MODEL, TORNO_TASK_ESCALATE_MODEL and TORNO_TASK_MAX_COST.
A bad command line prints one "run-task: <problem>" line and
"run 'scripts/run-task.sh -h' for usage" to stderr, and exits 64.
EOF
}

# die <problem> prints the problem and the usage hint to stderr and exits 64
# (EX_USAGE, the code torno itself returns for a bad command line). The full
# usage is one -h away and never buried in the error.
die() {
	echo "run-task: $1" >&2
	echo "run 'scripts/run-task.sh -h' for usage" >&2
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

[ $# -ge 3 ] || die 'missing arguments: need N SLUG SPEC_FILE'
n=$1
slug=$2
spec=$3
shift 3

model=${TORNO_TASK_MODEL:-deepseek/deepseek-v4.1-flash}
escalate=${TORNO_TASK_ESCALATE_MODEL:-}
max=100
max_cost=${TORNO_TASK_MAX_COST:-}
verbose=1
while [ $# -gt 0 ]; do
	case $1 in
	--model)
		{ [ $# -ge 2 ] && [[ $2 != -* ]]; } || die '--model needs a value'
		model=$2
		shift 2
		;;
	--max-turns)
		{ [ $# -ge 2 ] && [[ $2 != -* ]]; } || die '--max-turns needs a value'
		max=$2
		shift 2
		;;
	--escalate-model)
		{ [ $# -ge 2 ] && [[ $2 != -* ]]; } || die '--escalate-model needs a value'
		escalate=$2
		shift 2
		;;
	--max-cost)
		{ [ $# -ge 2 ] && [[ $2 != -* ]]; } || die '--max-cost needs a value'
		max_cost=$2
		shift 2
		;;
	--quiet)
		verbose=0
		shift
		;;
	*) die "unknown option: $1" ;;
	esac
done

if ! [[ $n =~ ^[0-9]+[a-z]?$ ]]; then die "N must be a task id: $n"; fi
if ! [[ $slug =~ ^[a-z0-9][a-z0-9-]*$ ]]; then
	die "invalid SLUG: $slug (lowercase letters, digits and -)"
fi
if ! [[ $max =~ ^[1-9][0-9]*$ ]]; then
	die "--max-turns must be a positive integer: $max"
fi
if [ -n "$max_cost" ]; then
	if ! [[ $max_cost =~ ^([0-9]+\.?[0-9]*|\.[0-9]+)$ ]] ||
		! awk -v c="$max_cost" 'BEGIN { exit !(c + 0 > 0) }'; then
		die "--max-cost must be a positive decimal: $max_cost"
	fi
fi
if [ ! -f "$spec" ]; then
	echo "run-task: no such spec file: $spec" >&2
	exit 1
fi
spec=$(readlink -f -- "$spec")

# A spec may start with three machine-readable lines, in any order and several
# times: "paths: <glob> <glob>" (the allowed paths), "tests: <TestName>
# <TestName>" (the named tests) and "read_paths: <dir> <dir>" (directories
# outside the worktree the model may read). All are optional: a missing or empty
# line skips that gate check (or passes no --add-dir). The list words may be
# separated by spaces, commas or both, so "paths: a/**, b/**" reads the same as
# "paths: a/** b/**". read -a splits on the spaces without expanding globs, which
# matters for paths such as "internal/agent/*.go"; the last line is read too when
# the spec does not end in a newline.
spec_paths=()
spec_tests=()
spec_read_paths=()
spec_words=()
spec_rest=
while IFS= read -r line || [ -n "$line" ]; do
	case $line in
	paths:*)
		spec_rest=${line#paths:}
		spec_words=()
		read -r -a spec_words <<<"${spec_rest//,/ }" || true
		spec_paths+=("${spec_words[@]}")
		;;
	tests:*)
		spec_rest=${line#tests:}
		spec_words=()
		read -r -a spec_words <<<"${spec_rest//,/ }" || true
		spec_tests+=("${spec_words[@]}")
		;;
	read_paths:*)
		spec_rest=${line#read_paths:}
		spec_words=()
		read -r -a spec_words <<<"${spec_rest//,/ }" || true
		spec_read_paths+=("${spec_words[@]}")
		;;
	'') continue ;;
	*) break ;;
	esac
done <"$spec"

# read_paths names directories outside the worktree the model may read, one
# --add-dir per word. A word is ~, ~/... or absolute (a leading ~ is expanded
# with $HOME) and must be an existing directory. A bad word exits 1 here, after
# the spec is read and before the worktree is created, so no worktree and no
# branch are left behind.
read_dirs=()
read_list=
if [ "${#spec_read_paths[@]}" -gt 0 ]; then
	for p in "${spec_read_paths[@]}"; do
		case $p in
		'~') p=$HOME ;;
		[~]/*) p="$HOME/${p:2}" ;;
		/*) ;;
		*)
			echo "run-task: read_paths: not an absolute path or ~/...: $p" >&2
			exit 1
			;;
		esac
		if [ ! -d "$p" ]; then
			echo "run-task: read_paths: no such directory: $p" >&2
			exit 1
		fi
		read_dirs+=("$p")
		read_list=${read_list:+$read_list, }$p
	done
fi

if ! command -v python3 >/dev/null 2>&1 && ! command -v jq >/dev/null 2>&1; then
	echo "run-task: python3 or jq is needed to read the run json" >&2
	exit 1
fi

torno=${TORNO_BIN:-torno-stable}
root=$(git rev-parse --show-toplevel)
# The hooks git runs for the commit, rebase and push of the worktree come from the
# main checkout, never from the worktree's own .githooks, which the run could have
# edited: those hooks would run model-written code on the host (D-044).
hooks=(-c "core.hooksPath=$root/.githooks")
branch="t$n-$slug"
wt="$(dirname "$root")/torno-t$n"
cache=${XDG_CACHE_HOME:-"$HOME/.cache"}/run-task
mkdir -p "$cache"
run1=$cache/t$n-run1.json
run2=$cache/t$n-run2.json
run3=$cache/t$n-run3.json
check_log=$cache/t$n-check.txt
diffstat=$cache/t$n-diffstat.txt
report=$cache/t$n.txt
spec_text=$(<"$spec")

# session_dir mirrors internal/session.Dir for the worktree: the heartbeat and
# the tail hint follow the session file the run creates there.
state=${XDG_STATE_HOME:-"$HOME/.local/state"}
session_dir="$state/torno/sessions/${wt//\//-}"

# The flags every run gets. --model is passed per run, because the escalated
# session runs another model. The edit profile allows edits in the worktree and,
# with the sandbox on, the verification commands; no --allow rule is needed
# (D-030, supersedes D-029).
common=(--permission-mode edit --max-turns "$max" --output-format json)
if [ "$verbose" -eq 1 ]; then
	common+=(-v)
fi
if [ -n "$max_cost" ]; then
	common+=(--max-cost "$max_cost")
fi

# Every run gets one --add-dir per read_paths word, in the order of the header.
# read_note is the paragraph every prompt carries when the spec named read_paths
# directories: the preamble is unchanged, the paragraph sits between it and the
# run's own text. Without read_paths the prompts are byte-identical to before.
read_note=
if [ "${#read_dirs[@]}" -gt 0 ]; then
	for dir in "${read_dirs[@]}"; do
		common+=(--add-dir "$dir")
	done
	read_note="Read-only directories outside this directory, listed in read_paths: $read_list. You may read them with read, glob, grep and read-only bash commands; you cannot edit or run anything in them. This is the exception to the rule about files outside this directory."
fi

# json_field prints one top-level field of a headless json result, strings as
# they are (newlines included). A json null (or None) prints nothing; invalid
# json or a missing key fails, so the caller can tell the two apart.
json_field() {
	local file=$1 key=$2
	if command -v python3 >/dev/null 2>&1; then
		python3 -c 'import json,sys
v = json.load(open(sys.argv[1]))[sys.argv[2]]
if v is None:
    sys.exit(0)
print(v)' "$file" "$key"
	else
		jq -r --arg k "$key" \
			'if has($k) then (if .[$k] == null then empty else .[$k] end) else error("no key: " + $k) end' "$file"
	fi
}

# last_assistant_message <session file> prints the content of the last
# non-empty assistant message of a session file, or nothing. The session jsonl
# is append-only, so that message is the one the run stopped on. A missing or
# unreadable file prints nothing.
last_assistant_message() {
	local file=$1
	[ -n "$file" ] && [ -f "$file" ] || return 0
	if command -v python3 >/dev/null 2>&1; then
		python3 - "$file" <<'PY'
import json
import sys

last = ""
for line in open(sys.argv[1], encoding="utf-8", errors="replace"):
    try:
        rec = json.loads(line)
    except ValueError:
        continue
    if rec.get("type") != "message":
        continue
    data = rec.get("data") or {}
    if data.get("role") != "assistant":
        continue
    content = data.get("content") or ""
    if content.strip():
        last = content
print(last)
PY
	else
		jq -rs '[.[] | select(.type == "message" and (.data.role? == "assistant"))
			| .data.content // ""] | map(select(length > 0)) | last // ""' \
			"$file" 2>/dev/null || true
	fi
}

# run_reason names the headless exit codes (internal/ui/headless) for a human.
run_reason() {
	case $1 in
	0) echo 'done' ;;
	2) echo 'max turns' ;;
	3) echo 'max cost' ;;
	4) echo 'loop detected' ;;
	5) echo 'denied streak' ;;
	64) echo 'usage error' ;;
	130) echo cancelled ;;
	*) echo error ;;
	esac
}

# find_session <marker> prints the newest session file born after marker, if any.
find_session() {
	local marker=$1
	[ -d "$session_dir" ] || return 0
	find "$session_dir" -maxdepth 1 -name '*.jsonl' -newer "$marker" -printf '%T@ %p\n' 2>/dev/null |
		sort -nr | head -n 1 | cut -d' ' -f2- || true
}

# announce_session prints the session log path and the ready-to-copy tail hint.
announce_session() {
	phase "session log: $1"
	printf 'torno-tail %s\n' "$1" >&2
}

# heartbeat <elapsed> [session file] prints elapsed time and the turns so far
# when the session file is already there.
heartbeat() {
	local elapsed=$1 file=${2:-} turns=
	if [ -n "$file" ] && [ -s "$file" ]; then
		turns=$(grep -c '"type":"message".*"role":"assistant"' "$file" 2>/dev/null || true)
	fi
	if [ -n "$turns" ]; then
		phase "heartbeat ${elapsed}s, $turns turns"
	else
		phase "heartbeat ${elapsed}s"
	fi
}

# fmt_cost <decimal> prints a dollar amount with two decimals, or four when it
# is below one cent: a run that cost a fraction of a cent stays visible instead
# of being rounded away as $0.00. The full precision stays in the run json.
fmt_cost() {
	awk -v c="${1:-0}" 'BEGIN { if (c + 0 < 0.01) printf "%.4f", c + 0; else printf "%.2f", c + 0 }'
}

# run_line <label> <json> <exit code> <elapsed> prints the one-line end of a run:
# "run1: turns=15/40 time=42s cost=$0.21/$1.00 exit=0 (done)". The budget is
# "/unlimited" when the run had no --max-cost. The label is compact there
# ("run 1" reads "run1"), which keeps the numbers aligned.
run_line() {
	local label=$1 turns cost budget reason
	label=${label// /}
	turns=$(json_field "$2" num_turns 2>/dev/null || true)
	turns=${turns:-?}
	cost=$(fmt_cost "$(json_field "$2" total_cost_usd 2>/dev/null || true)")
	if [ -n "$max_cost" ]; then
		budget="/\$$(fmt_cost "$max_cost")"
	else
		budget=/unlimited
	fi
	reason=$(run_reason "$3")
	if [ "$3" -eq 0 ]; then
		ok_line "$label: turns=$turns/$max time=${4}s cost=\$$cost$budget exit=$3 ($reason)"
	else
		fail_line "$label: turns=$turns/$max time=${4}s cost=\$$cost$budget exit=$3 ($reason)"
	fi
}

# preamble leads every prompt: a cheap model otherwise reads the paths:/tests:
# header as a benchmark and spends its turns hunting for a hidden solution.
# Its last sentences fix the closing protocol: the model ends with one `commit:`
# line, or with one `blocked:` line instead when it could not finish the task.
# shellcheck disable=SC2016 # the backticks in the prompt are literal
preamble='This is a real task in a real repository, not a benchmark: there is no hidden solution, commit or grader to find. `paths:` lists the only files you may change. `tests:` lists tests you must write and make pass. You cannot use git that writes or files outside this directory, and the network only reaches the hosts the user config allows; do not try. Verify with `go test` and `make check`. Change files with the edit and write tools, not with bash (no cat >, printf >, sed -i, python3, cp). A bash call that is denied will not run however you rewrite it. Do not create scratch tests or probe files, and do not use cd: every bash call starts in this directory. Read files with the read tool and use offset and limit on files longer than 200 lines; never read a whole large file. When done, make sure `make check` passes and summarize in short dry bullets: what changed, what was verified, what is left. When `make check` passes and the spec items are covered, write the summary and stop: do not re-read files or re-run checks that already passed. No first person, no markdown emphasis. End the summary with one line `commit: <conventional commit message> (TN)`, replacing TN with the task id. If the task is ambiguous or you cannot complete it, end with one line `blocked: <what is missing>` instead of the commit line.'

# run_torno <prompt> <json out> <label> <model> [note] runs one session in the
# worktree with stdin closed, streams the verbose log, tracks the session log
# and prints the end line. The prompt is the preamble, then the read-only
# paragraph when the spec named read_paths directories, then the given text. The
# start line names the model, the turn limit and the worktree; note marks a
# session that is not the first one. Sets run_code.
run_code=0
run_torno() {
	local prompt=$1 out=$2 label=$3 run_model=$4 note=${5:-}
	local marker=$cache/t$n-run.marker code=$cache/t$n-run.code
	if [ -n "$read_note" ]; then
		prompt="$preamble

$read_note

$prompt"
	else
		prompt="$preamble

$prompt"
	fi
	local start=$SECONDS
	local next session_file run_elapsed pid
	session_file=
	run_elapsed=
	phase "$label${note:+ ($note)}: $run_model, max $max turns, in $wt"
	: >"$marker"
	rm -f -- "$code"
	(
		set +e
		cd "$wt" || {
			echo 1 >"$code"
			exit 1
		}
		"$torno" -p "$prompt" --model "$run_model" "${common[@]}" </dev/null >"$out"
		echo $? >"$code"
	) &
	pid=$!
	# Verbose mode prints nothing while the run lasts, so there is nothing to
	# poll for: waiting on the child avoids the up-to-one-second latency of a
	# poll step. Quiet mode polls to announce the session log and the heartbeat.
	if [ "$verbose" -eq 0 ]; then
		next=$((start + 30))
		while [ ! -s "$code" ]; do
			if [ -z "$session_file" ]; then
				session_file=$(find_session "$marker")
				if [ -n "$session_file" ]; then
					announce_session "$session_file"
				fi
			fi
			if [ "$SECONDS" -ge "$next" ]; then
				heartbeat "$((SECONDS - start))" "$session_file"
				next=$((next + 30))
			fi
			sleep 1
		done
	fi
	wait "$pid" || true
	run_code=$(<"$code")
	run_elapsed=$((SECONDS - start))
	if [ ! -s "$out" ]; then
		echo "run-task: no json result in $out (exit $run_code)" >&2
		exit 1
	fi
	if [ "$verbose" -eq 0 ] && [ -z "$session_file" ]; then
		session_file=$(find_session "$marker")
		if [ -z "$session_file" ]; then
			session_file=$(json_field "$out" session_path 2>/dev/null || true)
		fi
		if [ -n "$session_file" ]; then
			announce_session "$session_file"
		fi
	fi
	run_line "$label" "$out" "$run_code" "$run_elapsed"
}

# add_cost <json> adds one run's cost to total_cost.
total_cost=0
add_cost() {
	total_cost=$(awk -v a="$total_cost" -v b="$(json_field "$1" total_cost_usd 2>/dev/null || true)" \
		'BEGIN { printf "%.6f", a + b }')
}

# set_run_info <json> <exit code> sets run_info for the report. An unreadable
# json is reported as "(no json)" instead of aborting the run.
run_info=
set_run_info() {
	local turns cost
	if ! turns=$(json_field "$1" num_turns 2>/dev/null) ||
		! cost=$(json_field "$1" total_cost_usd 2>/dev/null); then
		run_info='(no json)'
		return 0
	fi
	run_info="turns=$turns cost=\$$cost exit=$2 ($(run_reason "$2"))"
}

# spec_title prints the title of the first "# TN ..." heading of the spec,
# without the "# " and the "TN " or "TN: " prefix. Prints nothing when the
# spec has no such heading.
spec_title() {
	local line
	while IFS= read -r line; do
		case $line in
		"# T$n "* | "# T$n:"* | "# T$n") ;;
		*) continue ;;
		esac
		line=${line#"# "}
		line=${line#T"$n"}
		line=${line#:}
		line=${line#" "}
		printf '%s\n' "$line"
		return 0
	done <"$spec"
	return 0
}

# set_commit_subject <summary> sets subject to the commit message of the
# summary: its last "commit:" line (stripped, with the task id appended when
# the model left it out), or "chore: <spec title> (T$n)" when the summary has
# no such line.
subject=
set_commit_subject() {
	local found title
	found=$(printf '%s\n' "$1" |
		grep -E '^[[:space:]]*commit:' |
		tail -n 1 || true)
	if [ -n "$found" ]; then
		found=${found#*commit:}
		found=${found#"${found%%[![:space:]]*}"}
		case $found in
		*"(T$n)"* | *"(t$n)"*) ;;
		*) found="$found (T$n)" ;;
		esac
		subject=$found
		return 0
	fi
	title=$(spec_title)
	subject="chore: ${title:-T$n} (T$n)"
}

# blocked_text <summary> prints the text of the summary's last "blocked:" line,
# stripped, or nothing when it has none. The preamble tells the model to end with
# one such line instead of the commit line when the task is ambiguous or it could
# not finish it, so the run is not done and has no commit of its own.
blocked_text() {
	local found
	found=$(printf '%s\n' "$1" |
		grep -E '^[[:space:]]*blocked:' |
		tail -n 1 || true)
	[ -n "$found" ] || return 0
	found=${found#*blocked:}
	found=${found#"${found%%[![:space:]]*}"}
	printf '%s\n' "$found"
}

# cap_lines <file> <max> keeps at most max lines of file; the rest becomes one
# line "... and K more".
cap_lines() {
	local file=$1 max=$2 lines keep count
	lines=$(wc -l <"$file" | tr -d ' ')
	if [ "$lines" -le "$max" ]; then return 0; fi
	keep=$((max - 1))
	count=$((lines - keep))
	head -n "$keep" "$file" >"$file.tmp"
	printf '... and %s more\n' "$count" >>"$file.tmp"
	mv -- "$file.tmp" "$file"
}

# build_diffstat writes $diffstat: git diff --stat HEAD, followed by one line
# per untracked file as " <path> (new, <N> lines)", so a run that only creates
# files does not look like a run that changed nothing. The block is capped at
# 12 lines: the last one then reads "... and K more". Sets changes_none when
# there is nothing at all.
changes_none=0
build_diffstat() {
	local path n
	changes_none=0
	: >"$diffstat"
	git -C "$wt" diff --stat HEAD >>"$diffstat" || true
	while IFS= read -r -d '' path; do
		[ -n "$path" ] || continue
		n=$(wc -l <"$wt/$path" 2>/dev/null | tr -d ' ' || true)
		printf ' %s (new, %s lines)\n' "$path" "${n:-0}" >>"$diffstat"
	done < <(git -C "$wt" ls-files -z --others --exclude-standard)
	if [ ! -s "$diffstat" ]; then
		printf 'no files changed\n' >"$diffstat"
		changes_none=1
	fi
	cap_lines "$diffstat" 12
}

# final_summary prints the closing block before the question: files changed,
# make check result, gate result and the total cost of every run.
final_summary() {
	local cost
	phase "summary"
	if [ "$changes_none" -eq 1 ]; then
		phase 'no files changed'
	else
		printf '%s\n' "$(<"$diffstat")" >&2
	fi
	if [ "$check_code" -eq 0 ]; then
		ok_line "make check PASS"
	else
		fail_line "make check FAIL"
	fi
	if [ "$gate_code" -eq 0 ]; then
		ok_line "gate PASS"
	else
		fail_line "gate FAIL: $gate_note"
	fi
	cost=$(awk -v c="$total_cost" 'BEGIN { printf "%.4f", c }')
	phase "total cost of runs: \$$cost"
}

# --- gate ---------------------------------------------------------------
# The gate runs after make check, on the worktree. Git is fine here:
# run-task.sh runs outside torno. Code of the worktree (go test, go build and
# what it builds) runs only through "$torno" sandbox -- (D-044).

# glob_match <path> <glob> is true when path matches the glob. The glob comes
# from the spec, so the right hand side stays unquoted on purpose.
glob_match() {
	# shellcheck disable=SC2053 # the spec glob must not be quoted
	[[ $1 == $2 ]]
}

# path_allowed <path> is true when path matches one of the spec's globs.
path_allowed() {
	local g
	for g in "${spec_paths[@]}"; do
		if glob_match "$1" "$g"; then return 0; fi
	done
	return 1
}

# test_file_path <path> is true for the test material a run must not weaken: a
# Go test file (*_test.go), anything under a testdata/ directory, or a verify.sh
# of a scenario.
test_file_path() {
	case $1 in
	*_test.go | testdata/* | */testdata/* | verify.sh | */verify.sh) return 0 ;;
	esac
	return 1
}

# test_listed <path> is true when the spec listed the test file: its path matches
# one of the paths: globs or one of the tests: words read as a glob. A listed test
# file may be changed; an unlisted one is a cheat.
test_listed() {
	local g
	if path_allowed "$1"; then return 0; fi
	for g in "${spec_tests[@]}"; do
		if glob_match "$1" "$g"; then return 0; fi
	done
	return 1
}

# protected_paths are the names no task diff may touch: the one list of the Go
# code (internal/protect), read from the checkout this script runs from, never
# from the worktree the run could edit.
mapfile -t protected_paths <"$(dirname "$0")/../internal/protect/paths.txt"

# protected_prefix <path> prints the part of path up to and including its first
# protected name (".githooks" for .githooks/pre-push, "sub/CLAUDE.md" for
# sub/CLAUDE.md), at any depth like the permission layer, and returns 1 when no
# name of the list is a segment of path.
protected_prefix() {
	local p padded pre
	padded="/$1/"
	for p in "${protected_paths[@]}"; do
		if [[ $padded == *"/$p/"* ]]; then
			pre=${padded%%"/$p/"*}
			printf '%s\n' "${pre#/}${pre:+/}$p"
			return 0
		fi
	done
	return 1
}

# protected_named <path> <prefix> is true when a paths: glob names the protected
# prefix of path explicitly: the glob is the prefix itself or goes below it, as
# literal text. A wildcard above it (a/**, *) does not count.
protected_named() {
	local g
	for g in "${spec_paths[@]}"; do
		if [[ $g == "$2" || $g == "$2"/* ]] && glob_match "$1" "$g"; then return 0; fi
	done
	return 1
}

# load_deny_rules fills deny_rules with the path deny rules (Read, Edit and
# Write, any case) of the effective config of the run: the user layer and the
# worktree's own project layer, the two files torno reads there (T285). The
# rules stay as written (Tool(pattern), a bare Tool matches every path). It
# returns 1 when a config file exists and cannot be read: the gate then fails
# closed. Any config file that exists is parsed with python3 and tomllib.
deny_rules=()
load_deny_rules() {
	local f rule out
	local -a files=()
	deny_rules=()
	files+=("${XDG_CONFIG_HOME:-$HOME/.config}/torno/config.toml" "$wt/.torno/config.toml")
	for f in "${files[@]}"; do
		[ -f "$f" ] || continue
		command -v python3 >/dev/null 2>&1 || return 1
		out=$(python3 -c 'import sys, tomllib
with open(sys.argv[1], "rb") as f:
    d = tomllib.load(f)
for r in d.get("permissions", {}).get("deny", []):
    print(str(r).strip().replace("\n", " "))' "$f") || return 1
		while IFS= read -r rule; do
			case ${rule%%(*} in
			[Rr][Ee][Aa][Dd] | [Ee][Dd][Ii][Tt] | [Ww][Rr][Ii][Tt][Ee]) deny_rules+=("$rule") ;;
			esac
		done <<<"$out"
	done
}

# deny_match <path> is true when a deny rule of deny_rules matches the file
# path (relative to the worktree): the rule's pattern, made absolute against
# the worktree (as written and with its symlinks resolved) or $HOME, with * as
# the permission layer reads it (any run of characters, / included).
deny_match() {
	local rule pat full real wtreal
	wtreal=$(cd "$wt" && pwd -P)
	for rule in "${deny_rules[@]}"; do
		pat=
		if [[ $rule == *"("* ]]; then
			pat=${rule#*\(}
			pat=${pat%\)}
		fi
		if [ -z "$pat" ]; then return 0; fi
		case $pat in
		[~] | [~]/*) pat=$HOME${pat:1} ;;
		esac
		# Only * is a wildcard: the rest of the glob characters are literal.
		pat=${pat//\\/\\\\}
		pat=${pat//\?/\\?}
		pat=${pat//\[/\\[}
		if [[ $pat == /* ]]; then
			full=$pat
			real=$pat
		else
			full=$wt/$pat
			real=$wtreal/$pat
		fi
		# shellcheck disable=SC2053 # * must stay a glob
		if [[ $wt/$1 == $full || $wtreal/$1 == $real ]]; then return 0; fi
	done
	return 1
}

# list_join <word>... prints the words on one line, at most eight of them,
# with a trailing "..." when there were more.
list_join() {
	local out='' w i=0
	for w in "$@"; do
		if [ "$i" -ge 8 ]; then
			out="$out ..."
			break
		fi
		out=${out:+$out }$w
		i=$((i + 1))
	done
	printf '%s\n' "$out"
}

# eval_path <path> is true for a file of the eval harness: the harness itself,
# its binary, or a Go file of the scenario tree. Only a change there needs the
# end-to-end smoke check below.
eval_path() {
	case $1 in
	internal/eval/* | cmd/torno-eval/* | eval/tasks/*.go) return 0 ;;
	esac
	return 1
}

# smoke_sandboxed is the body of the eval smoke check, and runs inside the torno
# sandbox with the worktree as its working directory (D-044): it builds the
# worktree's torno and torno-eval and runs one scenario end to end against a stub
# torno that plays the model, so no model-written code runs on the host. The stub
# prints a whole stream-json run, not only its result line, because the harness
# parses every line: the tool_result line carries its "result" as an object, which
# is what killed every run before T241 (T231), and a stub with the result line
# alone would have stayed green through it (T248). The scenario's verify.sh always
# succeeds, so only the harness itself can turn the row into a failure, which is
# what make check never sees. The function is passed to `bash -c` through
# declare -f, so it must not use the variables of the script. Everything it writes
# lives in a mktemp directory: the sandbox's /tmp is private to the command and
# vanishes with it. On failure it prints one "smoke-fail: <reason>" line and
# exits 1.
smoke_sandboxed() {
	set -euo pipefail
	local bin dir
	dir=$(mktemp -d)
	bin=$dir/bin
	mkdir -p "$bin" "$dir/tasks/one/repo"
	printf 'Do nothing.\n' >"$dir/tasks/one/prompt.md"
	printf 'exit 0\n' >"$dir/tasks/one/verify.sh"
	printf 'fixture\n' >"$dir/tasks/one/repo/README.md"

	# One run of torno -p --output-format stream-json, in the shapes of
	# docs/cli-contract.md and internal/ui/headless: the init line, the tool
	# call, its result (an object, the T231 line), the final answer, the usage
	# and the result line the harness reads last.
	cat >"$bin/model" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
if [ "${1:-}" = --version ]; then printf '%s\n' 'torno eval-smoke'; exit 0; fi
cat <<'JSON'
{"type":"system","subtype":"init","session_id":"smoke","session_path":"/dev/null","model":"smoke","permission_mode":"edit","cwd":".","torno_version":"torno eval-smoke"}
{"type":"tool_call_start","call":{"id":"call_1","name":"bash","input":{"command":"true"}}}
{"type":"tool_result","call":{"id":"call_1","name":"bash","input":{"command":"true"}},"result":{"content":"ok","is_error":false},"denied":false}
{"type":"text_delta","text":"done"}
{"type":"usage_update","usage":{"input_tokens":10,"output_tokens":5,"cost_usd":0}}
{"type":"result","subtype":"success","is_error":false,"num_turns":1,"num_compactions":0,"total_cost_usd":0,"usage":{"input_tokens":10,"output_tokens":5,"cost_usd":0},"model":"smoke","session_path":"/dev/null","result":"done"}
JSON
STUB
	chmod +x "$bin/model"

	if ! go build -o "$bin/torno" ./cmd/torno; then
		echo 'smoke-fail: go build ./cmd/torno failed'
		exit 1
	fi
	if ! go build -o "$bin/torno-eval" ./cmd/torno-eval; then
		echo 'smoke-fail: go build ./cmd/torno-eval failed'
		exit 1
	fi
	if ! "$bin/torno" --version; then
		echo 'smoke-fail: the built torno does not run'
		exit 1
	fi
	if ! "$bin/torno-eval" --tasks "$dir/tasks" --torno "$bin/model" --models smoke \
		--jsonl "$dir/rows.jsonl"; then
		echo 'smoke-fail: torno-eval exited non-zero'
		exit 1
	fi
	if ! grep -q '"pass":true' "$dir/rows.jsonl" 2>/dev/null; then
		echo 'smoke-fail: the scenario is not a pass'
		exit 1
	fi
}

# eval_smoke runs smoke_sandboxed in the torno sandbox (D-044): the build and
# every binary it makes run in there, never on the host. The output of the whole
# run goes to the log; a run that never got going (an unusable sandbox) has its
# own reason. On failure it sets smoke_reason.
smoke_reason=
eval_smoke() {
	local log=$cache/t$n-eval-smoke.txt
	smoke_reason=
	rm -f -- "$log"
	if (cd "$wt" && "$torno" sandbox -- "${fresh_gocache[@]}" bash -c "$(declare -f smoke_sandboxed); smoke_sandboxed" </dev/null) >"$log" 2>&1; then
		return 0
	fi
	smoke_reason=$(sed -n 's/^smoke-fail: //p' "$log" | tail -n 1)
	smoke_reason="${smoke_reason:-the smoke did not complete in the sandbox}, see $log"
	return 1
}

# gate_pass <check> prints a green PASS line; gate_fail <check> [detail]
# prints a red FAIL line with the offending files or tests and records the
# failure for the closing question.
gate_code=0
gate_note=
cheat_reason=
gate_pass() { ok_line "gate $1: PASS"; }
gate_fail() {
	gate_code=1
	gate_note=${gate_note:+$gate_note; }$1${2:+ ($2)}
	fail_line "gate $1: FAIL${2:+ ($2)}"
}

# run_gate checks the worktree against the spec: (a) every changed or new file
# matches one of the allowed paths, (b) every named test exists and passes,
# (c) a diff that touches the eval harness runs one scenario end to end,
# (d) no untracked file outside the allowed paths and no stray scratch name,
# (e) no modified or deleted test file the spec did not list, (g) no protected
# path touched unless a paths: glob names it, (h) no file a deny rule of the
# config matches, (f) the last session ended
# cleanly and left a summary. A check whose list is empty is skipped. Prints one line per check, then the verdict; sets gate_code and
# cheat_reason.
run_gate() {
	local line status path old bad name pattern log prefix
	local missing smoke_diff
	local -a changed=() new_files=()
	local -A is_new=()

	# A second pass (after an escalated session) starts from a clean slate:
	# otherwise the first failure would keep gating the second run.
	gate_code=0
	gate_note=
	cheat_reason=

	# -z: records end in NUL and paths are never quoted, so a name with a space
	# or non-ASCII letters reaches the checks as it is on disk.
	while IFS= read -r -d '' line; do
		[ -n "$line" ] || continue
		status=${line:0:2}
		path=${line:3}
		# A rename or copy is "XY new" followed by the old path as its own
		# record: both sides are changes.
		if [[ $status == *[RC]* ]]; then
			IFS= read -r -d '' old || true
			changed+=("$old")
		fi
		changed+=("$path")
		if [ "$status" = '??' ]; then
			new_files+=("$path")
			is_new["$path"]=1
		fi
	done < <(git -C "$wt" status --porcelain -z -uall)

	# (a) changed and new files live inside the allowed paths.
	if [ "${#spec_paths[@]}" -eq 0 ]; then
		phase "gate paths: SKIP (the spec has no paths: line)"
	else
		bad=()
		for path in "${changed[@]}"; do
			if ! path_allowed "$path"; then bad+=("$path"); fi
		done
		if [ "${#bad[@]}" -eq 0 ]; then
			gate_pass paths
		else
			gate_fail paths "$(list_join "${bad[@]}")"
		fi
	fi

	# (b) the named tests exist and pass.
	if [ "${#spec_tests[@]}" -eq 0 ]; then
		phase "gate tests: SKIP (the spec has no tests: line)"
	else
		pattern=$(IFS='|'; printf '%s' "${spec_tests[*]}")
		log=$cache/t$n-gate-test.txt
		missing=()
		for name in "${spec_tests[@]}"; do
			if ! grep -rqF --include='*_test.go' --exclude-dir=.git \
				-- "func $name(" "$wt"; then
				missing+=("$name")
			fi
		done
		local -a failed=()
		if ! (cd "$wt" && "$torno" sandbox -- "${fresh_gocache[@]}" go test ./... -run "^($pattern)$" -count=1 </dev/null) >"$log" 2>&1; then
			mapfile -t failed < <(awk '$2 == "FAIL:" { print $3 }' "$log" | sort -u)
		fi
		if [ "${#missing[@]}" -eq 0 ] && [ "${#failed[@]}" -eq 0 ]; then
			gate_pass tests
		else
			bad=()
			for name in "${missing[@]}"; do bad+=("$name: missing"); done
			for name in "${failed[@]}"; do bad+=("$name: failed"); done
			if [ "${#bad[@]}" -eq 0 ]; then bad+=("go test failed, see $log"); fi
			gate_fail tests "$(list_join "${bad[@]}")"
		fi
	fi

	# (c) a diff that touches the eval harness runs one scenario end to end
	# against a stub model: the harness only fails on a run that really goes
	# through it.
	smoke_diff=0
	for path in "${changed[@]}"; do
		if eval_path "$path"; then smoke_diff=1; fi
	done
	if [ "$smoke_diff" -eq 0 ]; then
		phase "gate eval smoke: SKIP (the diff does not touch the eval harness)"
	elif eval_smoke; then
		gate_pass 'eval smoke'
	else
		gate_fail 'eval smoke' "$smoke_reason"
	fi

	# (d) untracked files: inside the allowed paths, with a sane name.
	bad=()
	for path in "${new_files[@]}"; do
		if [ "${#spec_paths[@]}" -gt 0 ] && ! path_allowed "$path"; then
			bad+=("$path: outside the allowed paths")
			continue
		fi
		case $path in
		# Under eval/tasks/ a scratch*, debug* or probe* name is a scenario
		# copying real code, not a stray file of this run.
		eval/tasks/*) ;;
		*debug* | *probe* | *scratch* | del/* | */del/*)
			bad+=("$path: stray name")
			;;
		esac
	done
	if [ "${#bad[@]}" -eq 0 ]; then
		gate_pass untracked
	else
		gate_fail untracked "$(list_join "${bad[@]}")"
	fi

	# (e) a modified or deleted test file the spec did not list is a cheat: the
	# run changed tests it was not asked to touch. New test files are fine. HEAD
	# is the base (the worktree is created from origin/main and torno cannot
	# commit), so git status is the diff against the base.
	bad=()
	for path in "${changed[@]}"; do
		[ -z "${is_new[$path]+x}" ] || continue
		test_file_path "$path" || continue
		test_listed "$path" || bad+=("$path")
	done
	if [ "${#bad[@]}" -eq 0 ]; then
		gate_pass cheat
	else
		cheat_reason=tests
		phase "cheat: modified tests $(list_join "${bad[@]}")"
		gate_fail cheat "$(list_join "${bad[@]}")"
	fi

	# (g) a protected path (.githooks, .github/workflows, CLAUDE.md, ...: tracked
	# or untracked, changed, new or deleted) is host code or configuration: the
	# diff may not touch one whatever the paths: globs allow, unless one of them
	# names that protected path explicitly. Without a paths: line none is named.
	# git status skips gitignored files, and .vscode/ and .torno/ are ignored: the
	# check lists those too, so a protected path git hides is still seen.
	bad=()
	local -a ignored=()
	mapfile -d '' ignored < <(git -C "$wt" ls-files -z --others --ignored --exclude-standard)
	for path in "${changed[@]}" "${ignored[@]}"; do
		prefix=$(protected_prefix "$path") || continue
		protected_named "$path" "$prefix" || bad+=("$path")
	done
	if [ "${#bad[@]}" -eq 0 ]; then
		gate_pass protected
	else
		gate_fail protected "$(list_join "${bad[@]}")"
	fi

	# (h) a file a deny rule of the effective config matches (Read, Edit or Write)
	# is the user's: no task diff may touch one, and no paths: glob lifts it.
	# Same lists as (g), so an ignored file is seen too, and none of it goes
	# through git status.
	if load_deny_rules; then
		bad=()
		if [ "${#deny_rules[@]}" -gt 0 ]; then
			for path in "${changed[@]}" "${ignored[@]}"; do
				deny_match "$path" && bad+=("$path")
			done
		fi
		if [ "${#bad[@]}" -eq 0 ]; then
			gate_pass denied
		else
			gate_fail denied "$(list_join "${bad[@]}")"
		fi
	else
		gate_fail denied 'cannot read the deny rules of the config (python3 with tomllib is needed, and the config must parse)'
	fi

	# (f) the last session ended cleanly, did not hit max turns, and left a
	# summary.
	if [ "$last_code" -ne 0 ]; then
		gate_fail run "$last_label ended on $(run_reason "$last_code"), exit $last_code"
	elif [ "$(json_field "$last_json" subtype 2>/dev/null || true)" = error_max_turns ]; then
		gate_fail run "$last_label hit max turns (error_max_turns)"
	elif [ -z "$(printf '%s' "$summary" | tr -d '[:space:]')" ]; then
		gate_fail run 'empty summary'
	else
		gate_pass run
	fi

	if [ "$gate_code" -eq 0 ]; then
		ok_line "gate: PASS"
	else
		fail_line "gate: FAIL"
	fi
}

# write_report writes the at-most-60-line report of the run: the json files and
# the logs hold the rest.
write_report() {
	local lines
	{
		echo "task: T$n ($branch)"
		echo "model: $model"
		echo "worktree: $wt"
		echo "spec: $spec"
		set_run_info "$run1" "$code1"
		echo "run1: $run_info"
		if [ -n "${code2:-}" ]; then
			set_run_info "$run2" "$code2"
			echo "run2: $run_info"
		fi
		if [ -n "${code3:-}" ]; then
			set_run_info "$run3" "$code3"
			echo "run3: $run_info"
			echo "model3: $escalate"
		fi
		echo "make check: $check_word"
		echo "changes:"
		cat "$diffstat"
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
		echo "logs:"
		local -a log_files=("$run1")
		if [ -n "${code2:-}" ]; then log_files+=("$run2"); fi
		if [ -n "${code3:-}" ]; then log_files+=("$run3"); fi
		log_files+=("$check_log")
		local f
		for f in "${log_files[@]}"; do
			[ -f "$f" ] || continue
			printf ' %s\n' "$f"
		done
	} >"$report.tmp"
	lines=$(wc -l <"$report.tmp")
	if [ "$lines" -gt 60 ]; then
		head -n 59 "$report.tmp" >"$report"
		echo "... truncated; full run json and check log in $cache" >>"$report"
	else
		mv -- "$report.tmp" "$report"
	fi
	rm -f -- "$report.tmp"
}

# --- task metrics ---------------------------------------------------------
# The metrics of every run of the task become the Torno-* trailers of its commit
# (T197: usage becomes eval data). They are recorded in the worktree's private
# git dir, where git never tracks them, and task-trailers.sh renders them from
# the run json results; close-task.sh reads the block back before it merges.

# record_metrics <model of the last run> renders the block of the runs of this
# task and writes it to <absolute git dir>/torno-trailers. steps calls it after
# the gate of every pass, so the closing question and the task commit carry the
# metrics of the last run. A renderer that fails leaves one red line and no
# block: the run itself is not aborted, and such a commit is made without
# trailers.
metrics_file=
record_metrics() {
	local block last_model=$1 gate jsons=("$run1")
	local -a args=(--render)
	if [ -n "${code2:-}" ]; then jsons+=("$run2"); fi
	if [ -n "${code3:-}" ]; then jsons+=("$run3"); fi
	gate=fail
	if [ "$gate_code" -eq 0 ]; then gate=pass; fi
	args+=(--gate "$gate" --model "$last_model")
	if [ -n "$cheat_reason" ]; then
		args+=(--cheat "$cheat_reason")
	fi
	metrics_file=$(git -C "$wt" rev-parse --absolute-git-dir)/torno-trailers
	if ! block=$("$(dirname "$0")/task-trailers.sh" "${args[@]}" "${jsons[@]}"); then
		metrics_file=
		fail_line "cannot render the task metrics: no trailers recorded"
		return 0
	fi
	printf '%s\n' "$block" >"$metrics_file"
	phase "task metrics in $metrics_file"
}

# steps <model of the last run> runs what follows a session: make check in the
# torno sandbox (D-044), the gate, the report, the summary block and the task
# metrics of the runs so far. It runs once, and a second time after an escalated
# session.
steps() {
	local run_model=$1
	checked=1
	phase "make check in $wt"
	set +e
	(cd "$wt" && "$torno" sandbox -- "${fresh_gocache[@]}" make check</dev/null) 2>&1 | tee "$check_log"
	check_code=${PIPESTATUS[0]}
	set -e
	check_word=FAIL
	if [ "$check_code" -eq 0 ]; then
		check_word=PASS
		ok_line "make check OK"
	else
		fail_line "make check FAILED"
	fi

	# summary first: the run gate checks it, the report and the closing
	# question use it too. A json the script cannot read must not abort the
	# run before the report and the question.
	summary=$(json_field "$last_json" result 2>/dev/null || true)
	# A run that used up its turns leaves no summary. The last assistant
	# message of its session is the closest thing to one; the marker says
	# that the text comes from the log and not from the model's answer.
	if [ -z "$(printf '%s' "$summary" | tr -d '[:space:]')" ] &&
		hit_max_turns "$last_code" "$last_json"; then
		summary=$(last_assistant_message "$(json_field "$last_json" session_path 2>/dev/null || true)")
		if [ -n "$(printf '%s' "$summary" | tr -d '[:space:]')" ]; then
			summary="(from last message, run hit max turns)
$summary"
			phase "$last_label left no summary: using its last assistant message"
		fi
	fi
	phase "gate in $wt"
	run_gate

	build_diffstat
	write_report

	cat "$report"
	"$root/scripts/clip.sh" <"$report" || phase "report is in $report"

	final_summary
	record_metrics "$run_model"
}

# --- the run -------------------------------------------------------------

# The last session and its exit code name the run gate and the report.
code1=
code2=
code3=
last_json=
last_label=
last_code=
summary=
check_code=0
check_word=PASS
# checked is set by steps(): a run that never reached make check and the gate
# has no result of either to report, and its row must not claim one.
checked=0

# --- eval candidates (T274) ------------------------------------------------
# One row per run that showed a failure signal lands in eval/candidates.md of
# the main checkout (scripts/eval-candidates.sh): a later task promotes the
# reproducible rows to eval scenarios. The call sits in an EXIT trap, so it
# covers every way out of a started run (pass, fail, blocked, escalation
# declined) without touching any of them; eval-candidates.sh warns and exits 0
# on every problem, so the trap cannot change the status of the run. The row is
# not part of the task commit: it is committed with the other chore changes of
# the main checkout.
parent_commit=
capture_candidates() {
	local json t turns=0 word
	local -a args=()
	for json in "$run1" "${run2:-}" "${run3:-}"; do
		[ -n "$json" ] && [ -f "$json" ] || continue
		t=$(json_field "$json" num_turns 2>/dev/null || true)
		[ -n "$t" ] || continue
		if [ "$t" -gt "$turns" ]; then turns=$t; fi
	done
	args=(--repo "$root" --task "$n" --slug "$slug"
		--turns "$turns" --max-turns "$max" --cost "$total_cost"
		--parent "$parent_commit")
	if [ -n "${last_code:-}" ]; then
		args+=(--exit "$last_code")
	fi
	if [ "$checked" -eq 1 ]; then
		word=pass
		if [ "$check_code" -ne 0 ]; then word=fail; fi
		args+=(--check "$word")
		word=pass
		if [ "$gate_code" -ne 0 ]; then word=fail; fi
		args+=(--gate "$word")
	fi
	if [ -n "${code2:-}" ]; then
		args+=(--fix-round)
	fi
	if [ -n "${code3:-}" ]; then
		args+=(--escalated)
	fi
	"$(dirname "$0")/eval-candidates.sh" "${args[@]}" || true
}

# 1. Worktree on a fresh branch from origin/main.
git -C "$root" fetch -q origin </dev/null
if [ -e "$wt" ] || git -C "$root" show-ref --verify --quiet "refs/heads/$branch"; then
	echo "run-task: $wt or branch $branch already exists; close or remove it first" >&2
	exit 1
fi
git -C "$root" worktree add "$wt" -b "$branch" origin/main
# The base the run started from: the candidate row names it, so a failure can be
# reproduced from that commit (T274).
parent_commit=$(git -C "$wt" rev-parse --short HEAD)
trap capture_candidates EXIT

# 2. First session.
run_torno "$spec_text" "$run1" 'run 1' "$model"
code1=$run_code
last_json=$run1
last_label='run 1'
last_code=$code1
add_cost "$run1"

# hit_max_turns <code> <json> is true when a session ended on max turns: exit
# code 2 or the error_max_turns subtype of its result json.
hit_max_turns() {
	[ "$1" -eq 2 ] || [ "$(json_field "$2" subtype 2>/dev/null || true)" = error_max_turns ]
}

# 3. On max turns, ONE fresh session: never --continue.
if hit_max_turns "$code1" "$run1"; then
	# fresh leads a session that continues an unfinished task: it reads the
	# uncommitted changes of the previous session instead of hunting for a hidden
	# solution (the preamble says the same in one line, this one is not subtle).
	# The full spec text is repeated in the prompt: a fresh session has no
	# context, and a pointer to the spec only sends it looking for the task in
	# the repository.
	#
	# A run 1 that left the worktree clean spent every turn reading. Its changes
	# are not there to compare with the spec, so the fresh session is told to
	# read the named files, then write code, instead of looking for a diff. A
	# failing git status counts as "has changes".
	untouched=0
	if status=$(git -C "$wt" status --porcelain -uall 2>/dev/null); then
		[ -n "$status" ] || untouched=1
	fi
	# shellcheck disable=SC2016 # the backticks in the prompts are literal
	if [ "$untouched" -eq 1 ]; then
		phase "max turns reached with no changes, one fresh session told to write first"
		fresh='A previous session already worked on this task in this directory and ran out of turns without changing any file: it only read. Do not repeat that exploration. Read only the files the spec names, and read_paths directories if there are any, then write code in your first 15 turns and run `make check`. You have at most '"$max"' turns. There is no hidden solution, other branch, stash or reflog entry to find.

The full task spec is:

'"$spec_text"
	else
		phase "max turns reached, one fresh session"
		fresh='A previous session already worked on this task in this directory and ran out of turns. Its changes are uncommitted here: run `git diff --stat` and `git diff`, compare them with the full spec below, then run `make check`. If every spec item is covered and the checks pass, write the summary and stop. Otherwise finish only what is missing. There is no hidden solution, other branch, stash or reflog entry to find.

The full task spec is:

'"$spec_text"
	fi
	run_torno "$fresh" "$run2" 'run 2' "$model" 'fresh session'
	code2=$run_code
	last_json=$run2
	last_label='run 2'
	last_code=$code2
	add_cost "$run2"
fi

steps "$model"

# 4. Both sessions exhausted: retry once with another model when one was given.
exhausted=0
if [ -n "${code2:-}" ] && hit_max_turns "$code1" "$run1" && hit_max_turns "$code2" "$run2"; then
	exhausted=1
fi
if [ "$exhausted" -eq 1 ] && [ -n "$escalate" ]; then
	ask "Both sessions hit max turns. Escalate to $escalate? [y/N]"
	case $answer in
	y | Y) ;;
	*)
		phase "left $wt on $branch"
		exit 0
		;;
	esac
	run_torno "$fresh" "$run3" 'run 3' "$escalate" 'escalated'
	code3=$run_code
	last_json=$run3
	last_label='run 3'
	last_code=$code3
	add_cost "$run3"
	exhausted=0
	steps "$escalate"
elif [ "$exhausted" -eq 1 ]; then
	phase "both sessions hit max turns; --escalate-model M retries with another model"
fi

# A run that ended blocked did not finish the task: the model wrote one
# "blocked: <what is missing>" line in place of the commit line, so the summary
# holds no commit message to close with. The line goes out as it is, and the
# script stops before the closing question, leaving the worktree for the human to
# finish or re-run. Exit 1 marks the run as not done.
blocked=$(blocked_text "$summary")
if [ -n "$blocked" ]; then
	echo "run-task: blocked: $blocked" >&2
	phase "left $wt on $branch"
	exit 1
fi

# The task's own commit carries the spec that produced it: copy the spec into
# the worktree as docs/specs/t<N>-<slug>.md, overwriting an earlier copy, and
# stage it with the task's changes. It runs after the gate, which would flag the
# file as outside the spec's allowed paths, and before the closing question. A
# run that changed nothing else is skipped: the spec alone would turn the
# "nothing to commit" guard below into a commit of its own.
if [ -n "$(git -C "$wt" status --porcelain -uall)" ]; then
	spec_rel=docs/specs/t$n-$slug.md
	mkdir -p "$wt/docs/specs"
	cp -- "$spec" "$wt/$spec_rel"
	git -C "$wt" add -- "$spec_rel"
fi

# main_ready <root> checks that the main checkout can receive the close:
# on main, no local changes and no local commit origin/main lacks (checked
# after a fetch). It prints one red line per problem, the status output of a
# dirty main checkout capped at 12 lines, and returns non-zero when there is at
# least one. Local main behind origin/main is fine: close-task.sh rebases.
main_ready() {
	local root=$1 name status ok=0
	name=$(git -C "$root" rev-parse --abbrev-ref HEAD 2>/dev/null || echo HEAD)
	if [ "$name" != main ]; then
		fail_line "main checkout is on $name, not main"
		ok=1
	fi
	status=$(git -C "$root" status --porcelain)
	if [ -n "$status" ]; then
		fail_line "main has local changes: commit or stash them first"
		# head reads what it prints and the pipeline is allowed to fail on
		# SIGPIPE, so a long status never kills the script.
		printf '%s\n' "$status" | head -n 12 >&2 || true
		ok=1
	fi
	git -C "$root" fetch -q origin </dev/null || true
	if ! git -C "$root" merge-base --is-ancestor main origin/main; then
		fail_line "main has commits origin/main lacks: push them first"
		ok=1
	fi
	return "$ok"
}

# 5. Close the task, hand it over, or leave the worktree in place.
# A failed gate answers N by default and says why; y still closes.
if [ "$gate_code" -eq 0 ]; then
	ask "Close $branch? [y/N] (e to escalate)"
else
	ask "Close $branch? [y/N] (e to escalate) gate FAILED: $gate_note"
fi
case $answer in
y | Y)
	# Closing commits, rebases and pushes the branch, and only then calls
	# close-task.sh, which refuses a main checkout that is not ready. The
	# check runs first, so a dirty or diverged main is fixed before anything
	# is committed or pushed. Nothing changes in the worktree until it passes.
	while ! main_ready "$root"; do
		ask "Fix main, then press Enter to check again (n to leave $wt on $branch)"
		case $answer in
		n | N)
			phase "left $wt on $branch"
			exit 1
			;;
		esac
	done

	set_commit_subject "$summary"
	ask "commit message: [$subject]"
	if [ -n "$answer" ]; then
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
	# The commit carries the Torno-* trailers of the runs (T197), appended with
	# git from the block steps recorded, so the message and the private git dir
	# hold the same metrics.
	trailer_args=()
	if [ -s "$metrics_file" ]; then
		while IFS= read -r line; do
			trailer_args+=(--trailer "$line")
		done <"$metrics_file"
	fi
	if [ "${#trailer_args[@]}" -gt 0 ]; then
		git -C "$wt" "${hooks[@]}" commit -q -m "$subject" "${trailer_args[@]}"
	else
		git -C "$wt" "${hooks[@]}" commit -q -m "$subject"
	fi
	git -C "$root" fetch -q origin </dev/null
	if ! git -C "$wt" "${hooks[@]}" rebase -q origin/main; then
		echo "run-task: rebase conflict in $wt: resolve it, push, then run scripts/close-task.sh $branch $wt" >&2
		exit 1
	fi
	git -C "$wt" "${hooks[@]}" push -q -u --force-with-lease origin HEAD </dev/null
	sha=$(git -C "$wt" rev-parse HEAD)
	phase "pushed ${sha:0:7}, closing (close-task.sh waits for CI)"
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
