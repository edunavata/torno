#!/usr/bin/env bash
# Draft a commit message for the staged changes with torno and a free model.
# Run inside the task worktree, after `git add -A`. Usage: scripts/commit-msg.sh <task-id>
# Prints only the message. Exits non-zero if torno fails or the format is wrong,
# so the caller can fall back to writing the message another way.
set -euo pipefail

task=${1:?usage: $0 <task-id>}
model=${TORNO_COMMIT_MODEL:-nvidia/nemotron-3.5-super-vl:free}
torno=${TORNO_BIN:-torno-stable}

git diff --cached --quiet && { echo "nothing staged" >&2; exit 1; }

prompt="Write the git commit message for the staged changes of task $task.
Run \`git diff --cached --stat\` and \`git diff --cached\`. Read other files only if the diff is unclear.
Output ONLY the message, in this format:
- Line 1: \"$task: <imperative summary>\", at most 72 characters, no final period.
- Line 2: empty.
- Then 2 to 6 lines, wrapped at 72 characters, saying what changed and why.
No markdown, no code fences, no list of files."

# plan mode: torno can only run read-only commands such as git diff.
raw=$("$torno" -p "$prompt" --model "$model" --permission-mode plan --max-turns 6 --quiet)

# Models sometimes wrap the answer in a code fence or add blank lines: drop them.
msg=$(printf '%s\n' "$raw" | sed '/^```/d' | sed -e '/./,$!d' | sed -e ':a' -e '/^\n*$/{$d;N;ba' -e '}')

subject=$(printf '%s\n' "$msg" | head -n1)
[[ $subject == "$task: "* ]] || { echo "commit-msg: subject must start with '$task: ': $subject" >&2; exit 1; }
(( ${#subject} <= 72 )) || { echo "commit-msg: subject over 72 chars: $subject" >&2; exit 1; }
[[ $subject != *. ]] || { echo "commit-msg: subject ends with a period" >&2; exit 1; }
[[ -z $(printf '%s\n' "$msg" | sed -n 2p) ]] || { echo "commit-msg: line 2 must be empty" >&2; exit 1; }
(( $(printf '%s\n' "$msg" | wc -l) >= 3 )) || { echo "commit-msg: body missing" >&2; exit 1; }

printf '%s\n' "$msg"
