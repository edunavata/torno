# Same checks as CI. Run before every commit.
.PHONY: check fmt

check:
	@test -z "$$(gofmt -l .)" || (echo "Unformatted files (run make fmt):"; gofmt -l .; exit 1)
	go vet ./...
	go build ./...
	go test -race ./...

fmt:
	gofmt -w .
