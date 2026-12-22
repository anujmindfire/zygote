---
id: index
title: Introduction
sidebar_label: Introduction
slug: /introduction
---

# Introduction

**Zygote** is a flight recorder for AI agent runs.

When an AI agent runs, it edits files, calls tools, and gets unpredictable answers from language models. Zygote captures every step of that run — the exact state of your workspace and every answer the agent received — into a single portable `.zip` bundle. You can then replay that run later, inspect what happened, compare any two steps, restore an earlier workspace, or run automated checks in CI.

## Why Use Zygote?

Debugging AI agents is frustrating because two things change at once: your code and the model's output. Without a flight recorder:

- **You can't tell what broke what:** Re-running an agent calls a live model against a changing folder, so it's hard to know whether a different result came from your code edit or model drift.
- **Bugs are hard to reproduce:** When an agent fails in CI or production, you can't easily hand a teammate a single file and say "replay this exact run on your laptop."
- **Starting over wastes time:** If something goes wrong at step 40, you shouldn't have to re-run steps 1 through 39 just to test a small fix.
- **Live LLM tests in CI are slow and flaky:** Calling real model APIs on every pull request costs money and produces noisy failures.

Think of Zygote as **`git bisect` for AI agents**.

## What You Can Do With Zygote

- **Snapshot every step automatically:** Each checkpoint hashes your files and folders with BLAKE3 so snapshots and workspace forks are near-instant (`O(1)`).
- **Replay recorded answers deterministically:** During replay, Zygote feeds the agent the exact model responses, tool outputs, and timestamps from the bundle instead of calling those APIs again. *(Zygote does not sandbox the agent process itself — if you need strict network blocking, run replay inside a container or network namespace.)*
- **Pinpoint the first change:** If your agent behaves differently, replay stops at the exact step that diverged and tells you why (`world-mismatch`, `step-mismatch`, `effect-mismatch`, or `exhausted`) along with which files changed.
- **Branch from any step:** Replay up to step `K` and switch to live recording (`--until K --continue-live`), or swap out one recorded answer (`--substitute`) to test a "what-if" scenario.
- **Gate pull requests in CI:** Replay a folder or archive of recordings in parallel (`zyg verify --corpus`), generate Markdown PR summaries, and track intentional changes with approvals.
- **Share bundles safely:** Built-in secret scanning and redaction (`.zygote/redact.yaml`), Ed25519 signing, `age` encryption, and Zstandard compression.

## What's Inside a Recording Bundle?

Every `zyg record` run creates one self-contained `.zip` file you can commit to a test corpus, attach to a bug report, or share across macOS, Linux, and Windows:

```text
run.zip
├── trace.json       # Run metadata, step checkpoints (with BLAKE3 roots), and recorded effects
├── objects/         # Deduplicated file contents and directory trees (optional zstd compression)
└── signature        # Optional Ed25519 signature over the canonical manifest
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

Record once, then replay and inspect anywhere:

```bash
# 1. Record an agent run into a portable bundle
zyg record --dir ./workspace --agent "python3 $(pwd)/agents/agent.py" -o run.zip

# 2. Replay deterministically using recorded harness effects
zyg replay run.zip --agent "python3 $(pwd)/agents/agent.py"

# 3. Inspect steps, diff snapshots, or restore any step's workspace
zyg steps run.zip
zyg diff run.zip 0 1
zyg fork run.zip 1 --into ./restored-step-1
```

## How Zygote Compares

| Capability | Zygote | Traditional Logs / LLM Tracing | Container / VM Snapshots |
|---|---|---|---|
| **Replay without re-calling recorded APIs** | Yes (effect substitution) | No (observability only) | No (re-runs live APIs) |
| **Step-by-step filesystem hashes** | Yes (32-byte BLAKE3 roots) | No | Heavy disk images |
| **Fork a workspace at any step** | Instant (`~20–50 ns`) | No | Slow disk/memory clone |
| **Pinpoint first diverging step & file diff** | Yes | Manual log reading | Manual diff |
| **Branch live from step K** | Yes (`--until K --continue-live`) | No | Manual snapshot restore |
| **Built-in redaction, signing & encryption** | Yes (`redact`, Ed25519, `age`) | External tooling | External tooling |
| **Language support** | Go, Python, TypeScript, MCP | Varies | Runtime-bound |

## Supported Platforms & Languages

| Area | Supported |
|---|---|
| **CLI binaries (`zyg`)** | Linux (`amd64`, `arm64`), macOS (`x86_64`, `arm64`), Windows (`x86_64`, `arm64`) |
| **Go library** | Go `1.26.10+` (`github.com/mindfiredigital/zygote`) |
| **Python SDK (`zygote-harness`)** | Python `>= 3.7` (zero external dependencies) |
| **TypeScript SDK (`zygote-harness`)** | Node.js `>= 20`, TypeScript `5+` (zero runtime dependencies) |
| **MCP server (`zyg mcp`)** | Model Context Protocol over stdio (10 confined tools) |

## Next Steps

- [Installation](/docs/installation) — Install `zyg` and run your first recording in a few minutes.
- [Core Concepts](/docs/core-concepts) — Learn how snapshots, effects, and divergence detection work under the hood.
- [Features](/docs/features) — See everything Zygote can do from live continuation to CI corpus checks.
