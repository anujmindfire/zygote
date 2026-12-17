---
id: index
title: Python SDK
sidebar_label: Python SDK
slug: /sdk/python
---

# Python SDK (`zygote-harness`)

The Python SDK (`clients/python/`) provides a zero-dependency JSON-RPC 2.0 stdio client for connecting Python agents to `zyg record`, `zyg replay`, and `zyg verify`.

## Compatibility

- **Runtime:** Python `>= 3.7` (zero third-party runtime dependencies; tested on Python 3.12+).
- **Source build backend:** `setuptools >= 77.0.3` (PEP 639 SPDX license metadata; build host requires Python `>= 3.9`, while the built `py3-none-any` wheel installs on Python `>= 3.7`).

## Build and Install from a Local Wheel

Run from the repository root so `.venv` and `agents/` stay in the same working directory:

```bash
python3 -m venv .venv
source .venv/bin/activate

python -m pip install --upgrade pip build
python -m build clients/python
python -m pip install clients/python/dist/zygote_harness-0.1.0-py3-none-any.whl
```

## Public API Reference

Imported from `zygote_harness`:

- **`ZygoteClient(stdin=None, stdout=None)`**
  - `handshake(version: int = 1) -> int` — Negotiates protocol version `1` (must be called before any other RPC).
  - `effect(op: str, key: str, value: Optional[bytes] = None, actor: Optional[str] = None) -> bytes` — Records `value` (base64-encoded on the wire) during recording, or returns the recorded bytes during replay.
  - `step(name: str, actor: Optional[str] = None, parent_id: Optional[int] = None) -> Dict[str, Any]` — Records or verifies a named step (supports multi-actor attribution and nested steps via `parent_id`).
  - `close() -> None` — Marks the client closed and unblocks any pending request waiters.
- **`HarnessError(code: int, message: str, data: Any = None)`** — Raised when the harness returns a JSON-RPC error object.

### Limitations

- `ZygoteClient` currently exposes `handshake`, `effect`, `step`, and `close`. Extended harness methods (`fs.read`, `fs.write`, `fs.list`, `input`, `materialise`, `done`) are supported by the Go harness server over stdio JSON-RPC 2.0 and can be sent directly if needed.

## Complete Executable Example

Save as `agents/py_agent.py`:

```python
import os
import sys
from zygote_harness import HarnessError, ZygoteClient


def main() -> None:
    client = ZygoteClient()
    try:
        version = client.handshake(1)
        assert version == 1

        # Record a nondeterministic model call (substituted on replay).
        key = os.environ.get("EFFECT_KEY", "plan-prompt")
        answer = client.effect("model", key, b"step-by-step plan", actor="planner")

        # Parent step + nested child step.
        parent = client.step("plan", actor="planner")
        client.step("plan-detail", actor="planner", parent_id=1)

        # Write diagnostic logs only to stderr (stdout is reserved for JSON-RPC).
        sys.stderr.write(f"Answer bytes: {answer.decode('utf-8')} (match={parent.get('match')})\n")
    except HarnessError as exc:
        sys.stderr.write(f"Harness error [{exc.code}]: {exc.message}\n")
        raise SystemExit(1)
    finally:
        client.close()


if __name__ == "__main__":
    main()
```

### Record, Replay & Trigger Divergence

```bash
mkdir -p workspace agents

# Record
zyg record --dir ./workspace --agent "$(pwd)/.venv/bin/python $(pwd)/agents/py_agent.py" -o py-run.zip

# Replay (matches, exit 0)
zyg replay py-run.zip --agent "$(pwd)/.venv/bin/python $(pwd)/agents/py_agent.py"

# Trigger effect-mismatch divergence (exit 1)
EFFECT_KEY="changed-prompt" \
  zyg replay py-run.zip --agent "$(pwd)/.venv/bin/python $(pwd)/agents/py_agent.py" --json
```
