---
id: index
title: MCP Integration
sidebar_label: MCP Integration
slug: /mcp
---

# MCP Integration (`zyg mcp`)

Zygote exposes ten agent-facing tools over the [Model Context Protocol (MCP)](https://modelcontextprotocol.io/) using standard input/output transport (`stdio`).

## Starting the Server

```bash
mkdir -p ./workspace
zyg mcp --root ./workspace
```

- **Transport:** Line-delimited JSON-RPC over `stdin`/`stdout` (powered by `github.com/modelcontextprotocol/go-sdk/mcp`).
- **Root directory confinement:** Every file, directory, policy, and bundle path supplied to any tool is resolved against `--root`. Paths escaping `--root` (via `..`, absolute paths outside root, or symlinks at any path component) are rejected.
- **Silent default logging:** Diagnostic logs are discarded by default unless configured programmatically via `mcp.Options.Logger`, keeping `stdout` strictly protocol-clean.

### MCP Client Configuration Example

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

## The Ten MCP Tools

### 1. `run.start`
Begin a recording run, optionally seeding the world from a directory under `--root`.
- **Input:** `dir?: string`, `meta?: map[string]string`, `force?: bool` (replace an active run), `auto_step?: bool`
- **Output:** `run_id: string`, `world_hash: string`, `skipped_paths: string[]`
- **Error:** Fails if a run is already active without `force: true`, or if `dir` escapes `--root`.

### 2. `run.step`
Close a named step and capture the current world hash.
- **Input:** `name: string` *(required)*
- **Output:** `n: int`, `name: string`, `world_hash: string`, `effects: int`
- **Error:** Fails if no run is active, the run was already exported, or `name` is empty.

### 3. `run.effect`
Record one nondeterministic result received by the agent (supports streamed `chunks`).
- **Input:** `op: string` *(required)*, `key: string` *(required)*, `value: string` *(required)*, `encoding?: "text" | "base64"` (default `"text"`), `chunks?: int[]` (positive byte lengths summing to decoded `value` length)
- **Output:** `seq: int`, `auto_step?: { n, name, world_hash, effects }`
- **Error:** Invalid `chunks` returns a tool error without poisoning the session.

### 4. `run.input`
Load external input state from a directory under `--root` and/or inline files and close it as a named step.
- **Input:** `name: string` *(required)*, `from_dir?: string`, `files?: Array<{ path, content, encoding?, mode? }>` *(at least one of `from_dir` or `files` required)*
- **Output:** `n: int`, `world_hash: string`, `skipped_paths: string[]`

### 5. `world.read`
Read a file or list a directory from the live world or a recorded step.
- **Input:** `path: string` *(required; `.` for root)*, `step?: int`
- **Output:** `kind: "file" | "dir"`, `content?: string`, `encoding?: "text" | "base64"`, `size: int`, `mode: uint32`, `truncated: bool` (UTF-8-safe cap at `DefaultMaxRead` = 1 MiB), `entries?: Array<{ name, kind, size }>`

### 6. `world.write`
Write or delete a file in the live in-memory world.
- **Input:** `path: string` *(required)*, `content?: string`, `encoding?: "text" | "base64"`, `mode?: uint32` (default `420` / `0644`), `delete?: bool`
- **Output:** `world_hash: string`

### 7. `world.diff`
Show file-level changes between two step numbers or `"live"`.
- **Input:** `from: string` *(step number or `"live"`)*, `to: string` *(step number or `"live"`)*
- **Output:** `changes: Array<{ path, kind: "added" | "modified" | "deleted", from?, to? }>`

### 8. `run.fork`
Materialize a recorded step's snapshot into a directory under `--root`.
- **Input:** `step: int` *(required)*, `into: string` *(required; confined to `--root`, symlinks rejected)*
- **Output:** `step: int`, `name: string`, `world_hash: string`, `files_written: int`

### 9. `run.export`
Redact the active run (fail-closed) and export a `.zip` bundle atomically under `--root`.
- **Input:** `out: string` *(required)*, `policy?: string` (defaults to `<dir>/.zygote/redact.yaml`)
- **Output:** `path: string`, `steps: int`, `effects: int`, `has_raw_prompts: bool`

### 10. `replay.verify`
Verify a bundle's cryptographic integrity and compare caller-supplied step hashes against the bundle.
- **Input:** `bundle: string` *(required; under `--root`)*, `steps?: Array<{ name: string, world_hash: string }>` *(all recorded post-`init` steps, in order)*
- **Output:** `valid: bool`, `status: "match" | "diverged" | "incomplete" | "invalid"`, `message?: string`, `complete: bool`, `steps: RecordedStep[]`, `checks: StepCheck[]`, `divergence?: { class, step, message }`
- **Status semantics:**
  - `match`: All recorded post-`init` steps were supplied and matched (`complete: true`, `valid: true`).
  - `diverged`: Bundle integrity is valid (`valid: true`), but a supplied step name or world hash differed (`divergence.class` is `step-mismatch` or `world-mismatch`).
  - `incomplete`: Fewer post-`init` steps than recorded were supplied (including omitting `steps`), returning `complete: false` and `valid: false`.
  - `invalid`: Bundle failed integrity or format validation (`valid: false`).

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
