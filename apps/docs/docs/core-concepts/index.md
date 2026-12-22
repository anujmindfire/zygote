---
id: index
title: Core Concepts
sidebar_label: Core Concepts
slug: /core-concepts
---

# Core Concepts

Zygote is built around four simple building blocks: a virtual filesystem (`vfs`) for snapshots, an effect journal (`journal`) for nondeterministic answers, a trace engine (`trace`) for steps and bundles, and a stdio JSON-RPC harness (`harness`) that connects your agent.

## Content-Addressed Filesystem (`vfs`)

Instead of copying folders every time an agent makes a change, Zygote stores files and directories in a Merkle tree — similar to how Git tracks commits:

- **BLAKE3 hashes:** Every file and folder is identified by its 32-byte BLAKE3-256 hash. Identical content always produces the same hash on any machine.
- **Deterministic directory trees:** Directory entries are always sorted by name before hashing. Updating one file in a 100,000-file workspace only rewrites the folders along its path (`O(depth)`), sharing everything else.
- **Instant snapshots & forks:** A `vfs.World` just holds a store reference and one 32-byte root hash. Taking a snapshot (`w.Snapshot()`) or forking a world (`vfs.Fork(store, snap)`) is a tiny struct copy — no file bytes are copied.

## Steps and Checkpoints

A **step** is a named checkpoint during a run:

- **Step `0` (`init`)** captures the starting workspace before your agent runs.
- Every later step records its number (`n`), `name`, 64-character hex `root` hash, cumulative `effects` count, and optional `actor` / `parent_id` for multi-agent or nested workflows.
- Because unchanged subtrees share the same hash, `zyg diff run.zip 0 1` skips matching folders instantly and only walks what changed.

## Effects vs. Inputs

Understanding the difference between **effects** and **inputs** makes record/replay click right away:

| Concept | What it is | What happens during replay |
|---|---|---|
| **Effect** | An unpredictable answer your agent gets at runtime (LLM reply, HTTP response, clock, tool output) | Served from the recorded journal in order — the recorded API is not called again |
| **Input** | External files your agent starts with (repository files, fixtures) | Restored from the bundle's snapshot — the original host directory is not read |

## Multi-Agent Runs & Scheduling

When multiple actors or concurrent tools run together, Zygote tags each effect and step with an `actor` name (and optional `parent_id`):

- The harness gives each actor its own ordered queue so one waiting actor doesn't block others.
- During recording, Zygote saves both per-actor sequence numbers and the global interleaving order.
- During replay, `journal.Replayer` coordinates concurrent actors in strict recorded order (with a deadlock timeout).

## Recording Bundles

A single-run bundle is a standard `.zip` file containing:

- `trace.json` — run metadata, step checkpoints, and the effect log.
- `objects/<blake3-hex>` — deduplicated file blobs, Merkle trees, chunk manifests, and large spilled effect values (`> 32 KiB` by default).
- Optional `signature` entry (detached Ed25519 signature) or an outer `age` encryption wrapper.

## Divergence Classes

When a replay doesn't match the original recording, Zygote stops at the first difference and labels why:

| Class | Plain-English meaning |
|---|---|
| `world-mismatch` | Your agent got the exact same answers, but wrote different files at step `N` — your code changed. |
| `effect-mismatch` | Your agent asked for a different `(op, key)` than recorded — your prompt or control flow changed. |
| `step-mismatch` | Your agent closed a step with a different name, or stopped early before finishing all recorded steps. |
| `exhausted` | Your agent asked for more effects or steps than exist in the recording. |
| `missing-object` | A required file or tree hash is missing from the bundle. |
| `uninstrumented` | Divergence came from nondeterminism outside the recorded boundary. |

## What Replay Verifies (and What It Doesn't)

Zygote checks everything that passes through the harness or Go `trace` API: recorded effect requests, step names, and virtual filesystem hashes. Uninstrumented randomness (like calling the system clock directly or iterating a map in random order) only shows up if it changes an effect request, step name, or VFS file. Direct writes to the host disk or direct network calls outside the harness can still happen unless you isolate the process externally.
