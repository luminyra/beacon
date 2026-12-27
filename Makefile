GO ?= go
export GOWORK := off

.PHONY: check build
check:
	@test -z "$$(gofmt -l cmd internal)"
	$(GO) mod tidy -diff
	$(GO) vet ./...
	$(GO) test -race ./...

build:
	$(GO) build -trimpath -o bin/beacon ./cmd/beacon
