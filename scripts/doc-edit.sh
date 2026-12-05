#!/usr/bin/env bash
# Apply a documentation edit with torno and a free model.
# Run inside a CLEAN worktree. Usage: scripts/doc-edit.sh "<exact instruction>"
# torno may only change docs/, TASKS.md, AGENTS.md and README.md. If it touches
# anything else, every change is undone and the script fails, so the caller can
# fall back to doing the edit another way. Prints the diff stat on success.
set -euo pipefail

instruction=${1:?usage: $0 "<instruction>"}
model=${TORNO_DOC_MODEL:-nvidia/nemotron-3.5-super-vl:free}
torno=${TORNO_BIN:-torno-stable}
allowed='^(docs/.*|TASKS\.md|AGENTS\.md|README\.md)$'

[[ -z $(git status --porcelain) ]] || { echo "doc-edit: worktree must be clean before running" >&2; exit 1; }

undo() { git checkout -- . && git clean -fdq; }

prompt="Apply exactly this documentation edit, nothing else:

$instruction

Rules: read each file before editing it. Change only the text the edit asks for;
do not reword, reorder or reformat other lines. Write in English. Never use the
em dash character. You may only edit files under docs/, TASKS.md, AGENTS.md and
README.md. When done, answer with one line saying which files you changed."

# acceptEdits: edits inside the worktree run; cd is allowed (models chain cd X && grep);
# any other non-read-only command is denied in -p mode. Never bypass: no sandbox yet.
if ! "$torno" -p "$prompt" --model "$model" --permission-mode acceptEdits --allow "Bash(cd *)" --max-turns 15 --quiet >&2; then
	echo "doc-edit: torno failed" >&2
	undo
	exit 1
fi

changed=$( { git diff --name-only; git ls-files --others --exclude-standard; } | sort -u)
[[ -n $changed ]] || { echo "doc-edit: torno changed nothing" >&2; exit 1; }

bad=$(grep -Ev "$allowed" <<<"$changed" || true)
if [[ -n $bad ]]; then
	echo "doc-edit: torno touched files outside the docs allowlist, undone:" >&2
	echo "$bad" >&2
	undo
	exit 1
fi

if git diff | grep -q $'—'; then
	echo "doc-edit: an em dash was written, undone" >&2
	undo
	exit 1
fi

git diff --stat
