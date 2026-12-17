---
id: index
title: CLI Reference
sidebar_label: CLI Reference
slug: /cli
---

# CLI Reference (`zyg`)

All Zygote CLI operations are exposed through the single static `zyg` binary.

## Global Flags & Environment Variables

| Flag / Variable | Default | Description |
|---|---|---|
| `--identity-file <path>` / `ZYG_IDENTITY_FILE` | `""` | `age` X25519 identity file for decrypting bundles |
| `ZYG_PASSPHRASE_FILE` / `ZYG_PASSPHRASE` | `""` | Passphrase file (preferred, mode `0600`) or string for `age` encryption/decryption |
| `-v`, `--verbose` | `false` | Structured `log/slog` debug logs on `stderr` (never pollutes `stdout`) |
| `--version` | — | Print `zyg` version, commit, and build timestamp |
| `-h`, `--help` | — | Print help for any command |

## Exit Codes

| Exit Code | Meaning |
|---|---|
| `0` | Success (exact match, valid bundle, approved corpus, or completed command) |
| `1` | Unapproved divergence detected (`replay`, `verify --corpus`) |
| `2` | Invalid, corrupt, undecryptable, or signature-failed bundle/archive (or empty corpus / out-of-range `--until`) |
| `3` | CLI usage error, missing flag, agent failure/timeout, harness protocol error, redaction failure, or I/O error |

---

## `zyg record`

Record an agent run into a portable, content-addressed bundle. `--agent` executes via `sh -c` with working directory `--dir` (use an absolute path for agents outside `--dir`).

```bash
zyg record --dir ./workspace --agent "python3 $(pwd)/agents/agent.py" -o run.zip \
  [--auto-step] [--compress] [--sign --key signing.key] \
  [--encrypt --recipient <pubkey> | --recipients-file <file> | --passphrase]
```

| Flag | Default | Description |
|---|---|---|
| `--agent <cmd>` | *(required)* | Trusted agent command executed via `sh -c` (working directory is `--dir`) |
| `--dir <path>` | `"."` | Workspace directory to record as step `0` (`init`) |
| `-o`, `--out <file>` | `"run.zip"` | Output bundle file |
| `--auto-step` | `false` | Derive steps automatically from `tool:*` effects |
| `--compress` | `false` | Enable Zstandard (`zstd`) compression for bundle objects |
| `--sign`, `--key <file>` | `false` / `""` | Sign bundle with raw Ed25519 private key (32-byte seed or 64-byte key) |
| `--encrypt`, `--recipient`, `--recipients-file`, `--passphrase` | `false` / `""` | Encrypt bundle with `age` |

---

## `zyg replay`

Replay an agent run offline, optionally substituting one effect (`--substitute`) or continuing live (`--until` + `--continue-live`).

```bash
zyg replay <run.zip> --agent "python3 $(pwd)/agents/agent.py" \
  [--json] [--verify-key signing.pub] [--substitute <seq>=<file>] \
  [--until <K> --continue-live -o continued.zip --policy .zygote/redact.yaml]
```

| Flag | Default | Description |
|---|---|---|
| `--agent <cmd>` | *(required)* | Trusted agent command executed via `sh -c` (in caller's `cwd`) |
| `--json` | `false` | Machine-readable JSON (`match`, `diverged`, `continued`, `error`) |
| `--verify-key <file>` | `""` | Raw 32-byte Ed25519 public key to verify bundle signature |
| `--substitute <seq>=<file>` | `""` | In-memory what-if effect substitution |
| `--until <K>` | `-1` | Replay steps `0..K` before switching to live mode (requires `--continue-live`) |
| `--continue-live` | `false` | Write a new continued bundle (requires `--until` and `-o`) |
| `-o`, `--out <file>` | `""` | Output bundle path for `--continue-live` (must differ from input) |
| `--policy <file>` | `".zygote/redact.yaml"` | Redaction policy for `--continue-live` |
| `--encrypt`, `--recipient`, `--recipients-file`, `--passphrase` | `false` / `""` | Encrypt `--continue-live` output with `age` |

---

## `zyg verify`

Verify a single bundle's integrity/signature, or replay a corpus directory / merged multi-run archive.

```bash
zyg verify <run.zip> [--verify-key signing.pub] [--json]
zyg verify --corpus <dir|file> --agent "python3 $(pwd)/agents/agent.py" \
  [--approvals <file>] [--approve <rec> --reason "<text>"] \
  [--json] [--markdown report.md] [--timeout 5m] [-j 8] [--verify-key signing.pub]
```

---

## `zyg inspect`, `zyg steps`, `zyg diff`, `zyg fork`

```bash
# Inspect metadata and/or recorded effects (human-readable stdout)
zyg inspect <run.zip> [--meta] [--effects] [--verify-key signing.pub]

# List recorded steps
zyg steps <run.zip>

# Show file-level diff (+, ~, -) between two steps
zyg diff <run.zip> <stepA> <stepB>

# Materialize a recorded step into a local directory
zyg fork <run.zip> <step> --into <dir>
```

---

## `zyg merge`, `zyg split`, `zyg redact`

```bash
# Combine >=2 bundles/archives into one deduplicated multi-run archive
zyg merge -o corpus.zip run1.zip run2.zip [--force] [--encrypt ...]

# Extract runs from a multi-run archive back into single-run bundles
zyg split corpus.zip -o ./out-dir [--run <name>] [--force] [--encrypt ...]

# Post-process an existing bundle through a redaction policy
zyg redact raw.zip --policy .zygote/redact.yaml -o clean.zip [--compress] [--sign --key signing.key] [--encrypt ...]
```

---

## `zyg gc`, `zyg mcp`, `zyg completion`, `zyg help`

```bash
# Garbage-collect unreferenced objects in a vfs.DiskStore directory (not .zip bundles)
zyg gc --store .zygote/store --keep <hash1>,<hash2> [--grace-period 5m] [--dry-run]

# Serve the 10 confined MCP tools over stdio
zyg mcp --root .

# Generate shell completions (bash, zsh, fish, powershell) and help
zyg completion bash
zyg help replay
```
