---
id: replay-and-divergence
title: Replay and Divergence Detection
sidebar_label: Replay & Divergence
---

# Replay and Divergence Detection

`zyg replay` re-executes your agent against a recorded bundle by substituting recorded harness effects from the bundle's journal and verifying each step's world hash against the recorded Merkle root. Zygote does not automatically sandbox the agent process from the host network — direct network calls that bypass the harness can still execute unless you enforce network isolation externally (for example, in a network-isolated container or namespace).

## Prerequisites

- A valid recording bundle (`run.zip`)
- The agent command to execute (`--agent`)

## Basic Deterministic Replay

```bash
zyg replay recordings/first-run.zip --agent "python3 $(pwd)/agents/agent.py"
```

Expected output when all steps match (exit code `0`):

```text
Replay matched all steps perfectly.
```

Verify a signed bundle before replaying:

```bash
zyg replay recordings/first-run.zip \
  --agent "python3 $(pwd)/agents/agent.py" \
  --verify-key signing.pub
```

## Structured JSON Output (`--json`)

Use `--json` for machine-readable CI or tool integration:

```bash
zyg replay recordings/first-run.zip \
  --agent "python3 $(pwd)/agents/agent.py" \
  --json
```

### Match response (exit code `0`)

```json
{
  "status": "match"
}
```

### Divergence response (exit code `1`)

```json
{
  "status": "diverged",
  "class": "world-mismatch",
  "step": 1,
  "message": "world hash mismatch at step 1"
}
```

### Error / invalid bundle response (exit code `2` or `3`)

```json
{
  "status": "error",
  "message": "harness protocol error: ..."
}
```

## Exit Code Contract

| Exit Code | Meaning |
|---|---|
| `0` | All steps matched (or continued live successfully) |
| `1` | Divergence detected (`world-mismatch`, `effect-mismatch`, `step-mismatch`, `exhausted`) |
| `2` | Invalid, corrupt, undecryptable, or signature-failed bundle (or out-of-range `--until` step) |
| `3` | CLI usage error, missing `--agent`, agent failed/exited non-zero, or harness protocol error |

## Troubleshooting

- **Exit code `1` with `effect-mismatch`:** The agent requested a different `(op, key)` than recorded. Inspect the recorded sequence with `zyg inspect run.zip --effects`.
- **Exit code `1` with `world-mismatch`:** The agent received identical effects but produced different filesystem state. Use `zyg diff` or `zyg fork` to inspect the recorded snapshot.
- **Exit code `2` on encrypted bundle:** Pass `--identity-file <key>` (or `ZYG_IDENTITY_FILE`) or set `ZYG_PASSPHRASE_FILE` / `ZYG_PASSPHRASE`.
- **Exit code `3` with `handshake required`:** The agent sent an RPC before completing `{"method": "handshake", "params": {"version": 1}}`.
