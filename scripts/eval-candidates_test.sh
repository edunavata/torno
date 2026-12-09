#!/usr/bin/env bash
# Self-check of scripts/eval-candidates.sh (T274): one row for a run that ran
# out of turns, none for a clean run, the cost signal against the median of the
# Torno-Cost trailers, the manual form, the default git-ignored file that keeps
# the repo clean (T282), and exit 0 (with one warning) when the candidates file
# cannot be created or written. Run by hand: scripts/eval-candidates_test.sh
set -euo pipefail

# The expected lines of the warnings and errors are not colored.
export NO_COLOR=1

here=$(dirname "$(readlink -f -- "$0")")
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT

# fail <problem> prints the problem to stderr and exits 1.
fail() {
	echo "eval-candidates_test: $1" >&2
	exit 1
}

# expect <what> <got> <want> fails unless the two values are equal.
expect() {
	[ "$2" = "$3" ] || fail "$1:
$2
want:
$3"
}

# rows <file> prints the number of table rows of a candidates file.
rows() { grep -c '^|' "$1" || true; }

script=$here/eval-candidates.sh

# The repo the cost data comes from: 20 task commits, each with a Torno-Cost
# trailer of 0.2000, so three times the median is 0.6000. The local candidates
# file is ignored, so a row never dirties this checkout (T282).
repo=$tmp/repo
mkdir -p "$repo"
git -C "$repo" init -q -b main
printf 'eval/candidates.local.md\n' >"$repo/.gitignore"
gitq() { git -C "$repo" -c user.name=test -c user.email=test@example.com "$@"; }
for i in $(seq 1 20); do
	echo "$i" >"$repo/f$i"
	gitq add -A
	gitq commit -q -m "feat: task $i (T$i)" --trailer 'Torno-Cost: 0.2000'
done
head=$(gitq rev-parse --short HEAD)
today=$(date -u +%Y-%m-%d)

file=$tmp/eval/candidates.md
mkdir -p "$tmp/eval"
printf '# Eval candidates\n\n| date | task | signals | cost | parent | status |\n| --- | --- | --- | --- | --- | --- |\n' >"$file"

# A clean run: exit 0, inside the turn limit, make check and the gate green, a
# cost below three times the median. No signal fires, so no row and no output.
before=$(rows "$file")
if ! "$script" --repo "$repo" --file "$file" --task 274 --slug eval-candidates \
	--turns 10 --max-turns 100 --exit 0 --check pass --gate pass --cost 0.05 \
	>"$tmp/clean.out" 2>"$tmp/clean.err"; then
	fail "a clean run exited non-zero: $(cat "$tmp/clean.err")"
fi
expect 'a clean run appends no row' "$(rows "$file")" "$before"
expect 'a clean run prints nothing' "$(cat "$tmp/clean.out")$(cat "$tmp/clean.err")" ''

# A run that used up its turns, exit 2 (max turns).
"$script" --repo "$repo" --file "$file" --task 274 --slug eval-candidates \
	--turns 100 --max-turns 100 --exit 2 --check pass --gate pass --cost 0.05 \
	2>"$tmp/turns.err" || fail "the out-of-turns run failed: $(cat "$tmp/turns.err")"
expect 'the row of a run out of turns' "$(tail -n 1 "$file")" \
	"| $today | T274 eval-candidates | out of turns, torno exit 2 | \$0.0500 | $head | new |"

# Every other signal at once: the row lists them in the order of the script.
"$script" --repo "$repo" --file "$file" --task 275 --slug gate-run \
	--turns 5 --max-turns 100 --exit 1 --check fail --gate fail --fix-round \
	--escalated --cost 0.05 2>"$tmp/fail.err" ||
	fail "the failing run failed: $(cat "$tmp/fail.err")"
expect 'the row of a failing run' "$(tail -n 1 "$file")" \
	"| $today | T275 gate-run | torno exit 1, make check failed, gate failed, fix round, escalated | \$0.0500 | $head | new |"

# A cost above three times the median of the Torno-Cost trailers is a signal;
# exactly three times is not.
"$script" --repo "$repo" --file "$file" --task 276 --slug expensive \
	--turns 5 --max-turns 100 --exit 0 --check pass --gate pass --cost 1.0 \
	2>"$tmp/cost.err" || fail "the expensive run failed: $(cat "$tmp/cost.err")"
expect 'the row of an expensive run' "$(tail -n 1 "$file")" \
	"| $today | T276 expensive | cost > 3x median | \$1.0000 | $head | new |"
before=$(rows "$file")
"$script" --repo "$repo" --file "$file" --task 277 --slug at-median \
	--turns 5 --max-turns 100 --exit 0 --check pass --gate pass --cost 0.6 \
	2>"$tmp/median.err" || fail "the median run failed: $(cat "$tmp/median.err")"
expect 'a cost of exactly 3x the median appends no row' "$(rows "$file")" "$before"

