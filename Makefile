GO ?= go
export GOWORK := off

.PHONY: check build
check:
	@files="$$(gofmt -l cmd internal)" || exit 1; \
	test -z "$$files" || { echo "Run gofmt on:"; echo "$$files"; exit 1; }
	$(GO) mod tidy -diff
	$(GO) vet ./...
	$(GO) test -race ./...

build:
	$(GO) build -trimpath -o bin/beacon ./cmd/beacon
