#!/usr/bin/env bash
# Scaffold a new evaluation scenario (T239).
#
# Usage: eval/tasks/new-scenario.sh NAME [dev|heldout]
#
# Creates <tasks>/<root>/NAME with meta.toml (today's date, the discriminating
# tier and a fresh canary), an empty repo/ and solved/, and prompt.md and
# verify.sh stubs that carry the canary. The canary marks a scenario created
# after T239: the same string is written as a comment in meta.toml, prompt.md,
# verify.sh and one solved/ source file, so a leaked scenario can be told apart
# from a memorised one.
set -euo pipefail

usage() {
	echo "usage: new-scenario.sh NAME [dev|heldout]" >&2
}

if [ "$#" -lt 1 ] || [ "$#" -gt 2 ]; then
	usage
	exit 2
fi

name=$1
kind=${2:-dev}

case "$name" in
	'' | . | .. | */*)
		echo "new-scenario: NAME must be a plain directory name" >&2
		exit 2
		;;
esac

case "$kind" in
	dev | heldout) ;;
	*)
		echo "new-scenario: unknown root '$kind': must be dev or heldout" >&2
		exit 2
		;;
esac

# uuid4 prints a random version 4 UUID, lower case.
uuid4() {
	if command -v uuidgen >/dev/null 2>&1; then
		uuidgen | tr '[:upper:]' '[:lower:]'
		return
	fi
	local hex variant
	hex=$(od -An -tx1 -N16 /dev/urandom | tr -d '[:space:]')
	# The variant nibble of a uuid4 is 8, 9, a or b.
	variant=$(printf '%x' $((0x${hex:16:1} & 3 | 8)))
	printf '%s-%s-4%s-%s%s-%s\n' \
		"${hex:0:8}" "${hex:8:4}" "${hex:13:3}" \
		"$variant" "${hex:17:3}" "${hex:20:12}"
}

tasks=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
dir="$tasks/$kind/$name"
if [ -e "$dir" ]; then
	echo "new-scenario: $dir already exists" >&2
	exit 1
fi

canary="torno-eval-canary-$(uuid4)"
today=$(date +%F)

mkdir -p "$dir/repo" "$dir/solved"

cat >"$dir/meta.toml" <<EOF
# Scenario metadata (T239): creation date, tier and canary.
created = "$today"
tier = "discriminating"
canary = "$canary"
EOF

cat >"$dir/prompt.md" <<EOF
# $name

Describe the task here.

<!-- $canary -->
EOF

cat >"$dir/verify.sh" <<EOF
#!/usr/bin/env bash
# Hidden checks for the $name scenario.
# $canary
# Runs in the directory that holds the candidate's module.
set -euo pipefail

exit 1
EOF

chmod +x "$dir/verify.sh"
echo "new-scenario: created $dir"
