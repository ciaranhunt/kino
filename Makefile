GO ?= go

.PHONY: test fmt check run

test:
	$(GO) test ./...

fmt:
	$(GO) fmt ./...

check:
	@test -z "$$($(GO) fmt ./...)"
	$(GO) vet ./...
	$(GO) test ./...

run:
	$(GO) run ./cmd/kino
