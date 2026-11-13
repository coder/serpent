SHELL = /bin/bash
.ONESHELL:

GOLANGCI_LINT_VERSION ?= v2.15.0
GOVULNCHECK_VERSION ?= v1.9.0

.PHONY: lint
lint:
	go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION) run ./...

.PHONY: vuln
vuln:
	go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

.PHONY: test
test:
	go test -timeout=3m -race ./...

CODER_DIR ?= ../coder
COMPAT_FLAGS ?=

# compat-coder runs compat/coder against a coder/coder checkout through a
# temporary go.work, so neither module's go.mod changes.
.PHONY: compat-coder
compat-coder:
	work=$$(mktemp -d)
	trap 'rm -rf "$$work"' EXIT
	printf 'go %s\nuse (\n\t%s\n\t%s\n\t%s\n)\n' "$$(go env GOVERSION | sed 's/^go//')" \
		"$(abspath $(CODER_DIR))" "$(CURDIR)" "$(CURDIR)/compat/coder" > "$$work/go.work"
	cd compat/coder
	GOWORK="$$work/go.work" CODER_DIR="$(abspath $(CODER_DIR))" go test -count=1 ./... $(COMPAT_FLAGS)
