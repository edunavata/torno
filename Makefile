# Same checks as CI. Run before every commit.
# One target per check, so a CI job can run a single check on its own and the
# jobs of .github/workflows/ci.yml stay in sync with this list.
.PHONY: check fmt fmt-check vet build darwin-check test shellcheck

SHELL_SCRIPTS := $(wildcard scripts/*.sh eval/tasks/dev/*/verify.sh eval/tasks/heldout/*/verify.sh)

check: shellcheck fmt-check vet build darwin-check test

fmt-check:
	@test -z "$$(gofmt -l .)" || (echo "Unformatted files (run make fmt):"; gofmt -l .; exit 1)

vet:
	go vet ./...

build:
	go build ./...

darwin-check:
	GOOS=darwin go build ./...

test:
	go test -race ./...

# Skipped when shellcheck is not installed, so local runs do not break.
shellcheck:
	@if command -v shellcheck >/dev/null 2>&1; then \
		shellcheck $(SHELL_SCRIPTS); \
	else \
		echo "shellcheck not installed: skipping $(words $(SHELL_SCRIPTS)) shell scripts"; \
	fi

fmt:
	gofmt -w .
