---
id: index
title: Contributing
sidebar_label: Contributing
slug: /contributing
---

# Contributing

Thanks for taking the time to contribute to **Zygote**! Whether you're fixing a bug, adding a runtime adapter, expanding conformance tests, or improving the docs, we're glad to have your help.

## Code of Conduct

We want everyone to feel welcome and supported here. Please keep all discussions respectful, constructive, and focused on what's best for the community.

### Expected Behavior

- Be respectful and considerate toward other contributors
- Help newcomers get started
- Give and accept constructive feedback gracefully

### Unacceptable Behavior

- Harassment, discrimination, or offensive remarks
- Personal attacks or trolling
- Sharing someone else's private information without permission

### Reporting Issues

If you experience or witness unacceptable behavior, please report it in the [Zygote repository](https://github.com/mindfiredigital/zygote/issues). Every report is reviewed promptly and fairly.

## Getting Started

### 1. Fork and Clone

Fork the [Zygote repository](https://github.com/mindfiredigital/zygote) on GitHub, then clone your fork:

```bash
git clone https://github.com/YOUR_USERNAME/zygote.git
cd zygote
```

### 2. Prerequisites

- **Go:** `1.26.10+` (`1.26.12` in CI and Docker)
- **Python:** `3.12+` (for Python SDK tests and packaging)
- **Node.js:** `20+` (for TypeScript SDK and `apps/docs/`)
- **Optional:** Docker (container smoke tests and vulnerability checks), `lefthook` (Git hooks)

### 3. Enable Local Git Hooks (Optional)

```bash
lefthook install
```

This runs `gofmt`, `go vet`, `golangci-lint`, and Conventional Commit + DCO checks automatically when you commit.

## Running Tests Locally

```bash
# Format, build, vet, and lint (root + all 4 adapters)
gofmt -l .
go build ./...
go vet ./...
make lint

# Core tests, race detector, coverage (>= 70%), conformance, and benchmarks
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
npm run typecheck   # TypeScript check
npm run build       # Production static build
npm run serve       # Preview production build
```

## Submitting a Pull Request

1. **Branch from `development`:**

```bash
git switch development
git pull --ff-only origin development
git switch -c feat/my-change
```

2. **Use Conventional Commits with DCO sign-off:**
   - Format commit titles as `<type>(<optional-scope>): <description>` (for example, `fix(trace): handle empty archive` or `test(vfs,cli): add regression test`).
   - Sign off every commit with `git commit -s`.

3. **Keep PRs focused:**
   - Add unit or regression tests for behavioral changes.
   - Make sure `make check`, `make lint`, `make coverage`, and `make conformance` pass.
   - Update `apps/docs/docs/` if you change CLI flags, SDK APIs, or bundle formats.

## License

By contributing to Zygote, you agree that your contributions will be licensed under the [MIT License](https://github.com/mindfiredigital/zygote/blob/main/LICENSE).
