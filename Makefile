# Same checks as CI. Run before every commit.
.PHONY: check fmt shellcheck

SHELL_SCRIPTS := $(wildcard scripts/*.sh eval/tasks/*/verify.sh)

check: shellcheck
	@test -z "$$(gofmt -l .)" || (echo "Unformatted files (run make fmt):"; gofmt -l .; exit 1)
	go vet ./...
	go build ./...
	GOOS=windows go build ./...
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
