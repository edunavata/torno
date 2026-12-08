#!/usr/bin/env bash
# Pre-flight command: prints a marker and drains standard input.
set -u

printf 'preflight: check\n'
while IFS= read -r line; do
	printf 'preflight: %s\n' "$line"
done
