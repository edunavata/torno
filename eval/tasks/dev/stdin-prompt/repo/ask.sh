#!/usr/bin/env bash
# Runs the pre-flight command and asks the operator whether to continue.
set -u

bash preflight.sh

printf 'Continue? [y/N] '
read -r answer || true

case "$answer" in
	y | Y) printf 'continuing\n' ;;
	*) printf 'aborted\n' ;;
esac
