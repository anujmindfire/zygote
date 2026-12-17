---
id: index
title: Contributing
sidebar_label: Contributing
slug: /contributing
---

# Contributing

Thank you for your interest in contributing to **Zygote**! We welcome contributions from the community and value every contributor, whether you are fixing a bug, adding a runtime adapter, extending conformance vectors, improving documentation, or reporting an issue.

## Code of Conduct

We are committed to providing a welcoming and inclusive experience for everyone, and we expect all contributors to be respectful and constructive in all interactions.

### Expected Behavior

- Be respectful and considerate toward other people
- Welcome newcomers and help them get started
- Focus on what is best not just for us as individuals, but for the overall community
- Show empathy and kindness toward other community members

### Unacceptable Behavior

- Harassment, discrimination, or offensive comments
- Personal attacks or trolling
- Public or private harassment
- Publishing others' private information without their explicit permission

### Reporting Issues

If you experience or witness unacceptable behavior, please report it by opening an issue in the [Zygote repository](https://github.com/mindfire-test/zygote/issues). All reports will be reviewed and investigated promptly and fairly.

## Getting Started

### 1. Fork the Repository

Fork the [Zygote repository](https://github.com/mindfire-test/zygote) on GitHub.

### 2. Clone Your Fork

```bash
git clone https://github.com/YOUR_USERNAME/zygote.git
cd zygote
```

### 3. Prerequisites

- **Go:** `1.26.10+` (`1.26.12` in CI and Docker)
- **Python:** `3.12+` (for Python SDK tests and packaging)
- **Node.js:** `20+` (for TypeScript SDK and `apps/docs/` documentation site)
- **Optional:** Docker (container smoke tests and vulnerability checks), `lefthook` (Git hooks)

### 4. Set Up Git Hooks (Optional)

```bash
lefthook install
```

This runs `gofmt`, `go vet`, `golangci-lint`, and Conventional Commit + DCO validation automatically on commit.

## Running Tests & Checks

```bash
# Format, build, vet, and lint (root + adapter modules)
gofmt -l .
go build ./...
go vet ./...
make lint

# Core test suites, race detector, coverage (>= 70%), conformance, and benchmarks
make check
go test -race -p 2 -count=1 ./...
make coverage
make conformance
make bench
```

### Adapter Modules

```bash
for m in source/agentos source/e2b source/daytona source/oci; do
  (cd "$m" && go test -race -count=1 ./...)
done
```

### SDKs & Cross-Language Parity

```bash
PYTHONPATH=clients/python python3 -m unittest discover -s clients/python/tests -v
(cd clients/typescript && npm ci && npm run build && npm test)
go test -v -race -count=1 ./clients/test/...
```

### Fuzzing

```bash
go test -fuzz=FuzzDecodeTree -fuzztime=30s ./vfs/test
go test -fuzz=FuzzServerFrames -fuzztime=30s ./harness/test
go test -fuzz=FuzzImportZip -fuzztime=30s ./trace/test
go test -fuzz=FuzzRecordingJSON -fuzztime=30s ./trace/test
```

### Documentation (`apps/docs/`)

```bash
cd apps/docs
npm ci
npm run start       # Local dev server
npm run typecheck   # Strict TypeScript check
npm run build       # Production static build
npm run serve       # Preview production build
```

## Submitting a Pull Request

1. **Create a feature branch** from `development`:

```bash
git switch development
git pull --ff-only origin development
git switch -c feat/my-change
```

2. **Follow Conventional Commits and DCO sign-off:**
   - Commit messages must follow `<type>(<optional-scope>): <description>` (for example, `fix(trace): handle empty archive` or `test(vfs,cli): add regression coverage`).
   - Sign off every commit with `git commit -s` (`Signed-off-by` trailer).

3. **Keep pull requests focused:**
   - Include unit or regression tests for all behavioral changes.
   - Ensure `make check`, `make lint`, `make coverage`, and `make conformance` pass locally.
   - Update relevant documentation in `apps/docs/docs/` when changing CLI flags, SDKs, or specifications.

## License

By contributing to Zygote, you agree that your contributions will be licensed under the [MIT License](https://github.com/mindfire-test/zygote/blob/main/LICENSE).
