# zygote-harness (TypeScript / Node.js)

TypeScript and Node.js client for the [Zygote](https://github.com/mindfiredigital/zygote) JSON-RPC 2.0 stdio harness.
Record nondeterministic agent effects once, replay them deterministically offline, and detect divergence at the exact step.

## Requirements

- **Runtime:** Node.js `>= 20` (zero runtime dependencies; tested on Node.js 22)
- **CLI:** `zyg` binary from the [Zygote repository](https://github.com/mindfiredigital/zygote)

## Installation

```bash
npm install zygote-harness
```

## Public API

- `new ZygoteClient(input = process.stdin, output = process.stdout)`: JSON-RPC 2.0 stdio client.
  - `handshake(version?: number): Promise<number>`: Negotiates the harness protocol version (default `1`; must be called first).
  - `effect(op: string, key: string, value?: Uint8Array, actor?: string): Promise<Uint8Array>`: Records a nondeterministic effect (or returns the recorded bytes during replay).
  - `step(name: string, actor?: string, parentId?: number): Promise<any>`: Captures and verifies a named world-state step.
  - `close(): void`: Closes the client stream interface.
- `HarnessError`: Error subclass carrying `code: number` and optional `data?: any` from JSON-RPC harness errors.

## Example agent

Save as `agents/agent.ts` (and compile with `tsc`, or run with Node.js / `tsx`):

```ts
import { ZygoteClient, HarnessError } from "zygote-harness";

async function main() {
  const client = new ZygoteClient();
  try {
    await client.handshake(1);

    // Record a nondeterministic answer once; during replay, Zygote returns the recorded bytes.
    const answer = await client.effect(
      "model",
      "greeting",
      Buffer.from("hello from model", "utf8")
    );

    // Mark a verifiable step checkpoint.
    await client.step("greet");

    void Buffer.from(answer).toString("utf8");
  } catch (err) {
    if (err instanceof HarnessError) {
      console.error(`harness error ${err.code}: ${err.message}`);
      process.exitCode = 1;
    } else {
      throw err;
    }
  } finally {
    client.close();
  }
}

main();
```

## Recording and replaying with `zyg`

> **Working directory note:** `zyg record` runs `--agent` with `--dir` as its working directory.
> Pass an absolute path when your compiled agent script lives outside `--dir`.

```bash
# Record a run into run.zip
zyg record --dir ./workspace --agent "node $(pwd)/agents/agent.js" -o run.zip

# Replay offline with zero live model calls
zyg replay run.zip --agent "node $(pwd)/agents/agent.js"

# Verify bundle integrity
zyg verify run.zip
```

## Links

- Documentation: https://mindfiredigital.github.io/zygote/docs/sdk/typescript
- Repository: https://github.com/mindfiredigital/zygote
- Format & Harness Specification: https://github.com/mindfiredigital/zygote/blob/main/spec/v1/SPEC.md
- Issue Tracker: https://github.com/mindfiredigital/zygote/issues

## License

MIT — see [LICENSE](LICENSE).
