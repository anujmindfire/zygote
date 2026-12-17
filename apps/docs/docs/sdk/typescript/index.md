---
id: index
title: TypeScript SDK
sidebar_label: TypeScript SDK
slug: /sdk/typescript
---

# TypeScript SDK (`zygote-harness`)

The TypeScript / Node.js SDK (`clients/typescript/`) provides a zero-runtime-dependency JSON-RPC 2.0 stdio client with compiled JavaScript (`dist/index.js`) and full `.d.ts` type declarations (`dist/index.d.ts`).

## Compatibility

- **Runtime:** Node.js `>= 20` (tested on Node.js 22 and 24).
- **Build / types:** TypeScript `^5.0.0`, `@types/node ^20.0.0`.

## Build and Install from a Local Tarball

```bash
cd clients/typescript
npm ci
npm run build
npm test
npm pack
# Produces zygote-harness-0.1.0.tgz (contains dist/, LICENSE, README.md, package.json)
```

Install into an independent Node.js / TypeScript project:

```bash
npm install /path/to/zygote/clients/typescript/zygote-harness-0.1.0.tgz
```

## Public Exports

- **`ZygoteClient`**
  - `constructor(input?: NodeJS.ReadableStream, output?: NodeJS.WritableStream)` — Defaults to `process.stdin` and `process.stdout`.
  - `handshake(version?: number): Promise<number>` — Negotiates protocol version (default `1`).
  - `effect(op: string, key: string, value?: Uint8Array, actor?: string): Promise<Uint8Array>` — Records or replays a binary effect payload.
  - `step(name: string, actor?: string, parentId?: number): Promise<any>` — Records or verifies a named step (supports `actor` and `parentId`).
  - `close(): void` — Closes the readline stream and rejects any subsequent calls.
- **`HarnessError`** — `Error` subclass exposing `code: number` and optional `data?: any`.

## Strict TypeScript Example

```ts
import { HarnessError, ZygoteClient } from 'zygote-harness';

async function main(): Promise<void> {
  const client = new ZygoteClient();
  try {
    await client.handshake(1);
    const ans: Uint8Array = await client.effect(
      'model',
      'greeting',
      Buffer.from('hello from ts', 'utf8'),
    );
    await client.step('greet');
    console.error('Recorded/replayed:', Buffer.from(ans).toString('utf8'));
  } catch (err) {
    if (err instanceof HarnessError) {
      console.error(`Harness error [${err.code}]: ${err.message}`);
      process.exitCode = 1;
    } else {
      throw err;
    }
  } finally {
    client.close();
  }
}

void main();
```

## Plain JavaScript (CommonJS) Example

Save as `agents/ts_agent.js`:

```js
const { ZygoteClient } = require('zygote-harness');

(async () => {
  const client = new ZygoteClient();
  try {
    await client.handshake(1);
    const ans = await client.effect('model', 'greeting', Buffer.from('hello cross-lang', 'utf8'));
    await client.step('greet');
    console.error('Answer:', Buffer.from(ans).toString('utf8'));
  } finally {
    client.close();
  }
})();
```

## Cross-Language Replay (Python ↔ TypeScript)

Because both SDKs speak identical JSON-RPC 2.0 frames over stdio:

```bash
# 1. Record with Python agent
zyg record --dir ./workspace --agent "python3 $(pwd)/agents/py_greet.py" -o cross.zip

# 2. Replay the exact same bundle with the Node.js / TypeScript agent
zyg replay cross.zip --agent "node $(pwd)/agents/ts_agent.js"

# 3. Reverse direction: record with Node.js, replay with Python
zyg record --dir ./workspace --agent "node $(pwd)/agents/ts_agent.js" -o cross-ts.zip
zyg replay cross-ts.zip --agent "python3 $(pwd)/agents/py_greet.py"
```
