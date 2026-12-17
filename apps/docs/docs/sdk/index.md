---
id: index
title: SDKs Overview
sidebar_label: Overview
slug: /sdk
---

# SDKs & Language Integration

Zygote can be embedded directly in Go applications or driven from Python, TypeScript, JavaScript, or any language capable of speaking line-delimited JSON-RPC 2.0 over stdio.

| SDK | Package / Module | Runtime Requirement | Capabilities |
|---|---|---|---|
| **Go Library** | `github.com/mindfire-test/zygote` | Go `1.26.10+` | Full API: `vfs`, `journal`, `trace`, `harness`, `mcp`, adapters |
| **Python SDK** | `zygote-harness` (`clients/python`) | Python `>= 3.7` (zero runtime deps) | `ZygoteClient`, `HarnessError`: `handshake`, `effect`, `step`, `close` (with `actor` & `parent_id`) |
| **TypeScript SDK** | `zygote-harness` (`clients/typescript`) | Node.js `>= 20`, TypeScript `5+` (zero runtime deps) | `ZygoteClient`, `HarnessError`: `handshake`, `effect`, `step`, `close` (with `actor` & `parentId`) |

## Choose Your SDK

- [Go Library](/docs/sdk/go) — Embed `vfs`, `journal`, `trace`, `harness`, and `mcp` directly in Go.
- [Python SDK](/docs/sdk/python) — Build and install `zygote-harness` from a local wheel and instrument Python agents.
- [TypeScript SDK](/docs/sdk/typescript) — Build and install `zygote-harness` from a local npm tarball, with JS, strict TS, and Python↔TS replay examples.
