TOOL := go tool -modfile=tools/go.mod

.PHONY: fmt fmt-check lint test golden vuln check hooks

fmt:
	$(TOOL) golangci-lint fmt

fmt-check:
	@out="$$($(TOOL) golangci-lint fmt --diff)"; \
	if [ -n "$$out" ]; then echo "$$out"; echo "run 'make fmt'"; exit 1; fi

lint:
	$(TOOL) golangci-lint run

test:
	go test -race ./...

golden:
	go test ./... -update

vuln:
	$(TOOL) govulncheck ./...

check: fmt-check lint test vuln

hooks:
	git config core.hooksPath .githooks
	@echo "pre-commit hook installed (.githooks/pre-commit)"
