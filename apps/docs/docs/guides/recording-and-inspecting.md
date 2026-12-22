---
id: recording-and-inspecting
title: Recording and Inspecting Runs
sidebar_label: Recording & Inspecting
---

# Recording and Inspecting Runs

This guide walks through recording an agent run, inspecting its steps and effects, comparing snapshots, and restoring a recorded step back to disk.

## Before You Start

- `zyg` is installed and available on your `PATH`.
- You have a workspace folder (`--dir`) and an agent command that speaks Zygote's stdio JSON-RPC 2.0 protocol.

## Quick Note on Working Directories

| Command | Where `--agent` runs | Tip |
|---|---|---|
| `zyg record --dir ./workspace` | Inside `./workspace` | Pass an absolute path if your agent lives outside `./workspace` |
| `zyg replay run.zip` | Your current directory | Using `$(pwd)/agents/agent.py` works reliably for both commands |

## Recording a Run (`zyg record`)

```bash
zyg record \
  --dir ./workspace \
  --agent "python3 $(pwd)/agents/agent.py" \
  -o recordings/first-run.zip
```

Handy optional flags:

- `--compress`: Compress stored objects with Zstandard (`zstd`) to shrink bundle size.
- `--auto-step`: Automatically create step checkpoints from tool effects (`tool:*`).
- `--sign --key signing.key`: Sign the bundle with an Ed25519 key (stored in the `signature` entry).
- `--encrypt --recipient <age-pubkey>` or `--encrypt --passphrase`: Encrypt the bundle with `age`.

## Listing Steps (`zyg steps`)

See every checkpoint recorded in a bundle along with its BLAKE3 root hash and effect count:

```bash
zyg steps recordings/first-run.zip
```

```text
0	init	a3c9e1...	(0 effects)
1	plan	8b4f20...	(1 effects)
2	act	d19a04...	(2 effects)
```

## Inspecting Metadata & Effects (`zyg inspect`)

```bash
# View recording metadata (including continuation info if present)
zyg inspect recordings/first-run.zip --meta

# View every recorded effect in order
zyg inspect recordings/first-run.zip --effects

# Verify a signed bundle while inspecting it
zyg inspect recordings/first-run.zip --meta --effects --verify-key signing.pub
```

## Comparing Two Steps (`zyg diff`)

Compare any two steps to see which files were `[ADDED]`, `[MODIFIED]`, or `[DELETED]`:

```bash
zyg diff recordings/first-run.zip 0 2
```

```text
[ADDED]    report.txt
[MODIFIED] src/config.json
[DELETED]  tmp/old.txt
```

## Restoring a Snapshot to Disk (`zyg fork`)

Restore the files from any recorded step into a **new or empty** folder:

```bash
zyg fork recordings/first-run.zip 1 --into ./restored-step-1
ls -la ./restored-step-1
```

`zyg fork` writes recorded files with their recorded permissions and blocks path traversal or symlink escapes. Always point `--into` at a new or empty directory — writing into an already populated folder leaves unrelated existing files in place and won't reset their existing permissions.

## Common Gotchas

- **`No such file or directory` during `zyg record`:** You likely passed a relative script path while `--dir` pointed somewhere else. Switch to `"$(pwd)/path/to/agent.py"`.
- **Agent crashed or interrupted (`Ctrl+C`):** `zyg record` still saves a partial bundle before exiting with code `3`, so you can inspect what happened right up to the crash.