# A repo without cost data skips the cost signal: nothing else fires, no row.
bare=$tmp/bare
mkdir -p "$bare"
git -C "$bare" init -q -b main
before=$(rows "$file")
"$script" --repo "$bare" --file "$file" --task 278 --slug no-data \
	--turns 5 --max-turns 100 --exit 0 --check pass --gate pass --cost 1.0 \
	2>"$tmp/no-data.err" || fail "the no-data run failed: $(cat "$tmp/no-data.err")"
expect 'a repo without cost data appends no row' "$(rows "$file")" "$before"

# The manual form records a later task that had to fix what this one broke.
"$script" --repo "$repo" --file "$file" --manual 300 fixed-broken \
	'T300 broke make check' 2>"$tmp/manual.err" ||
	fail "the manual row failed: $(cat "$tmp/manual.err")"
expect 'the manual row' "$(tail -n 1 "$file")" \
	"| $today | T300 fixed-broken | manual: T300 broke make check | - | $head | new |"

# A missing candidates file is created with the table header, and the row lands
# in it.
missing=$tmp/absent/eval/candidates.local.md
if ! "$script" --repo "$repo" --file "$missing" --task 274 --slug gone \
	--turns 1 --max-turns 1 --cost 0.01 >"$tmp/missing.out" 2>"$tmp/missing.err"; then
	fail "a missing candidates file exited non-zero: $(cat "$tmp/missing.err")"
fi
grep -q '^| date | task | signals | cost | parent | status |$' "$missing" ||
	fail "the created candidates file has no table header: $(cat "$missing")"
expect 'the row of a run in the created candidates file' "$(tail -n 1 "$missing")" \
	"| $today | T274 gone | out of turns | \$0.0100 | $head | new |"

# An unwritable candidates file: one warning, exit 0, the file unchanged. The
# permission bit does not stop root, so root gets the not-a-directory case only.
notdir=$tmp/notdir
printf 'x\n' >"$notdir"
if ! "$script" --repo "$repo" --file "$notdir/candidates.md" --task 274 \
	--slug gone --turns 1 --max-turns 1 --cost 0.01 >"$tmp/notdir.out" \
	2>"$tmp/notdir.err"; then
	fail "a path that cannot be written exited non-zero: $(cat "$tmp/notdir.err")"
fi
grep -q 'was not recorded' "$tmp/notdir.err" ||
	fail "a path that cannot be written printed no warning: $(cat "$tmp/notdir.err")"
if [ "$(id -u)" -ne 0 ]; then
	ro=$tmp/ro
	mkdir -p "$ro"
	printf 'header\n' >"$ro/candidates.md"
	chmod 444 "$ro/candidates.md"
	if ! "$script" --repo "$repo" --file "$ro/candidates.md" --task 274 \
		--slug ro --turns 1 --max-turns 1 --cost 0.01 >"$tmp/ro.out" \
		2>"$tmp/ro.err"; then
		fail "an unwritable candidates file exited non-zero: $(cat "$tmp/ro.err")"
	fi
	expect 'an unwritable candidates file keeps its content' \
		"$(cat "$ro/candidates.md")" 'header'
	grep -q 'cannot append' "$tmp/ro.err" ||
		fail "the unwritable file printed no warning: $(cat "$tmp/ro.err")"
fi

# Without --file the row goes to eval/candidates.local.md of the repo, a
# git-ignored file created with the table header, so the checkout stays clean
# (T282).
local_file=$repo/eval/candidates.local.md
"$script" --repo "$repo" --task 281 --slug candidates-local --turns 1 \
	--max-turns 1 --cost 0.05 2>"$tmp/local.err" ||
	fail "the default-file run failed: $(cat "$tmp/local.err")"
[ -f "$local_file" ] || fail 'the default candidates file was not created'
expect 'the title of the default candidates file' "$(head -n 1 "$local_file")" \
	'# Eval candidates (local)'
grep -q '^| date | task | signals | cost | parent | status |$' "$local_file" ||
	fail "the default file has no table header: $(cat "$local_file")"
expect 'the row in the default candidates file' "$(tail -n 1 "$local_file")" \
	"| $today | T281 candidates-local | out of turns | \$0.0500 | $head | new |"
expect 'the repo stays clean after a row' "$(git -C "$repo" status --porcelain)" ''

# A bad command line exits 64 with one line and the usage hint, and -h prints the
# usage to stdout and exits 0.
if got=$("$script" --task 274 --slug cand --check maybe 2>&1); then
	fail 'a bad --check exited 0'
fi
expect 'the bad command line message' "$got" \
	"eval-candidates: --check must be pass or fail: maybe
run 'scripts/eval-candidates.sh -h' for usage"
"$script" -h >"$tmp/help.out" 2>&1 || fail 'help exited non-zero'
grep -q 'usage: scripts/eval-candidates.sh' "$tmp/help.out" ||
	fail 'help did not print the usage'

printf 'candidates table after the checks:\n%s\n' "$(<"$file")"
echo "eval-candidates_test: PASS"
