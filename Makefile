.DEFAULT_GOAL := check

.PHONY: check fmt test test-verbose race vet build build-cli sample fuzz bench test-extended

GO ?= go
GOOS ?= $(shell $(GO) env GOOS)
GOARCH ?= $(shell $(GO) env GOARCH)
DIST ?= dist
FUZZ_PACKAGE ?= ./internal/executor
FUZZ_TARGET ?= FuzzRun
FUZZTIME ?= 30s
BENCHTIME ?= 1s
COUNT ?= 100000

EXEEXT :=
ifeq ($(GOOS),windows)
EXEEXT := .exe
endif

BINARY ?= $(DIST)/clinq-$(GOOS)-$(GOARCH)$(EXEEXT)

check: test vet build

sample:
	$(GO) run ./sample -count "$(COUNT)"

fmt:
	$(GO) fmt ./...

test:
	$(GO) test ./... -count=1

test-verbose:
	$(GO) test ./... -v -count=1

race:
	$(GO) test -race ./... -count=1

fuzz:
	$(GO) test $(FUZZ_PACKAGE) -run='^$$' -fuzz='^$(FUZZ_TARGET)$$' -fuzztime=$(FUZZTIME)

bench:
	$(GO) test ./... -run='^$$' -bench=. -benchmem -benchtime=$(BENCHTIME)

test-extended: test-verbose fuzz bench

vet:
	$(GO) vet ./...

build:
	$(GO) build ./...

build-cli:
	mkdir -p "$(dir $(BINARY))"
	GOOS=$(GOOS) GOARCH=$(GOARCH) $(GO) build -o "$(BINARY)" ./cmd/clinq
