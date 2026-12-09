# shellcheck shell=bash
# Helpers shared by run-task.sh and close-task.sh. Sourced, never executed.
# The caller sets LIB_PREFIX ("run-task:" or "close-task:") before sourcing.

LIB_PREFIX=${LIB_PREFIX:-script:}

# Colors only on a terminal and when NO_COLOR is unset.
color=0
if [ -z "${NO_COLOR+x}" ] && [ -t 2 ]; then
	color=1
fi

rule=$(printf -- '-%.0s' {1..60})

# fresh_gocache prefixes a command run through `torno sandbox --` that decides a
# verdict (make check, the gate's go test). The sandbox binds one Go build cache
# writable into every command, and a model can poison it so a later run reads a
# fake build or test PASS. /tmp inside `torno sandbox` is a private tmpfs, so
# this GOCACHE starts empty and is gone afterwards: nothing earlier is trusted.
# shellcheck disable=SC2034 # used by the sourcing scripts
fresh_gocache=(env GOCACHE=/tmp/torno-gate-go-build)

# color_line <sgr> <text> prints text to stderr in the given color, or plain
# when colors are off.
color_line() {
	if [ "$color" -eq 1 ]; then
		printf '\033[%sm%s\033[0m\n' "$1" "$2" >&2
	else
		printf '%s\n' "$2" >&2
	fi
}

# phase prints a phase line.
phase() { color_line '1;36' "$LIB_PREFIX $*"; }

# ok_line prints a step that succeeded.
ok_line() { color_line '1;32' "$LIB_PREFIX $*"; }

# fail_line prints a step that failed.
fail_line() { color_line '1;31' "$LIB_PREFIX $*"; }

# ask prints a question in bold yellow, after a blank line and a separator, and
# reads the answer into answer. Answers come from the terminal, falling back to
# stdin when there is no /dev/tty, so a torno run that never got stdin cannot
# eat them.
# shellcheck disable=SC2034 # answer is read by the sourcing script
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

# wait_ci <branch> <sha> waits for the CI run of a commit and prints its
# database id to stdout; progress goes to stderr. It polls every
# CI_POLL_SECONDS (default 5) up to 60 times and says it is still waiting every
# 6 polls. Returns 1 when no run started.
wait_ci() {
	local branch=$1 sha=$2 id='' i
	local short=${sha:0:7} step=${CI_POLL_SECONDS:-5}
	phase "waiting for CI on $short"
	for i in $(seq 60); do
		id=$(gh run list --branch "$branch" --commit "$sha" --limit 1 \
			--json databaseId -q '.[0].databaseId // ""' </dev/null) || id=
		if [ -n "$id" ]; then
			phase "CI run $id"
			printf '%s\n' "$id"
			return 0
		fi
		if [ $((i % 6)) -eq 0 ]; then
			phase "still waiting for CI on $short ($((i * step))s)"
		fi
		sleep "$step"
	done
	fail_line "no CI run for $short"
	return 1
}
