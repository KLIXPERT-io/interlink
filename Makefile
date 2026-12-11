GO ?= go

.PHONY: test lint fmt check

test:
	$(GO) test -race -count=1 ./...

lint:
	golangci-lint run ./...

fmt:
	gofmt -w .

check:
	@test -z "$$(gofmt -l .)" || (echo "gofmt needed:"; gofmt -l .; exit 1)
	$(GO) vet ./...
	$(MAKE) test
	$(MAKE) lint
