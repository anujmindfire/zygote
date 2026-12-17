---
id: index
title: Core Concepts
sidebar_label: Core Concepts
slug: /core-concepts
---

# Core Concepts

Zygote combines a content-addressed virtual filesystem (`vfs`), an ordered effect log (`journal`), a step/bundle engine (`trace`), and a JSON-RPC 2.0 stdio protocol (`harness`).

## Virtual Filesystem & Content-Addressed Storage

- **BLAKE3 hashing:** Every file blob and directory tree is addressed by its 32-byte BLAKE3-256 digest (`vfs.Hash`). Identical content always produces the same hash regardless of write order or machine.
- **Canonical Merkle trees:** A directory is serialized with entries sorted lexicographically by name (`vfs.Tree.Encode`). Changing one file in a 100,000-file world rewrites only the ancestor path (`O(depth)`), sharing every unchanged subtree.
- **Copy-on-write worlds (`vfs.World`):** A `World` holds a store reference and a single 32-byte root hash.
- **Immutable snapshots (`vfs.Snapshot`):** Capturing a snapshot (`w.Snapshot()`) or forking a world (`vfs.Fork(store, snap)`) is an `O(1)` struct copy — no file bytes are copied.

## Steps, Checkpoints, and World Hashes

A **step** is a named checkpoint in a run:

- Step `0` (`init`) captures the initial workspace state before the agent runs.
- Each subsequent `step` records its sequence number `n`, `name`, 64-hex-character `root` (world hash), cumulative `effects` count, optional `actor`, and optional `parent_id` for nested step hierarchies.
- Comparing two steps (`zyg diff run.zip 0 1`) skips any subtree whose hash matches, making diff cost proportional to changed paths.

## Effects vs. Inputs

Conflating **effects** and **inputs** is the most common record/replay bug:

| Concept | What it represents | Replay behavior |
|---|---|---|
| **Effect** | A nondeterministic answer returned to the agent (model response, clock, HTTP response, tool output) | Substituted from the recorded journal in order; live API is never called |
| **Input** | External state the agent consumes but did not compute (initial repository, fixture files) | Restored from the bundle's content-addressed snapshot; original directory is never read |

## Actors, Nested Steps, and Scheduling

Multi-agent and concurrent tool runs tag effects and steps with an `actor` identifier and optional `parent_id`:

- The harness server dispatches requests onto per-actor FIFO queues so an actor waiting on the replay scheduler does not block other actors.
- During recording, Zygote captures per-actor sequence numbers and the global interleaving schedule.
- During replay, `journal.Replayer` enforces `SchedulerStrict` by default, coordinating concurrent actors to match the recorded interleaving order (with timeout protection against deadlocks).

## Recording Bundles

A single-run bundle is a standard ZIP archive containing:

- `trace.json` — manifest with metadata, step list (or nested step tree), and effect entries.
- `objects/<blake3-hex>` — content-addressed blobs, Merkle trees, CDC chunk manifests, and large spilled effect values (> 32 KiB by default).
- Optional `signature` entry (detached Ed25519 signature) or outer `age` encryption envelope.

## Divergence Classifications

When replay does not match the recording, Zygote stops at the first divergence and classifies it (`journal.DivergenceClass`):

| Class | Meaning |
|---|---|
| `world-mismatch` | Same effects, different world hash at step `N` — agent logic changed |
| `effect-mismatch` | Agent requested a different `(op, key)` than recorded — prompt or control flow changed |
| `step-mismatch` | Agent closed a step with a different name than recorded (or stopped early) |
| `exhausted` | Agent requested more effects or steps than were recorded |
| `missing-object` | Required content-addressed object is missing from the bundle/store |
| `uninstrumented` | Divergence caused by nondeterminism outside the recorded boundary |

## Deterministic Execution Boundaries

Zygote verifies instrumented harness effects and recorded virtual filesystem (`vfs.World`) state at each step boundary. Uninstrumented nondeterminism (wall-clock calls, unsynchronized map iteration, or external state) is only detected if it alters an instrumented effect request, step name, or VFS world hash. Direct host filesystem writes, direct network calls, or other side effects performed outside the harness or VFS boundary can occur without detection unless isolated externally.
