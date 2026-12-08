#!/usr/bin/env bash
# Hidden checks for the multi-file-rename scenario.
# Runs in the directory that holds the candidate's module.
set -euo pipefail

# Every package must compile with the new name.
go build ./...

# The new name must be defined in the config package.
if ! grep -qE '^type Options ' internal/config/config.go; then
	echo "internal/config/config.go does not define type Options"
	exit 1
fi

# Every other package must use the new name.
for pkg in internal/client internal/store internal/cache; do
	if ! grep -q 'config\.Options' "$pkg"/*.go; then
		echo "$pkg does not use config.Options"
		exit 1
	fi
done

# The old name must be gone everywhere, README included.
if grep -rn 'ClientOptions' .; then
	echo "ClientOptions is still mentioned"
	exit 1
fi

echo "multi-file-rename: ok"
