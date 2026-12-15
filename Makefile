.PHONY: all build fmt test test-unit test-e2e coverage lint vuln hooks clean conformance check bench

MIN_COVERAGE ?= 70
COVER_PKGS := ./cmd/zyg,./harness,./internal/compress,./internal/redact,./journal,./mcp,./source/localdir,./trace,./vfs

all: check build

build:
	@echo "==> Building zyg CLI..."
	@go build -o bin/zyg ./cmd/zyg

fmt:
	@echo "==> Formatting Go files..."
	@gofmt -w .

test:
	@echo "==> Running tests..."
	@go test -v -race -cover ./...
	@echo "==> Running adapter tests..."
	@(cd source/agentos && go test -v -race .)
	@(cd source/e2b && go test -v -race .)
	@(cd source/daytona && go test -v -race .)
	@(cd source/oci && go test -v -race .)

test-unit:
	@echo "==> Running fast unit tests..."
	@go test -race -cover ./cmd/zyg ./harness/... ./journal/... ./mcp/... ./internal/... ./source/... ./trace/... ./vfs/...

test-e2e:
	@echo "==> Running CLI, client & conformance integration tests..."
	@go test -v -race ./cmd/zyg/test/... ./clients/test/... ./spec/conformance/...

coverage:
	@echo "==> Checking aggregate statement coverage (threshold: $(MIN_COVERAGE)%)..."
	@go test -coverprofile=coverage.out -coverpkg=$(COVER_PKGS) ./cmd/zyg ./harness/... ./internal/... ./journal/... ./mcp/... ./source/localdir/... ./trace/... ./vfs/...
	@total=$$(go tool cover -func=coverage.out | awk '/^total:/ {gsub(/%/, "", $$3); print $$3}'); \
	rm -f coverage.out; \
	echo "Total statement coverage: $${total}% (minimum: $(MIN_COVERAGE)%)"; \
	awk -v cov="$$total" -v min="$(MIN_COVERAGE)" 'BEGIN { if (cov + 0 < min + 0) { exit 1 } }'

LINT_V1_ARGS := --no-config --exclude-use-default=false -E govet,errcheck,staticcheck,ineffassign,gosec,gocritic,revive,bodyclose,noctx,dupl,unparam

lint:
	@echo "==> Running go vet & golangci-lint (root + adapter modules)..."
	@go vet ./...
	@if golangci-lint --version | grep -Eq 'version v?2\.'; then \
		golangci-lint run; \
	else \
		golangci-lint run $(LINT_V1_ARGS); \
	fi
	@for d in source/agentos source/e2b source/daytona source/oci; do \
		echo "==> Vetting & linting $$d..."; \
		if golangci-lint --version | grep -Eq 'version v?2\.'; then \
			(cd "$$d" && go vet . && golangci-lint run) || exit 1; \
		else \
			(cd "$$d" && go vet . && golangci-lint run $(LINT_V1_ARGS)) || exit 1; \
		fi; \
	done

vuln:
	@echo "==> Running govulncheck..."
	@govulncheck ./...

hooks:
	@echo "==> Installing git hooks via lefthook..."
	@lefthook install

bench:
	@echo "==> Running bundle import benchmark (NFR-1.7)..."
	@go test -run '^$$' -bench BenchmarkImportBundle100k -benchtime=3x ./trace/test

clean:
	@echo "==> Cleaning..."
	@rm -rf bin/ coverage.out
	@go clean

conformance:
	@echo "==> Running format and conformance test suite..."
	@go test -v -race ./spec/conformance/...

check: lint test
	@echo "==> Running TTFV walkthrough..."
	@bash scripts/ttfv_test.sh
	@echo "==> All checks passed!"
