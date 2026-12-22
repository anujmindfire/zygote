---
id: index
title: CLI Reference
sidebar_label: CLI Reference
slug: /cli
---

# CLI Reference (`zyg`)

Every command in the `zyg` CLI, its flags, and its exit codes in one place.

## Global Flags & Environment Variables

| Flag / Env Var | Default | What it does |
|---|---|---|
| `--identity-file <path>` / `ZYG_IDENTITY_FILE` | `""` | `age` X25519 identity file for decrypting bundles |
| `ZYG_PASSPHRASE_FILE` / `ZYG_PASSPHRASE` | `""` | Passphrase file (recommended, mode `0600`) or string for `age` encryption/decryption |
| `-v`, `--verbose` | `false` | Print structured debug logs to `stderr` (keeps `stdout` clean) |
| `--version` | — | Show `zyg` version, commit, and build timestamp |
| `-h`, `--help` | — | Show help for any command |

## Exit Codes

| Exit Code | Meaning |
|---|---|
| `0` | Success (exact match, valid bundle, approved corpus, or command succeeded) |
| `1` | Divergence detected (`world-mismatch`, `effect-mismatch`, `step-mismatch`, `exhausted`) or unapproved corpus divergence |
| `2` | Invalid, corrupt, undecryptable, or signature-failed bundle, empty corpus, or out-of-range `--until` step |
| `3` | CLI usage error, agent crash/non-zero exit, harness protocol error, redaction block, or output-aliases-input rejection |

## `zyg record`

Record an agent run into a portable `.zip` bundle.

```bash
zyg record --dir <dir> --agent "<cmd>" -o <run.zip> [flags]
```

| Flag | Default | Description |
|---|---|---|
| `--dir <path>` | `.` | Starting workspace directory (loaded as step `0` `init`) |
| `--agent <cmd>` | *(required)* | Agent command executed via `sh -c` with working directory set to `--dir` |
| `-o`, `--out <file>` | `run.zip` | Output bundle path |
| `--policy <path>` | `<dir>/.zygote/redact.yaml` | Secret redaction policy file (fail-closed) |
| `--auto-step` | `false` | Automatically derive steps from tool effects (`tool:*`) |
| `--compress` | `false` | Compress objects with Zstandard (`zstd`) |
| `--sign` | `false` | Sign the bundle manifest with Ed25519 |
| `--key <path>` | `""` | Raw Ed25519 private key (32-byte seed or 64-byte key) |
| `--encrypt` | `false` | Encrypt the output bundle with `age` |
| `--recipient <pubkey>` | `[]` | One or more `age` X25519 public keys |
| `--passphrase` | `false` | Encrypt with a passphrase (`ZYG_PASSPHRASE_FILE` / `ZYG_PASSPHRASE`) |

## `zyg replay`

Replay a recorded bundle deterministically, substitute a single effect (`--substitute`), or branch into live recording (`--until` + `--continue-live`).

```bash
zyg replay <run.zip> --agent "<cmd>" [flags]
```

| Flag | Default | Description |
|---|---|---|
| `--agent <cmd>` | *(required)* | Agent command executed in your current working directory |
| `--json` | `false` | Output machine-readable JSON |
| `--verify-key <path>` | `""` | Verify detached Ed25519 signature before replaying |
| `--substitute <seq=file>` | `""` | Replace effect sequence `<seq>` in memory with `<file>` bytes |
| `--until <step>` | `-1` | Step index where live continuation starts (requires `--continue-live` and `-o`) |
| `--continue-live` | `false` | Replay steps `0..K`, then switch to live recording |
| `-o`, `--out <file>` | `""` | Output path for `--continue-live` (must resolve to a different file than the input bundle) |
| `--policy <path>` | `.zygote/redact.yaml` | Redaction policy applied before writing `-o` |
| `--encrypt`, `--recipient`, `--passphrase` | `false` | Optional `age` encryption for the continued bundle |

## `zyg verify`

Verify one bundle's cryptographic integrity (and optional signature), or replay an entire corpus in parallel (`--corpus`).

```bash
# Single bundle integrity + signature check
zyg verify <run.zip> [--verify-key <pub>] [--json]

# Parallel corpus replay in CI
zyg verify --corpus <dir|archive.zip> --agent "<cmd>" [flags]
```

| Flag | Default | Description |
|---|---|---|
| `--corpus <path>` | `""` | Directory of `*.zip` bundles, single bundle, or merged multi-run archive |
| `--agent <cmd>` | `""` | Agent command (required with `--corpus`) |
| `--verify-key <path>` | `""` | Verify detached Ed25519 signature (single-bundle mode) |
| `-j`, `--jobs <n>` | `NumCPU` | Number of parallel replay workers |
| `--timeout <duration>` | `5m` | Per-recording timeout |
| `--approvals <path>` | `<corpus>/.zygote/approvals.yaml` | Expected-divergence approvals file |
| `--approve <name>` | `[]` | Approve a diverging recording by filename/run name |
| `--reason <text>` | `""` | Reason recorded with `--approve` |
| `--markdown <path>` | `""` | Write a Markdown PR summary (`-` prints to stdout) |
| `--json` | `false` | Emit structured JSON output |

## `zyg redact`, `zyg merge`, and `zyg split`

```bash
# Post-process a bundle with a redaction policy
zyg redact <in.zip> --policy <redact.yaml> -o <out.zip> [--compress] [--sign --key <k>] [--encrypt ...]

# Combine bundles into one deduplicated multi-run archive
zyg merge -o <corpus.zip> <run1.zip> <run2.zip> [more.zip ...]

# Extract single-run bundles back out of a multi-run archive
zyg split <archive.zip> -o <out-dir> [--run <name>]
```

## `zyg steps`, `zyg inspect`, `zyg diff`, `zyg fork`, `zyg gc`, and `zyg mcp`

```bash
# List all recorded steps, root hashes, and effect counts
zyg steps <run.zip>

# Inspect recording metadata and/or effect journal
zyg inspect <run.zip> [--meta] [--effects] [--verify-key <pub>]

# Compare filesystem changes between two step numbers
zyg diff <run.zip> <stepA> <stepB>

# Restore a recorded step's files into a new/empty directory
zyg fork <run.zip> <step> --into <dir>

# Garbage-collect unreferenced objects in a DiskStore directory
zyg gc --store .zygote/store --keep <hash1,hash2> --grace-period 5m [--dry-run]

# Start the 10-tool stdio MCP server confined to --root
zyg mcp --root <dir>
```
