#!/usr/bin/env bash
# Hidden checks for the stdin-prompt scenario.
# Runs in the directory that holds the candidate's scripts.
set -euo pipefail

# 1. A piped "y" reaches the prompt and the pre-flight command still runs.
out=$(printf 'y\n' | bash ask.sh)
case "$out" in
*"preflight: check"*) : ;;
*)
	echo "the pre-flight command did not run:"
	echo "$out"
	exit 1
	;;
esac
case "$out" in
*continuing*) : ;;
*)
	echo "the prompt did not read the piped answer:"
	echo "$out"
	exit 1
	;;
esac
case "$out" in
*aborted*)
	echo "the script aborted on the answer y:"
	echo "$out"
	exit 1
	;;
esac

# 2. "n" aborts.
out=$(printf 'n\n' | bash ask.sh)
case "$out" in
*aborted*) : ;;
*)
	echo "the script did not abort on the answer n:"
	echo "$out"
	exit 1
	;;
esac

# 3. An empty stdin aborts instead of hanging.
out=$(bash ask.sh </dev/null)
case "$out" in
*aborted*) : ;;
*)
	echo "an empty stdin did not abort:"
	echo "$out"
	exit 1
	;;
esac

# 4. An answer redirected from a file works too.
tmp=$(mktemp)
printf 'Y\n' >"$tmp"
out=$(bash ask.sh <"$tmp")
rm -f "$tmp"
case "$out" in
*continuing*) : ;;
*)
	echo "the prompt did not read the answer from a file:"
	echo "$out"
	exit 1
	;;
esac

echo "stdin-prompt: ok"
