# Contributing to Zygote

Thank you for your interest in contributing to **Zygote**! This document provides guidelines and instructions for contributing to this project.

## Table of Contents

- [Code of Conduct](#code-of-conduct)
- [Getting Started](#getting-started)
- [Development Setup](#development-setup)
- [Project Structure](#project-structure)
- [How to Contribute](#how-to-contribute)
- [Pull Request Process](#pull-request-process)
- [Coding Standards](#coding-standards)
- [Testing](#testing)
- [Reporting Bugs](#reporting-bugs)
- [Suggesting Features](#suggesting-features)
- [Questions?](#questions)

---

## Code of Conduct

By participating in this project, you agree to abide by the [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md). Please be respectful and constructive in all interactions.

---

## Getting Started

1. Fork the repository on GitHub
2. Clone your fork locally:
   ```bash
   git clone https://github.com/YOUR_USERNAME/zygote.git
   cd zygote
   ```
3. Add the upstream remote:
   ```bash
   git remote add upstream https://github.com/mindfiredigital/zygote.git
   ```

---

## Development Setup

### Prerequisites

- **Go** (version 1.26.10 or higher; CI pins 1.26.12)
- **Git**
- **Python 3.12+** (optional, for Python SDK tests and packaging)
- **Node.js 20+** (optional, for TypeScript SDK and Docusaurus documentation site)
- **Docker** (optional, for container smoke tests and vulnerability checks)

### Installation

1. Download Go dependencies:
   ```bash
   go mod download
   ```

2. Install development tools:
   ```bash
   go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.9.0
   go install github.com/evilmartians/lefthook@latest
   ```

3. Install git hooks:
   ```bash
   lefthook install
   ```

4. Build the CLI binary:
   ```bash
   make build
   ./bin/zyg --help
   ```

5. Run verification checks:
   ```bash
   make lint
   make check
   go test -race -p 2 -count=1 ./...
   ```

---

## Project Structure

```text
zygote/
├── cmd/
│   ├── zyg/                # CLI application (record, replay, verify, diff, fork, gc, merge, split, redact, mcp)
│   ├── zygdemo/            # Standalone end-to-end demonstration binary
│   └── genconformance/     # Conformance test vector generator
├── vfs/                    # Content-addressed CoW virtual filesystem (BLAKE3 Merkle trees, CDC, diff, GC)
├── journal/                # Ordered effect log, streaming chunks, and deterministic multi-actor scheduler
├── trace/                  # Run recorder/replayer, live continuation, portable bundles, signing, encryption, merge/split
├── harness/                # Line-delimited JSON-RPC 2.0 stdio server and handlers
├── mcp/                    # 10-tool root-confined Model Context Protocol server (`zyg mcp`)
├── internal/
│   ├── redact/             # Fail-closed secret scanner, embedded rules, and policy engine
│   └── compress/           # Bounded Zstandard (zstd) compression utilities
├── source/
│   ├── localdir/           # Tier A local directory adapter
│   ├── agentos/            # Tier B AgentOS VM adapter (nested Go module)
│   ├── e2b/                # Tier B E2B sandbox adapter (nested Go module)
│   ├── daytona/            # Tier B Daytona sandbox adapter (nested Go module)
│   ├── oci/                # Tier B OCI container adapter (nested Go module)
│   └── conformance/        # Shared adapter conformance suite
├── clients/
│   ├── python/             # Zero-dependency Python SDK (`zygote-harness`)
│   ├── typescript/         # Zero-runtime-dependency TypeScript / Node.js SDK (`zygote-harness`)
│   └── test/               # Cross-language Go harness parity tests
├── spec/
│   ├── v1/                 # Normative format specification (CC-BY-4.0) and JSON Schema
│   └── conformance/        # Format and adapter conformance test suite
├── apps/
│   └── docs/               # Docusaurus v3 documentation website
├── examples/               # Sample GitHub Actions workflows and usage examples
├── scripts/                # Benchmark threshold gate (`check_bench.sh`), hooks, and action helpers
├── .github/
│   ├── ISSUE_TEMPLATE/     # Bug report and feature request templates
│   ├── workflows/          # CI, Release, Docs Pages, and CodeQL workflows
│   └── pull_request_template.md
├── .goreleaser.yaml        # Cross-platform binary release configuration
├── go.mod                  # Root Go module definition (`github.com/mindfiredigital/zygote`)
├── go.work                 # Multi-module Go workspace for local adapter development
└── LICENSE                 # MIT License
```

---

## How to Contribute

### Reporting Bugs

If you find a bug, please create an issue using the [bug report template](.github/ISSUE_TEMPLATE/bug_report.yml). Include:

- Clear description of the bug
- Steps to reproduce
- Expected vs actual behavior
- Environment details (OS, architecture, Go version, `zyg --version`)
- Command used and any relevant logs (use `zyg -v` for debug logs)

### Suggesting Features

Feature requests — especially new runtime adapters — are welcome! Please use the [feature request template](.github/ISSUE_TEMPLATE/feature_request.yml) and include:

- Clear description of the proposed feature
- Problem statement or use case
- Proposed CLI, SDK, or Go API design
- Consideration of backward compatibility

### Contributing Code

1. Create a new branch from `main` (or `development` if targeting an active release branch):
   ```bash
   git checkout main
   git pull upstream main
   git checkout -b feat/your-feature-name
   ```

2. Make your changes following the [coding standards](#coding-standards)

3. Add or update tests covering your changes

4. Verify formatting, linting, tests, coverage, conformance, and benchmarks:
   ```bash
   gofmt -l .
   make lint
   make check
   go test -race -p 2 -count=1 ./...
   make coverage
   make conformance
   make bench
   ```

5. Commit your changes using Conventional Commits with DCO sign-off (`-s`):
   ```bash
   git add .
   git commit -s -m "feat(trace): add support for custom bundle metadata"
   ```

6. Push to your fork:
   ```bash
   git push origin feat/your-feature-name
   ```

7. Open a Pull Request using the [PR template](.github/pull_request_template.md).

---

## Pull Request Process

1. Ensure the PR description clearly explains the changes and rationale.
2. Link any related issues (e.g., `Closes #42`).
3. Every non-merge commit must follow Conventional Commits and include a DCO `Signed-off-by` trailer (`git commit -s`).
4. All automated CI checks must pass (`lint`, `commit-lint`, `test`, `race`, `coverage >= 70%`, `conformance`, `bench`, `cross-os`, SDK tests, and `codeql`).
5. Update `apps/docs/docs/` if you change CLI flags, SDK APIs, or bundle behavior.
6. At least one maintainer must review and approve the PR before merging.

### PR Title Convention

Use the [Conventional Commits](https://www.conventionalcommits.org/) format:

- `feat:` - New features
- `fix:` - Bug fixes
- `docs:` - Documentation changes
- `refactor:` - Code refactoring
- `test:` - Adding or updating tests
- `perf:` - Performance improvements
- `chore:` - Maintenance tasks

---

## Coding Standards

### Go Code Style

- Follow [Effective Go](https://go.dev/doc/effective_go) guidelines.
- Format all Go code with `gofmt`:
  ```bash
  gofmt -w .
  ```
- Keep `make lint` (`go vet` + `golangci-lint` across root and all adapter modules) clean.
- Follow [Go Code Review Comments](https://go.dev/wiki/CodeReviewComments).

### Core Architectural Boundaries

- **Lean Core Dependencies:** Keep direct dependencies in the root `go.mod` minimal (budget: 15 direct modules; currently 7). New root dependencies require written justification in the PR.
- **Deterministic Content Addressing:** Any VFS tree encoding or manifest canonicalization must remain strictly deterministic across platforms and write orders.
- **Fail-Closed Security:** Secret redaction, archive bounds, path/symlink confinement, and signature verification must fail closed on invalid input or missing configuration.
- **Zero Credentials in Agent Environments or Logs:** Never leak `ZYG_IDENTITY_FILE`, `ZYG_PASSPHRASE_FILE`, `ZYG_PASSPHRASE`, or adapter tokens into child processes or error messages.
- **Context Cancellation:** Propagate `context.Context` across I/O, adapters, verification, GC, and subprocess lifecycles.

### Commit Messages & DCO

Follow [Conventional Commits](https://www.conventionalcommits.org/) and sign off every commit with [DCO](https://developercertificate.org/) (`git commit -s`):

```text
<type>(<optional-scope>): <subject>

<body>

Signed-off-by: Your Name <your.email@example.com>
```

Multi-scope syntax (e.g., `test(vfs,cli): ...`) is supported.

**Types:**

- `feat` - New feature
- `fix` - Bug fix
- `docs` - Documentation changes
- `style` - Code style changes (formatting, etc.)
- `refactor` - Code refactoring
- `perf` - Performance improvements
- `test` - Adding or updating tests
- `chore` - Maintenance tasks

**Example:**

```text
feat(adapters): add retry backoff to OCI archive reader

- Retry transient daemon socket errors with bounded backoff
- Add unit tests covering timeout and cancellation paths

Closes #19

Signed-off-by: Your Name <your.email@example.com>
```

---

## Testing

### Running Tests

Run all root tests with the race detector:
```bash
go test -race -p 2 -count=1 ./...
```

Run tests for a specific package:
```bash
go test -v -race ./vfs/test/...
go test -v -race ./trace/test/...
go test -v -race ./cmd/zyg/test/...
```

Run all four nested adapter modules:
```bash
for m in source/agentos source/e2b source/daytona source/oci; do
  (cd "$m" && go test -race -count=1 ./...)
done
```

Run coverage (`>= 70%`), conformance, and performance benchmarks:
```bash
make coverage
make conformance
make bench
```

Run Python SDK, TypeScript SDK, and cross-language parity tests:
```bash
PYTHONPATH=clients/python python3 -m unittest discover -s clients/python/tests -v
(cd clients/typescript && npm ci && npm run build && npm test)
go test -v -race -count=1 ./clients/test/...
```

Run documentation checks (`apps/docs/`):
```bash
cd apps/docs && npm ci && npm run typecheck && npm run build
```

### Writing Tests

- Place package tests in their corresponding `test/` directory (e.g., `vfs/test/`, `trace/test/`, `cmd/zyg/test/`).
- Use table-driven tests for comprehensive positive, negative, and boundary coverage.
- Verify both success and fail-closed error paths.
- Ensure all concurrent tests pass cleanly under `-race`.

---

## Reporting Bugs

Found a bug? Please help us fix it by:

1. Searching existing issues to avoid duplicates.
2. Creating a new issue using the [bug report template](.github/ISSUE_TEMPLATE/bug_report.yml).
3. Providing reproducible steps, error logs, and environment details.

---

## Suggesting Features

Have an idea for Zygote? We'd love to hear it:

1. Check existing feature requests and issues.
2. Open an issue using the [feature request template](.github/ISSUE_TEMPLATE/feature_request.yml).
3. Clearly explain the problem and your proposed design.

---

## Questions?

If you have questions about contributing or need guidance:

- Open an issue on [GitHub](https://github.com/mindfiredigital/zygote/issues)
- Reach out to the maintainers

Thank you for contributing to Zygote! 🚀
