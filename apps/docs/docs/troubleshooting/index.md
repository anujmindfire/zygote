---
id: index
title: Troubleshooting
sidebar_label: Troubleshooting
slug: /troubleshooting
---

# Troubleshooting

Quick fixes for the most common issues when installing, recording, replaying, or integrating Zygote.

## Installation Issues

### Problem: `zyg: command not found`

**Solutions:**

- Make sure the folder containing `zyg` (for example, `$HOME/.local/bin` or `/usr/local/bin`) is on your `PATH`: `echo "$PATH"`
- Check that the binary is executable: `chmod +x zyg`
- Reload your shell (`source ~/.bashrc` or `source ~/.zshrc`) or open a new terminal

### Problem: `Exec format error` or wrong architecture

**Solutions:**

- Check your OS and CPU architecture: `uname -s -m`
- Download the matching archive (`x86_64` for AMD64, `arm64` for ARM64/Apple Silicon)
- Verify the download against `checksums.txt` using `sha256sum -c` (Linux) or `shasum -a 256 -c` (macOS)

## Recording Issues

### Problem: Agent script not found during `zyg record`

**Solutions:**

- `zyg record` runs `--agent` with its working directory set to `--dir`. Pass an absolute path whenever your agent script lives outside `--dir`:

```bash
zyg record --dir ./workspace --agent "python3 $(pwd)/agents/agent.py" -o run.zip
```

### Problem: Agent fails and only a partial recording is saved

**Solutions:**

- Re-run with `-v` (`--verbose`) to see structured diagnostic logs on `stderr`
- Inspect the partial bundle with `zyg steps run.zip` and `zyg inspect run.zip --effects` to see where it stopped
- Make sure your agent prints logs to `stderr`, never `stdout` (`stdout` is reserved for JSON-RPC frames)

## Replay & Divergence Issues

### Problem: `zyg replay` exits with code `1` (divergence detected)

**Solutions:**

- Run with `--json` to see the exact step number and divergence class (`world-mismatch`, `step-mismatch`, `effect-mismatch`, or `exhausted`):

```bash
zyg replay run.zip --agent "python3 $(pwd)/agents/agent.py" --json
```

- Use `zyg diff run.zip <stepA> <stepB>` to see which files changed, and `zyg inspect run.zip --effects` to check the recorded effects

### Problem: `--until K --continue-live` exits with code `2` or `3`

**Solutions:**

- Check that `--until` is within `[0, len(steps)-1]`
- Make sure `-o <new-path.zip>` points to a different file than the input bundle (aliases, symlinks, and hard links to the input bundle are rejected)
- If your agent calls `materialise`, use `zyg fork run.zip <step> --into <dir>` instead (`materialise` is disabled during CLI replay and live continuation)

### Problem: Invalid `--substitute` argument (exit code `3`)

**Solutions:**

- Pass `--substitute <seq>=<path-to-file>` with a non-negative integer `<seq>` and an existing file path

## Bundles, Redaction & Encryption Issues

### Problem: Redaction failed (exit code `3`)

**Solutions:**

- A secret in your workspace or effects matched one of the built-in rules in `internal/redact/rules.toml`
- Either remove the secret, or add a `redact`, `digest-only`, or `ignore` rule in `<dir>/.zygote/redact.yaml`
- Double-check that every policy action is spelled `block`, `redact`, `digest-only`, or `ignore`

### Problem: Encrypted bundle won't open (exit code `2`)

**Solutions:**

- Pass the matching X25519 identity via `--identity-file <key>` or `ZYG_IDENTITY_FILE`
- For passphrase-encrypted bundles, set `ZYG_PASSPHRASE_FILE` (mode `0600`) or `ZYG_PASSPHRASE`

### Problem: Invalid bundle or missing `trace.json` (exit code `2`)

**Solutions:**

- Check single-run bundles with `zyg verify run.zip`
- Multi-run archives created by `zyg merge` use `runs.json` instead of a top-level `trace.json` — pass them to `zyg verify --corpus` or `zyg split`

### Problem: Signature verification fails (exit code `2`)

**Solutions:**

- Confirm you're passing the matching raw 32-byte Ed25519 public key (`--verify-key`)
- Verify the archive wasn't modified after signing

## SDK, MCP & Benchmark Issues

### Problem: `ModuleNotFoundError: No module named 'zygote_harness'`

**Solutions:**

- Activate your virtual environment and install the local package:

```bash
python -m pip install -e clients/python
```

### Problem: TypeScript SDK build or test errors

**Solutions:**

- Check that Node.js `>= 20` is installed: `node --version`
- Reinstall cleanly and rebuild:

```bash
cd clients/typescript && npm ci && npm run build && npm test
```

### Problem: MCP tool returns a path or lifecycle error

**Solutions:**

- Keep all paths inside `--root` without `..` traversal or symlinks
- Always call `run.start` before calling `run.step`, `run.effect`, or `world.write`

### Problem: `make bench` fails on `NFR-1.3` p99 latency

**Solutions:**

- Run `make bench` on an idle machine (avoid running `-race` tests or heavy builds at the same time)
- On a laptop, plug into AC power so CPU throttling doesn't spike tail latency
