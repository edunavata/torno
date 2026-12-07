#!/usr/bin/env bash
# Summarise an eval run in progress from the stderr log of torno-eval (the file
# its stderr was redirected to): how many runs finished of the total, and per
# model the pass and fail counts and the cost. Usage:
#   scripts/eval-status.sh [-f] LOG
# With -f the summary is reprinted every 10s until the run writes its final
# "total cost:" line.
set -euo pipefail

# usage prints the command line of the script to stdout.
usage() {
	cat <<'EOF'
usage: scripts/eval-status.sh [-f] LOG
  LOG    stderr log of a torno-eval run (its stderr redirected to a file)
  -f     reprint the summary every 10s until the run writes its final
         "total cost:" line

Print the runs a torno-eval run finished of the total, and per model the pass
and fail counts and the cost, from the log's progress lines. Heartbeats, the
forwarded -v lines and the final table are ignored.
A bad command line prints one "eval-status: <problem>" line and
"run 'scripts/eval-status.sh -h' for usage" to stderr, and exits 64.
EOF
}

# die <problem> prints the problem and the usage hint to stderr and exits 64
# (EX_USAGE, the code torno itself returns for a bad command line).
die() {
	echo "eval-status: $1" >&2
	echo "run 'scripts/eval-status.sh -h' for usage" >&2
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

follow=0
log=
for arg in "$@"; do
	case $arg in
	-f)
		follow=1
		;;
	-*)
		die "unknown option: $arg"
		;;
	*)
		[ -z "$log" ] || die "unexpected argument: $arg"
		log=$arg
		;;
	esac
done
[ -n "$log" ] || die "missing LOG"
[ -f "$log" ] || {
	echo "eval-status: no such log: $log" >&2
	exit 1
}

# summary prints the summary of the log: the banner gives the total runs, a
# "[i/N] scenario model: PASS|FAIL|cancelled ..." progress line gives one
# finished run. A cancelled run counts as done but neither as pass nor as fail,
# while its cost is kept, the way the harness' own table does; a failed run and
# every cost are what the run really spent. Lines without a verdict (heartbeats,
# forwarded -v lines) are ignored. Models come out sorted by name.
summary() {
	awk '
	/^torno-eval: / && / = [0-9]+ runs/ {
		for (i = 1; i < NF; i++) {
			if ($i == "=" && $(i + 1) ~ /^[0-9]+$/) {
				total = $(i + 1)
				break
			}
		}
	}

	/^\[[0-9]+\/[0-9]+\] / && $3 ~ /:$/ {
		verdict = $4
		if (verdict != "PASS" && verdict != "FAIL" && verdict != "cancelled") {
			next
		}
		model = $3
		sub(/:$/, "", model)
		done++
		if (verdict == "PASS") {
			pass[model]++
		} else if (verdict == "FAIL") {
			fail[model]++
		}
		for (i = 5; i <= NF; i++) {
			if ($i ~ /^\$[0-9]+\.[0-9]+$/) {
				cost[model] += substr($i, 2)
				break
			}
		}
		seen[model] = 1
	}

	END {
		n = 0
		for (m in seen) {
			models[++n] = m
		}
		for (i = 2; i <= n; i++) {
			v = models[i]
			for (j = i - 1; j >= 1 && models[j] > v; j--) {
				models[j + 1] = models[j]
			}
			models[j + 1] = v
		}

		if (total > 0) {
			printf "done %d/%d runs (%d left)\n", done, total, total - done
		} else {
			printf "done %d runs\n", done
		}

		printf "%-32s  %5s  %5s  %8s\n", "model", "pass", "fail", "cost"
		passes = 0
		fails = 0
		costs = 0
		for (i = 1; i <= n; i++) {
			m = models[i]
			p = pass[m] + 0
			f = fail[m] + 0
			c = cost[m] + 0
			printf "%-32s  %5d  %5d  %8s\n", m, p, f, sprintf("$%.3f", c)
			passes += p
			fails += f
			costs += c
		}
		printf "%-32s  %5d  %5d  %8s\n", "TOTAL", passes, fails, sprintf("$%.3f", costs)
	}
	' "$log"
}

if [ "$follow" -eq 0 ]; then
	summary
	exit 0
fi

while :; do
	summary
	if grep -q '^total cost: ' "$log"; then
		exit 0
	fi
	sleep 10
	if [ -t 1 ]; then
		clear
	fi
done
