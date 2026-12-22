---
id: replay-and-divergence
title: Replay and Divergence Detection
sidebar_label: Replay & Divergence
---

# Replay and Divergence Detection

`zyg replay` re-runs your agent against a saved bundle, handing back the recorded harness effects from the journal and checking each step's workspace hash against the recorded BLAKE3 root.

Keep in mind that Zygote does not sandbox your agent process from the host network — direct network calls that bypass the harness can still run unless you isolate the process externally (for example, inside a container or network namespace).

## Basic Replay

```bash
zyg replay recordings/first-run.zip --agent "python3 $(pwd)/agents/agent.py"
```

When every step matches, Zygote exits `0`:

```text
Replay matched all steps perfectly.
```

To verify a bundle's Ed25519 signature before replaying:

```bash
zyg replay recordings/first-run.zip \
  --agent "python3 $(pwd)/agents/agent.py" \
  --verify-key signing.pub
```

## Machine-Readable JSON Output (`--json`)

Add `--json` when calling `zyg replay` from scripts or CI:

```bash
zyg replay recordings/first-run.zip \
  --agent "python3 $(pwd)/agents/agent.py" \
  --json
```

### Match (exit code `0`)

```json
{
  "status": "match"
}
```

### Divergence (exit code `1`)

```json
{
  "status": "diverged",
  "class": "world-mismatch",
  "step": 1,
  "message": "world hash mismatch at step 1"
}
```

### Error or invalid bundle (exit code `2` or `3`)

```json
{
  "status": "error",
  "message": "harness protocol error: ..."
}
```

## Exit Codes

| Exit Code | What it means |
|---|---|
| `0` | Everything matched (or live continuation succeeded) |
| `1` | Divergence detected (`world-mismatch`, `effect-mismatch`, `step-mismatch`, `exhausted`) |
| `2` | Invalid, corrupt, undecryptable, or signature-failed bundle (or out-of-range `--until` step) |
| `3` | CLI usage error, missing `--agent`, agent failed/crashed, or harness protocol error |

## Reading Divergence Results

- **`effect-mismatch` (exit `1`):** Your agent asked for a different `(op, key)` than recorded. Check the recorded sequence with `zyg inspect run.zip --effects`.
- **`world-mismatch` (exit `1`):** Your agent got the exact same recorded answers, but wrote different files. Inspect the recorded files with `zyg diff` or `zyg fork`.
- **Encrypted bundle failed (exit `2`):** Provide `--identity-file <key>` (`ZYG_IDENTITY_FILE`) or `ZYG_PASSPHRASE_FILE` / `ZYG_PASSPHRASE`.
- **`handshake required` (exit `3`):** Your agent sent another RPC before completing `{"method": "handshake", "params": {"version": 1}}`.
