---
id: index
title: SDK Overview
sidebar_label: Overview
slug: /sdk
---

# SDKs & Client Libraries

Use Zygote directly from Go, or connect your Python and TypeScript agents to `zyg record` and `zyg replay` over stdio JSON-RPC 2.0.

Because all SDKs speak the exact same wire format, a bundle recorded by a Python agent can be replayed by a TypeScript or Go agent — and vice versa.

## SDK Comparison

| SDK | Package / Module | Runtime Requirement | What's Included |
|---|---|---|---|
| **Go Library** | `github.com/mindfiredigital/zygote` | Go `1.26.10+` | Full API: `vfs`, `journal`, `trace`, `harness`, `mcp`, and runtime adapters |
| **Python SDK** | `zygote-harness` (`clients/python`) | Python `>= 3.7` (zero runtime deps) | `ZygoteClient` (`handshake`, `effect`, `step`, `close`), `HarnessError` |
| **TypeScript SDK** | `zygote-harness` (`clients/typescript`) | Node.js `>= 20`, TypeScript `5+` (zero runtime deps) | `ZygoteClient` (`handshake`, `effect`, `step`, `close`), `HarnessError` |

## Pick Your Language

- [Go Library](/docs/sdk/go) — Embed `vfs`, `journal`, `trace`, `harness`, and `mcp` directly in Go apps.
- [Python SDK](/docs/sdk/python) — Build and install `zygote-harness` from a local wheel and connect Python agents.
- [TypeScript SDK](/docs/sdk/typescript) — Install from a local npm tarball, with JS, strict TS, and Python↔TS replay examples.
