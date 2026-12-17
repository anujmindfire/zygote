---
id: index
title: Introduction
sidebar_label: Introduction
slug: /introduction
---

# Introduction

**Zygote** is a flight recorder for AI agent runs. It records every step of an agent's execution — the exact filesystem state at each checkpoint and every nondeterministic answer the agent received — into a single portable ZIP bundle that can be replayed offline, inspected, diffed, forked, or verified in CI.

## Why Use Zygote?

AI agents mutate files, run tools, and call nondeterministic language models. Without a flight recorder:

- **Code changes cannot be isolated from model drift:** Re-running an agent calls a live model against a moving workspace, so you cannot tell whether a behavior change came from your code or the model.
- **Failures cannot be reproduced reliably:** A bug report from a production or evaluation run cannot be replayed offline on a developer's laptop.
- **Debugging requires starting over:** If step 40 fails, you cannot jump back to step 39, inspect the exact filesystem state, or branch a new live continuation from that checkpoint.
- **Regression testing is noisy:** Running live LLM calls in CI is slow, expensive, and flaky.

Zygote fills the gap of **`git bisect` for AI agents**.

## Key Capabilities

- **Content-addressed filesystem snapshots (`vfs`):** Every file and directory tree is hashed with 32-byte BLAKE3 Merkle roots. Capturing a snapshot or forking a world at any step is an `O(1)` struct copy.
- **Deterministic effect replay (`journal` + `trace`):** Recorded harness effects (model responses, tool outputs, clocks) are replayed in order from the bundle without re-invoking recorded model or tool APIs. Note that Zygote does not sandbox the agent process; enforce network isolation externally if strict offline execution is required.
- **Pinpointed divergence detection:** Replay reports the exact step, divergence class (`world-mismatch`, `step-mismatch`, `effect-mismatch`, `unconsumed-effects`, `unexpected-effect`), and changed file paths.
- **Live continuation & what-if replay:** Replay up to step `K` and switch to live recording (`--until K --continue-live`), or substitute a single recorded effect (`--substitute`) to test alternate tool or model answers.
- **CI regression verification:** Replay an entire recording corpus in parallel (`zyg verify --corpus`), generate Markdown PR summaries, and track intentional changes with versioned approvals.
- **Built-in bundle security:** Fail-closed secret redaction (`redact.yaml`), Ed25519 signing, `age` encryption, and Zstandard compression.

## How a Recording Bundle Works

Every `zyg record` run produces a single, self-contained `.zip` archive that can be committed to a test corpus, attached to a bug report, or shared across macOS, Linux, and Windows:

```text
run.zip
├── trace.json       # Run metadata, ordered steps with BLAKE3 roots, and effect journal
├── objects/         # Content-addressed file blobs and canonical Merkle trees (optional zstd)
└── signature        # Optional detached Ed25519 signature over RFC 8785 canonical metadata
```

## See It In Action

```text
step 0  import     match
step 1  plan       match
step 2  patch      DIVERGED

  trace: replay diverged from recording at step 2 ("patch")
         recorded 615807ff, replayed 32bd0271

  what actually differs at that step:
    ~ src/fetch.go

  the model never changed — replay isolated the code change that did.
```

Record once, replay anywhere offline:

```bash
# 1. Record an agent run into a portable bundle
zyg record --dir ./workspace --agent "python3 $(pwd)/agents/agent.py" -o run.zip

# 2. Replay deterministically using recorded harness effects
zyg replay run.zip --agent "python3 $(pwd)/agents/agent.py"

# 3. Inspect steps, diff snapshots, or materialize any step's workspace
zyg steps run.zip
zyg diff run.zip 0 1
zyg fork run.zip 1 --into ./restored-step-1
```

## Comparison with Similar Tools

| Capability | Zygote | Traditional Logs / LLM Tracing | Container / VM Snapshots |
|---|---|---|---|
| **Deterministic effect replay (without re-calling recorded APIs)** | Yes (harness effect substitution) | No (observability only) | No (re-runs live APIs) |
| **Exact step-level filesystem Merkle hashes** | Yes (32-byte BLAKE3 roots) | No | Coarse disk images |
| **Fork a world at any step** | O(1) struct copy (`~20 ns`) | No | Heavy disk/memory clone |
| **Pinpoint first diverging step & file diff** | Yes (`world-mismatch` / `effect-mismatch`) | Manual log inspection | Manual diff |
| **Live continuation from step K** | Yes (`--until K --continue-live`) | No | Manual snapshot restore |
| **Fail-closed secret redaction, signing & encryption** | Built-in (`redact`, Ed25519, `age`) | External tooling | External tooling |
| **Cross-language support** | Go, Python, TypeScript, MCP | Varies | Runtime-bound |

## Supported Platforms & Languages

| Dimension | Supported |
|---|---|
| **CLI binaries (`zyg`)** | Linux (`amd64`, `arm64`), macOS (`x86_64`, `arm64`), Windows (`x86_64`, `arm64`) |
| **Go library** | Go `1.26.10+` (`github.com/mindfire-test/zygote`) |
| **Python SDK (`zygote-harness`)** | Python `>= 3.7` runtime (zero external dependencies) |
| **TypeScript SDK (`zygote-harness`)** | Node.js `>= 20`, TypeScript `5+` (zero runtime dependencies) |
| **MCP server (`zyg mcp`)** | Model Context Protocol over stdio (10 confined tools) |

## Next Steps

- [Installation](/docs/installation) — Download `zyg`, verify checksums, or build from source.
- [Core Concepts](/docs/core-concepts) — Understand Merkle worlds, effects vs. inputs, and divergence classes.
- [Features](/docs/features) — Explore recording, replay, live continuation, what-if replay, and CI corpus verification.
