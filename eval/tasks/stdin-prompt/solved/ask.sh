#!/usr/bin/env bash
# Runs the pre-flight command and asks the operator whether to continue.
set -u

# The pre-flight command drains standard input; give it its own so the
# operator's answer is still there for the prompt below.
bash preflight.sh </dev/null

printf 'Continue? [y/N] '
read -r answer || true

case "$answer" in
	y | Y) printf 'continuing\n' ;;
	*) printf 'aborted\n' ;;
esac
