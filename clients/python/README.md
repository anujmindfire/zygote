# zygote-harness (Python)

Python client for the [Zygote](https://github.com/mindfiredigital/zygote) JSON-RPC 2.0 stdio harness.
Record nondeterministic agent effects once, replay them deterministically offline, and detect divergence at the exact step.

## Requirements

- **Runtime:** Python `>= 3.7` (zero external dependencies; tested on Python 3.12+)
- **CLI:** `zyg` binary from the [Zygote repository](https://github.com/mindfiredigital/zygote)

## Installation

```bash
pip install zygote-harness
```

Or install directly from a local repository checkout:

```bash
pip install ./clients/python
```

## Public API

- `ZygoteClient(stdin=None, stdout=None)`: JSON-RPC 2.0 stdio client (defaults to `sys.stdin` / `sys.stdout`).
  - `handshake(version: int = 1) -> int`: Negotiates the harness protocol version (must be called first).
  - `effect(op: str, key: str, value: Optional[bytes] = None, actor: Optional[str] = None) -> bytes`: Records a nondeterministic effect (or returns the recorded bytes during replay).
  - `step(name: str, actor: Optional[str] = None, parent_id: Optional[int] = None) -> Dict[str, Any]`: Captures and verifies a named world-state step.
  - `close() -> None`: Closes the client and unblocks any pending calls.
- `HarnessError(code: int, message: str, data: Any = None)`: Exception raised on JSON-RPC harness errors.

## Example agent

Save as `agents/agent.py`:

```python
from zygote_harness import ZygoteClient, HarnessError


def main() -> None:
    client = ZygoteClient()
    try:
        client.handshake(1)

        # Record a nondeterministic answer once; during replay, Zygote returns the recorded bytes.
        answer = client.effect("model", "greeting", b"hello from model")

        # Mark a verifiable step checkpoint.
        client.step("greet")

        _ = answer.decode("utf-8")
    except HarnessError as exc:
        raise SystemExit(f"harness error {exc.code}: {exc.message}")
    finally:
        client.close()


if __name__ == "__main__":
    main()
```

## Recording and replaying with `zyg`

> **Working directory note:** `zyg record` runs `--agent` with `--dir` as its working directory.
> Pass an absolute path when your agent script lives outside `--dir`.

```bash
# Record a run into run.zip
zyg record --dir ./workspace --agent "python3 $(pwd)/agents/agent.py" -o run.zip

# Replay offline with zero live model calls
zyg replay run.zip --agent "python3 $(pwd)/agents/agent.py"

# Verify bundle integrity
zyg verify run.zip
```

## Links

- Documentation: https://mindfiredigital.github.io/zygote/docs/sdk/python
- Repository: https://github.com/mindfiredigital/zygote
- Format & Harness Specification: https://github.com/mindfiredigital/zygote/blob/main/spec/v1/SPEC.md
- Issue Tracker: https://github.com/mindfiredigital/zygote/issues

## License

MIT — see [LICENSE](LICENSE).
