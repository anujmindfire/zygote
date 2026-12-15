.PHONY: all build fmt test test-unit test-e2e lint vuln hooks clean check bench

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

lint:
	@echo "==> Running golangci-lint..."
	@golangci-lint run 2>/dev/null || golangci-lint run --no-config --exclude-use-default=false -E govet,errcheck,staticcheck,ineffassign,gosec,gocritic,revive,bodyclose,noctx,dupl,unparam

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
	@rm -rf bin/
	@go clean

conformance:
	@echo "==> Running format and conformance test suite..."
	@go test -v -race ./spec/conformance/...

check: lint test conformance
	@echo "==> Running TTFV walkthrough..."
	@bash scripts/ttfv_test.sh
	@echo "==> All checks passed!"
