---
id: recording-and-inspecting
title: Recording and Inspecting Runs
sidebar_label: Recording & Inspecting
---

# Recording and Inspecting Runs

This guide covers recording agent runs, handling working directories correctly, inspecting steps and effects, diffing snapshots, and materializing recorded worlds.

## Prerequisites

- `zyg` installed and available on `PATH`
- A workspace directory (`--dir`) and an agent command that speaks the Zygote JSON-RPC 2.0 stdio harness

## Agent Working-Directory Behavior

| Command | Agent working directory | Recommended `--agent` path |
|---|---|---|
| `zyg record --dir ./workspace` | `./workspace` | Absolute path if outside `./workspace` |
| `zyg replay run.zip` | Caller's current working directory | Absolute path (works identically in both `record` and `replay`) |

## Recording an Agent Run

```bash
zyg record \
  --dir ./workspace \
  --agent "python3 $(pwd)/agents/agent.py" \
  -o recordings/first-run.zip
```

Optional recording flags:

- `--compress`: Compress bundle objects with Zstandard (`zstd`).
- `--auto-step`: Automatically derive steps from tool effects (`tool:*`).
- `--sign --key signing.key`: Attach an Ed25519 signature (`signature.sig`).
- `--encrypt --recipient <age-pubkey>` or `--encrypt --passphrase`: Encrypt the output bundle with `age`.

## Listing Steps (`zyg steps`)

```bash
zyg steps recordings/first-run.zip
```

Example output:

```text
0	init	a3c9e1...	(0 effects)
1	plan	8b4f20...	(1 effects)
2	act	d19a04...	(2 effects)
```

## Inspecting Metadata & Effects (`zyg inspect`)

```bash
# Print bundle metadata (including continuation provenance and fidelity tier)
zyg inspect recordings/first-run.zip --meta

# Print the recorded effect journal
zyg inspect recordings/first-run.zip --effects

# Verify detached Ed25519 signature while inspecting
zyg inspect recordings/first-run.zip --meta --effects --verify-key signing.pub
```

## Comparing Filesystem Snapshots (`zyg diff`)

Compare any two step indices to see added (`+`), modified (`~`), and deleted (`-`) paths:

```bash
zyg diff recordings/first-run.zip 0 2
```

Example output:

```text
+ report.txt
~ src/config.json
```

## Materializing a Snapshot (`zyg fork`)

Restore the exact filesystem state of any recorded step into a target directory:

```bash
zyg fork recordings/first-run.zip 1 --into ./restored-step-1
ls -la ./restored-step-1
```

`zyg fork` writes files with their recorded permissions and rejects any path traversal attempts.

## Troubleshooting

- **`No such file or directory` for agent script during `zyg record`:** You passed a relative path to `--agent` while `--dir` pointed elsewhere. Use `"$(pwd)/path/to/agent.py"`.
- **Partial recording saved on agent crash or `SIGINT`/`SIGTERM`:** `zyg record` captures a partial recording on interrupt or agent error (NFR-3.6) and exits with code `3`.
