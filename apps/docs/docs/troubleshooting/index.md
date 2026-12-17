---
id: index
title: Troubleshooting
sidebar_label: Troubleshooting
slug: /troubleshooting
---

# Troubleshooting

This page provides solutions for common issues encountered when installing, recording, replaying, or integrating Zygote.

## Installation Issues

### Problem: `zyg: command not found` after installation

**Solutions:**

- Confirm the binary is in a directory on your `PATH` (for example, `$HOME/.local/bin` or `/usr/local/bin`): `echo "$PATH"`
- Ensure the binary has executable permissions: `chmod +x zyg`
- Reload your shell profile (`source ~/.bashrc` or `source ~/.zshrc`) or open a new terminal

### Problem: `Exec format error` or wrong architecture

**Solutions:**

- Check your OS and CPU architecture: `uname -s -m`
- Download the matching release archive (`x86_64` for `amd64`, `arm64`/`aarch64` for `arm64`)
- Verify the downloaded archive against `checksums.txt` using `sha256sum -c` (Linux) or `shasum -a 256 -c` (macOS)

## Recording Issues

### Problem: Agent script or file not found during `zyg record`

**Solutions:**

- `zyg record` executes `--agent` with its working directory set to `--dir`. Pass an absolute path when the agent lives outside `--dir`:

```bash
zyg record --dir ./workspace --agent "python3 $(pwd)/agents/agent.py" -o run.zip
```

### Problem: Agent exits non-zero and only a partial recording is saved

**Solutions:**

- Re-run with `-v` (`--verbose`) to inspect structured diagnostics on `stderr`
- Inspect the saved partial bundle with `zyg steps run.zip` and `zyg inspect run.zip --effects` to see which step failed
- Verify your agent writes diagnostic logs to `stderr`, not `stdout` (stdout is reserved for JSON-RPC 2.0 frames)

## Replay & Divergence Issues

### Problem: `zyg replay` exits with code `1` (divergence detected)

**Solutions:**

- Run with `--json` to inspect the structured divergence class (`world-mismatch`, `step-mismatch`, `effect-mismatch`, `unconsumed-effects`, `unexpected-effect`) and failing step index:

```bash
zyg replay run.zip --agent "python3 $(pwd)/agents/agent.py" --json
```

- Compare recorded filesystem changes with `zyg diff run.zip <stepA> <stepB>` and inspect recorded effects with `zyg inspect run.zip --effects`

### Problem: `zyg replay --until K --continue-live` fails with exit code `2` or `3`

**Solutions:**

- Ensure `--until` is within `[0, len(steps)-1]`
- Pass `-o <new-path.zip>` pointing to a different file than the input bundle (the original bundle is never overwritten)
- If the agent calls `materialise`, use `zyg fork run.zip <step> --into <dir>` instead; `materialise` is disabled during CLI replay and live continuation

### Problem: Invalid `--substitute` argument (exit code `3`)

**Solutions:**

- Use the format `--substitute <seq>=<path-to-file>` where `<seq>` is a non-negative integer and `<path-to-file>` exists on disk

## Bundles, Redaction & Encryption Issues

### Problem: Redaction failed (fail-closed, exit code `3`)

**Solutions:**

- A secret in your workspace or effect payload matched one of the embedded rules in `internal/redact/rules.toml`
- Remove the secret from the workspace, or add an explicit `redact` or `digest-only` rule in `<dir>/.zygote/redact.yaml`
- Verify that all policy actions are strictly `block`, `redact`, `digest-only`, or `ignore`

### Problem: Encrypted bundle fails to open (exit code `2`)

**Solutions:**

- Supply the matching X25519 identity via `--identity-file <key>` or `ZYG_IDENTITY_FILE`
- For passphrase-encrypted bundles, supply `ZYG_PASSPHRASE_FILE` (preferred, mode `0600`) or `ZYG_PASSPHRASE`

### Problem: Invalid bundle or missing `trace.json` (exit code `2`)

**Solutions:**

- Validate single-run bundles with `zyg verify run.zip`
- Multi-run archives created by `zyg merge` contain `runs.json` rather than a top-level `trace.json`; pass them to `zyg verify --corpus` or `zyg split`

### Problem: Signature verification fails (exit code `2`)

**Solutions:**

- Confirm you are passing the raw 32-byte Ed25519 public key (`--verify-key`) matching the signing private key
- Verify the archive was not modified after signing

## SDK, MCP & Performance Issues

### Problem: `ModuleNotFoundError: No module named 'zygote_harness'`

**Solutions:**

- Activate your Python virtual environment and install the local package:

```bash
python -m pip install -e clients/python
```

### Problem: TypeScript SDK build or test errors

**Solutions:**

- Ensure Node.js `>= 20` is installed: `node --version`
- Reinstall dependencies cleanly and rebuild:

```bash
cd clients/typescript && npm ci && npm run build && npm test
```

### Problem: MCP tool returns a path confinement or lifecycle error

**Solutions:**

- Ensure all file and bundle paths stay inside the `--root` directory without `..` traversal or symlinks
- Call `run.start` before invoking `run.step`, `run.effect`, or `world.write`

### Problem: `make bench` fails on `NFR-1.3` p99 latency

**Solutions:**

- Run `make bench` without concurrent heavy workloads (such as `-race` tests or background builds)
- On laptops, run on AC power to avoid CPU frequency throttling during percentile measurements
