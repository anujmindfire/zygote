---
id: index
title: MCP Integration
sidebar_label: MCP Integration
slug: /mcp
---

# MCP Integration (`zyg mcp`)

Zygote ships with a built-in [Model Context Protocol (MCP)](https://modelcontextprotocol.io/) server over `stdio`, exposing ten sandboxed tools so MCP-compatible agents and editors can record runs, edit a virtual workspace, and verify bundles directly.

## Starting the Server

```bash
mkdir -p ./workspace
zyg mcp --root ./workspace
```

- **Transport:** Line-delimited JSON-RPC over `stdin`/`stdout`.
- **Root confinement:** Every file, folder, policy, and bundle path passed to any tool must stay inside `--root` (`..` traversal, NUL bytes, and symlinks are rejected at every path component).
- **Clean stdout:** Diagnostic logs are off by default so `stdout` stays strictly protocol-clean.

### Example MCP Client Config

```json
{
  "mcpServers": {
    "zygote": {
      "command": "/usr/local/bin/zyg",
      "args": ["mcp", "--root", "/path/to/workspace"]
    }
  }
}
```

## Available Tools (10)

### 1. `run.start`
Start a new recording session (optionally loading an initial directory under `--root`).
- **Input:** `dir?: string`, `meta?: Record<string, string>`
- **Output:** `step: 0`, `world_hash: string`

### 2. `run.effect`
Record a nondeterministic effect (model reply, HTTP response, clock, or tool result).
- **Input:** `op: string`, `key: string`, `value: string`, `encoding?: "text" | "base64"`, `actor?: string`
- **Output:** `seq: int`, `op: string`, `key: string`

### 3. `run.input`
Record external input files (either inline or loaded from a directory under `--root`).
- **Input:** `name: string`, `dir?: string`, `files?: Array<{ path, content, encoding?, mode? }>`
- **Output:** `name: string`, `files: int`, `world_hash: string`

### 4. `run.step`
Save a named checkpoint with the current workspace root hash.
- **Input:** `name: string`, `actor?: string`, `parent_id?: int`
- **Output:** `step: int`, `name: string`, `world_hash: string`, `effects: int`

### 5. `world.read`
Read a file from the active virtual workspace.
- **Input:** `path: string`
- **Output:** `path: string`, `content: string`, `encoding: "text" | "base64"`, `size: int`

### 6. `world.write`
Write or update a file in the active virtual workspace.
- **Input:** `path: string`, `content: string`, `encoding?: "text" | "base64"`, `mode?: int`
- **Output:** `path: string`, `size: int`, `world_hash: string`

### 7. `world.list`
List files and folders inside a virtual directory.
- **Input:** `path?: string` *(defaults to `.`)*
- **Output:** `entries: Array<{ name, is_dir, size, mode }>`

### 8. `run.fork`
Restore a recorded step's snapshot into a folder under `--root`.
- **Input:** `step: int`, `into: string` *(confined to `--root`, symlinks rejected)*
- **Output:** `step: int`, `name: string`, `world_hash: string`, `files_written: int`

### 9. `run.export`
Scan/redact the active run (fail-closed) and write a `.zip` bundle under `--root`.
- **Input:** `out: string`, `policy?: string` *(defaults to `<dir>/.zygote/redact.yaml`)*
- **Output:** `path: string`, `steps: int`, `effects: int`, `has_raw_prompts: bool`

### 10. `replay.verify`
Verify a bundle's integrity and compare caller-supplied step hashes against the recorded steps.
- **Input:** `bundle: string` *(under `--root`)*, `steps?: Array<{ name: string, world_hash: string }>` *(all post-`init` steps, in order)*
- **Output:** `valid: bool`, `status: "match" | "diverged" | "incomplete" | "invalid"`, `message?: string`, `complete: bool`, `steps: RecordedStep[]`, `checks: StepCheck[]`, `divergence?: { class, step, message }`
- **What each status means:**
  - `match`: All recorded post-`init` steps were supplied and matched (`complete: true`, `valid: true`).
  - `diverged`: The bundle itself is valid (`valid: true`), but a supplied step name or world hash differed (`step-mismatch` or `world-mismatch`).
  - `incomplete`: Fewer post-`init` steps than recorded were supplied (including omitting `steps`), returning `complete: false` and `valid: false`.
  - `invalid`: The bundle failed integrity or format checks (`valid: false`).

## Complete Python MCP Client Example

```python
import asyncio
import os
from mcp import ClientSession, StdioServerParameters
from mcp.client.stdio import stdio_client


async def main() -> None:
    os.makedirs("./workspace", exist_ok=True)
    server = StdioServerParameters(command="zyg", args=["mcp", "--root", "./workspace"])
    async with stdio_client(server) as (read, write):
        async with ClientSession(read, write) as session:
            await session.initialize()
            tools = await session.list_tools()
            print("Tools:", [t.name for t in tools.tools])

            await session.call_tool("run.start", {"meta": {"source": "mcp-demo"}})
            await session.call_tool("run.effect", {
                "op": "model",
                "key": "draft",
                "value": "hello from mcp",
            })
            await session.call_tool("world.write", {
                "path": "notes.txt",
                "content": "hello from mcp\n",
            })
            step1 = await session.call_tool("run.step", {"name": "write-notes"})
            world_hash = step1.structuredContent["world_hash"]

            await session.call_tool("run.export", {"out": "mcp-run.zip"})
            verify = await session.call_tool("replay.verify", {
                "bundle": "mcp-run.zip",
                "steps": [{"name": "write-notes", "world_hash": world_hash}],
            })
            print("Verify:", verify.structuredContent)


asyncio.run(main())
```
