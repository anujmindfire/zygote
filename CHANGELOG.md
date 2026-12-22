# Changelog

All notable changes to `zygote` will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).
Note: the recording format may introduce breaking changes prior to `v1.0.0`.

## [Unreleased]

### Added
- **CLI (`cmd/zyg`)**: Full `zyg` CLI with `record`, `replay`, `verify`, `steps`, `diff`, `fork`, `redact`, `inspect`, `gc`, `merge`, `split`, `mcp`, `--version` (ldflags-injected), `--verbose` (`log/slog`), and `--identity-file`.
- **Harness & Clients**: Stdio JSON-RPC 2.0 harness (`harness/`) with per-actor FIFO request queues for deadlock-free `SchedulerStrict` replay, plus Python (`clients/python`) and TypeScript (`clients/typescript`) clients with cross-language parity tests.
- **Bundles & Integrity**: Self-contained `.zip` bundles with BLAKE3-256 content addressing, optional Zstandard (`--compress`) object compression, detached Ed25519 signatures (`--sign`/`--verify-key`), age encryption (`--encrypt`/`--recipient`/`--passphrase`), and deduplicated multi-run corpus archives (`merge`/`split`).
- **Replay & Verification**: Exact replay with completeness verification, divergence taxonomy (`effect-mismatch`, `world-mismatch`, `step-mismatch`, `exhausted`, `missing-object`, `uninstrumented`), what-if effect substitution (`--substitute`), partial live continuation (`--until` + `--continue-live`), corpus runner (`zyg verify --corpus`) with expected-divergence approvals and PR-comment Markdown reports, and GitHub Action (`action.yml`).
- **Redaction & Privacy**: Policy-driven secret scanning, path exclusion, digest-only retention, fail-closed export (`internal/redact`), and post-processing via `zyg redact`.
- **Runtime Adapters**: `source/localdir` plus separate Go modules for `source/agentos`, `source/e2b`, `source/daytona`, and `source/oci`, each with `Fidelity` declarations and adapter conformance tests.
- **MCP Server**: Agent-facing MCP tools over stdio (`zyg mcp`).
- **Specification & Conformance**: `spec/v1/SPEC.md`, `spec/v1/schema.json`, and language-agnostic conformance suite (`spec/conformance/`).
- **Documentation Website (`apps/docs`)**: Production Docusaurus v3 site published at `https://mindfiredigital.github.io/zygote/` via native GitHub Actions Pages deployment (`release-docs.yml`).
- **CI & Security Automation**: GitHub Actions for `CI` (`bench`, `check`, `coverage`, `clients`, `release-dry-run`, `go mod tidy` drift check, air-gap replay, `govulncheck`), `DCO & Commit Lint`, `CodeQL Analysis`, `Release` (GoReleaser v2 gated on tests), `Release Docs`, and Dependabot across root and all adapter modules.

### Security
- Bounded zip entry count, per-entry size, total archive size, encrypted bundle size, and Zstandard decompression memory to defend against zip/zstd bombs.
- Replaced substring `".."` checks with segment-based zip path validation and confined `source/localdir` `Apply` with `os.OpenRoot` to prevent symlink escapes.
- Enforced required `trace.json` manifest, strict hex `objects/` names, valid step roots across nested steps, and Ed25519 signature verification prior to storing any objects.
- Added bounded default HTTP timeouts in `source/e2b` and `source/oci`, process-group isolation (`Setpgid`, `cmd.Cancel`, `WaitDelay`), `SECURITY.md` disclosure policy, trusted-input warnings for `--agent` (`sh -c`), and live-continuation alias/atomic-rename protection (`sameBundleTarget` + `exportContinueBundleSafely`) preventing input bundle overwrites via relative/absolute paths, symlinks, or hard links.

### Changed
- Aligned module path to `github.com/mindfiredigital/zygote`, Go version to `1.26.10`, and code licensing to MIT (`Copyright (c) 2026 Mindfire Digital LLP`; `spec/v1/` remains `CC-BY-4.0`) across root, all adapter modules, SDKs, `go.work`, and CI workflows.
- Moved `pkg/compress` and `pkg/redact` into `internal/` and removed local `replace => ../..` directives from adapter `go.mod` files.
- Replaced `sync.Pool` zstd handles with shared concurrent-safe encoder/decoder and eliminated O(n²) journal log copying during recording.
- Rewrote `README.md`, `CONTRIBUTING.md`, and `spec/v1/SPEC.md` to accurately reflect shipped CLI flags, exit codes (`0`–`3`), JSON error schemas, and `chunks` encoding.
