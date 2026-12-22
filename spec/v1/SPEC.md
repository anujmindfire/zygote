# zygote Format Specification — v1

**Document Status:** Standard (M4)
**Version:** 1.0.0
**License:** CC-BY-4.0
**Date:** 2026-11-16

---

## 1. Overview

`zygote` (`zyg`) records what an AI agent did, replays it deterministically elsewhere, and enables forking from any checkpoint step.

This specification formally defines:
1. **Canonical Binary Tree Encoding** for content-addressed directory trees (§2)
2. **Canonical JSON Manifest Schema** per RFC 8785 for `trace.json` (§3)
3. **Bundle Container Layout** for portable `.zip` archives (§4)
4. **Harness Protocol** (JSON-RPC 2.0 over line-delimited `stdio`) (§5)
5. **Divergence Taxonomy & Verification Semantics** (§6)
6. **Compatibility & Conformance Criteria** (§7)

Any third-party tool adhering to this specification can read, verify, replay, and generate valid Zygote artifacts without relying on the Go reference implementation.

---

## 2. Canonical Binary Tree Encoding

A world state filesystem is structured as a Merkle tree of content-addressed nodes.
- **Blobs** are raw file content stored by their cryptographic digest.
- **Trees** represent directory nodes containing zero or more directory entries.

### 2.1 Cryptographic Hash Function
- **Algorithm:** **BLAKE3-256** (`lukechampine.com/blake3`), producing a fixed 32-byte hash value.
- **Empty Tree Root:**
  The empty tree (`Tree{}`) has an established constant hash value (the BLAKE3 hash of 4 zero bytes `0x00000000`):
  ```
  ec2bd03bf86b935fa34d71ad7ebb049f1f10f87d343e521511d8f9e6625620cd
  ```
  The empty tree is never serialized to the object store; creating an empty world requires zero I/O.

### 2.2 Entry Structure
Each entry in a tree represents either a regular file (`KindFile = 0`) or a subdirectory (`KindDir = 1`):

| Field | Type | Encoding | Description |
|---|---|---|---|
| `name_len` | `uint16` | Big-endian unsigned 16-bit integer | Byte length of `name` |
| `name` | `[]byte` | UTF-8 bytes (length `name_len`) | Filename/directory entry name |
| `kind` | `uint8` | Byte (`0x00` = file, `0x01` = directory) | Type of entry |
| `mode` | `uint32` | Big-endian unsigned 32-bit integer | POSIX permission bits (`0o777` mask) |
| `size` | `uint64` | Big-endian unsigned 64-bit integer | File size in bytes (0 for directories) |
| `hash` | `[32]byte` | 32 raw bytes | BLAKE3 hash of content blob or child tree |

### 2.3 Tree Serialization Rules
A tree byte sequence is serialized with strictly deterministic ordering and layout:
1. **Header:** 4 bytes (`uint32` big-endian) representing `entry_count`.
2. **Entries:** Concatenation of encoded entries, ordered strictly in **ascending lexicographical order by entry `name`** (`bytes.Compare(a.Name, b.Name) < 0`).
3. **Strict Path Rules:**
   - Entry names must never contain `/` path separators.
   - Entry names `.` and `..` are strictly prohibited.
   - Symbolic links, sockets, fifos, and non-regular files are never followed or recorded.
   - No timestamps (mtime, ctime, atime) or system-specific metadata are preserved.

### 2.4 Hashing Tree Objects
The 32-byte hash of a tree is:
```
hash = BLAKE3-256(encoded_tree_bytes)
```
Because serialization is strictly canonical, identical directory contents always produce identical tree hashes regardless of file creation order or underlying filesystem.

---

## 3. Canonical JSON Manifest Schema (RFC 8785)

The manifest is written to `trace.json` within each run recording and bundle.

### 3.1 JSON Schema
```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "title": "ZygoteRecordingManifest",
  "type": "object",
  "required": [
    "version",
    "hash_algorithm",
    "producer",
    "has_raw_prompts",
    "steps",
    "effects"
  ],
  "properties": {
    "version": {
      "type": "integer",
      "enum": [1]
    },
    "hash_algorithm": {
      "type": "string",
      "enum": ["blake3", "sha256"]
    },
    "producer": {
      "type": "string",
      "description": "Identifier of writer tool or agent, e.g. zyg/v0.2.0"
    },
    "redaction_applied": {
      "type": "string",
      "description": "Optional name or digest of redaction policy applied"
    },
    "fidelity": {
      "type": "object",
      "required": ["tier"],
      "properties": {
        "tier": {
          "type": "string",
          "enum": ["A", "B", "C"]
        },
        "limitations": {
          "type": "array",
          "items": { "type": "string" }
        }
      }
    },
    "has_raw_prompts": {
      "type": "boolean",
      "description": "True if unredacted model inputs are retained"
    },
    "meta": {
      "type": "object",
      "additionalProperties": { "type": "string" }
    },
    "steps": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["n", "name", "root", "effects"],
        "properties": {
          "n": { "type": "integer", "minimum": 0 },
          "name": { "type": "string" },
          "root": {
            "type": "string",
            "pattern": "^[0-9a-f]{64}$",
            "description": "64-character lowercase hexadecimal BLAKE3 root hash"
          },
          "effects": { "type": "integer", "minimum": 0 },
          "actor": {
            "type": "string",
            "description": "Optional actor/thread identifier attributing the step"
          },
          "parent_id": {
            "type": "integer",
            "minimum": 0,
            "description": "Optional parent step ID (n) for hierarchical sub-agent steps"
          },
          "children": {
            "type": "array",
            "items": { "type": "object" },
            "description": "Nested child sub-steps executed under this step"
          },
          "metadata": {
            "type": "object",
            "additionalProperties": { "type": "string" }
          }
        }
      }
    },
    "effects": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["seq", "op", "key"],
        "properties": {
          "seq": { "type": "integer", "minimum": 0, "description": "Global interleaving sequence index" },
          "actor": { "type": "string", "description": "Actor/thread identifier" },
          "actor_seq": { "type": "integer", "minimum": 0, "description": "Per-actor monotonically increasing sequence index" },
          "op": { "type": "string" },
          "key": { "type": "string" },
          "value": {
            "type": "string",
            "description": "Standard Base64-encoded byte payload (omitted when stored out-of-line via value_ref)"
          },
          "value_ref": {
            "type": "string",
            "pattern": "^[0-9a-f]{64}$",
            "description": "Optional 64-character lowercase hex BLAKE3 hash referencing the raw payload blob in objects/"
          },
          "value_size": {
            "type": "integer",
            "minimum": 0,
            "description": "Uncompressed byte length of the payload referenced by value_ref"
          },
          "chunks": {
            "type": "array",
            "description": "Optional streaming chunk boundaries encoded as positive integer byte lengths partitioning the decoded payload (raw bytes after Base64-decoding value or reading value_ref); the sum of all lengths must equal the total payload byte length",
            "items": {
              "type": "integer",
              "minimum": 1
            }
          }
        }
      }
    }
  }
}
```

### 3.2 Canonicalization (RFC 8785)
Before computing manifest digests or applying digital signatures:
- JSON keys must be lexicographically sorted by **UTF-16 code units** (RFC 8785 §3.2.3).
- Whitespace between tokens is eliminated (no formatting spaces or newlines).
- Numbers are parsed as IEEE 754 binary64 and formatted per ECMAScript `Number.prototype.toString()` with `-0` normalized to `0` (RFC 8785 §3.2.2.3).
- String characters use minimal escaping (`\b`, `\f`, `\n`, `\r`, `\t`, `\"`, `\\`, `\u00xx` for remaining `U+0000`–`U+001F`), emitting `U+0020` and above (including `U+2028`/`U+2029`) as literal UTF-8 (RFC 8785 §3.2.2.2).

---

## 4. Bundle Container Layout

A Zygote bundle is a self-contained archive packaged using standard PKZIP 2.0 format (`.zip`).

### 4.1 Directory Structure
```
run.zip
├── trace.json
├── signature (optional, 64-byte raw Ed25519 signature over RFC 8785 canonical trace.json)
├── objects/
│   ├── <64-hex-blake3-hash-1>
│   ├── <64-hex-blake3-hash-2>
│   └── ...
```

### 4.2 Bundle Verification Rules
1. **Path Traversal Protection (NFR-4.1, NFR-4.3):**
   - Every entry path must start with either `trace.json`, `signature`, or `objects/<64-char-hex>`.
   - File names containing `..`, absolute paths starting with `/` or `\`, or entries writing outside the target world root must cause immediate rejection.
2. **Object Integrity Verification (FR-4.3, FR-4.10):**
   - For every object in `objects/<hex>`, the uncompressed object payload (decompressed via RFC 8878 Zstandard if prefixed with the 4-byte magic sequence `0x28 0xb5 0x2f 0xfd`) must be hashed with BLAKE3-256.
   - If `BLAKE3(uncompressed_payload) != hex`, the bundle must be rejected as corrupt (`ErrHashMismatch`).
3. **Step Reachability Verification (FR-4.4):**
   - For every step in `steps[]`, its `root` hash must be verified.
   - The root tree object must exist in `objects/`.
   - All subtrees and referenced file blobs must be recursively verified. Any missing referenced object must cause immediate rejection (`ErrMissingObject`).
4. **Attestation & Cryptographic Signature (FR-4.8, OD-7):**
   - When bundle signing is enabled, the manifest (`trace.json`) is canonicalized per RFC 8785 and signed using Ed25519.
   - The resulting 64-byte signature is stored at `signature` in the bundle archive.
   - Verifying tools configured with a public key must verify the signature against the RFC 8785 canonicalized manifest; any mismatch or missing signature must cause immediate rejection with exit code 2.

### 4.3 Object Compression & Performance Trade-offs (FR-4.10, NFR-5.3, §11.2)
CAS objects stored on disk (`DiskStore`) or bundled in `run.zip` may optionally be compressed using Zstandard (`zstd` per RFC 8878):
- **Magic Header:** Compressed objects start with the 4-byte magic sequence `0x28 0xb5 0x2f 0xfd`.
- **Transparent Read:** All readers (stores, bundles, replay, inspect, verify) automatically detect and decompress compressed objects on read without requiring special flags.
- **Bundle Packaging Method:** When an object is compressed with Zstandard inside a zip bundle, its zip entry header method is set to `Stored` (`0`), eliminating redundant Deflate compression.

### 4.4 Extensions: Content-Defined Chunking (CDC), Multi-Run Archives & Encryption
- **CDC Large Files (FR-1.12):** Files ≥ 256 KiB may be stored as a chunk manifest blob prefixed with the 5-byte magic header `ZYGC\x01` followed by big-endian `uint32` chunk count and `N × 32`-byte BLAKE3 chunk hashes. Readers reassemble chunks transparently up to `MaxChunkedFileSize` (256 MiB).
- **Multi-Run Archives:** `zyg merge` produces a zip containing `runs.json` (`{"version":1,"format":"zygote-multi-run","runs":[{"name":"...","manifest":"runs/<name>/trace.json"}]}`), per-run manifests `runs/<name>/trace.json`, and a single deduplicated `objects/` store. Detached Ed25519 signatures on signed input bundles are not preserved across `merge`/`split`.
- **Bundle Encryption (FR-9.6):** Bundles may be wrapped as standard `age` (`age-encryption.org/v1`) X25519 or scrypt ciphertexts; decrypted bytes are bounded by `maxZipTotalBytes` (1 GiB).
- **Extended Harness RPCs (SRS §5.3):** In addition to core `handshake`, `effect`, and `step`, the stdio JSON-RPC server supports optional `input`, `fs.read`, `fs.write`, `fs.list`, `materialise`, and `done` methods (all failing closed on protocol/handler errors).

---

## 5. Harness Protocol Specification (IF-3)

The Harness protocol enables any external programming language (Python, TypeScript, Rust, etc.) to participate in record and replay without network ports or specialized daemon dependencies.

### 5.1 Transport
- **Framing:** Line-delimited JSON-RPC 2.0 over standard I/O (`stdin` / `stdout`).
- **Parent Process:** Zygote (`zyg record` or `zyg replay`).
- **Child Process:** Agent program.
- **Log Demuxing:** Any line emitted on `stdout` by the child that cannot be parsed as valid JSON-RPC 2.0 is forwarded directly to `stderr` as agent diagnostic logging, preserving protocol integrity.

### 5.2 JSON-RPC 2.0 Methods

#### 1. `handshake`
Negotiates protocol version at the start of the execution.
- **Params:** `{"version": 1}`
- **Result:** `{"version": 1}`
- **Semantics:** If versions do not match or cannot be negotiated, execution fails closed.

#### 2. `effect`
Interception boundary for non-deterministic external calls (LLM completions, random generation, clocks, HTTP calls, tools).
- **Params:**
  ```json
  {
    "op": "model",
    "key": "prompt-hash-or-id",
    "value": "base64-bytes-on-record",
    "actor": "worker-1",
    "thread_id": "optional-alias-for-actor"
  }
  ```
- **Result:**
  ```json
  {
    "value": "base64-bytes-returned"
  }
  ```
- **Semantics:**
  - **Actor Alias:** `thread_id` is an accepted alias for `actor`. If both `actor` and `thread_id` are non-empty, `actor` takes precedence.
  - **On Record:** Agent invokes external effect, sends value to harness. Harness appends to per-actor journal stream and global interleaving schedule, returning the value.
  - **On Replay:** Agent calls harness with `op`, `key`, and optional `actor`. In `SchedulerStrict` (default), harness coordinates requests via the recorded interleaving schedule, waiting for the designated actor's turn. If matching, harness returns recorded `value` (the external function is **never invoked**). If mismatched or exhausted, harness aborts and triggers divergence.

#### 3. `step`
Marks a logical checkpoint boundary and compares or captures world state.
- **Params:**
  ```json
  {
    "name": "plan_phase",
    "actor": "worker-1",
    "thread_id": "optional-alias-for-actor",
    "parent_id": 0
  }
  ```
- **Result:**
  ```json
  {
    "match": true,
    "expected": "hex-snapshot-hash",
    "actual": "hex-snapshot-hash"
  }
  ```
- **Semantics:**
  - **Actor Alias:** `thread_id` is an accepted alias for `actor`. If both `actor` and `thread_id` are non-empty, `actor` takes precedence.
  - **On Record:** Harness snapshots the current Virtual File System root hash, captures step boundary, and records optional actor attribution and hierarchical parent step ID (FR-3.10).
  - **On Replay:** Harness compares the replayed root hash, actor, and parent ID against the recorded step boundary. If unequal, triggers `world-mismatch` or `step-mismatch`.

### 5.3 Multi-Actor Concurrency & Interleaving Model (OD-4, §8.6)
In multi-agent and multi-threaded agent systems, concurrent actors submit non-deterministic effects in interleaved order:
1. **Per-Actor Streams:** Each actor's effects form an independent, ordered sequence with `actor_seq` (0, 1, 2...).
2. **Recorded Interleaving Schedule:** The global effect log preserves the exact interleaving order `seq` (0, 1, 2...).
3. **Deterministic Replay Scheduler:** The harness server dispatches incoming requests into per-actor FIFO queues so that waiting for one actor's scheduled turn in `SchedulerStrict` never blocks reading requests from other actors. Concurrent actors whose requests arrive out of order across threads are serialized into the recorded interleaving schedule, provided each actor submits its own requests in order and actors do not deadlock on external synchronization outside the harness.

### 5.4 What-If Replay with Effect Substitution (FR-5.7)
What-if replay allows evaluating alternate agent behavior by substituting an effect value in memory (`zyg replay <bundle> --substitute <seq>=<file>`):
1. **In-Memory Only:** The substitution occurs strictly in memory during replay. The original bundle archive and storage objects are never mutated (PR-2).
2. **Streaming Chunk Invalidation:** If the original effect had streaming chunks (FR-2.8), they are cleared for the substituted value.
3. **Purity Preservation:** Replay stays pure (PR-1, FR-5.4) with zero model or network calls. Steps before the substituted effect must match. Divergence downstream is reported at the exact step where world hash or effect sequence differs.
4. **Stable Schema:** Replay machine-readable JSON output (`--json`) includes substitution details (`seq` and `bytes`) while keeping the schema backwards-compatible and stable (FR-5.6).

---

## 6. Divergence Taxonomy & Verification Semantics

### 6.1 Definition of Match
A replay produces a **`match`** verdict if and only if all of the following hold:
1. **Effect equivalence:** Every effect requested during replay matches the recorded `(op, key)` (and actor interleaving schedule) without exhausting the effect log.
2. **Step & world equivalence:** Every recorded step is reached in order with matching step `name`, `root` world hash, `actor`, and `parent_id`.
3. **Completeness & clean exit:** The agent exits cleanly (exit status `0`) and **every** step in the recording has been verified. An agent that exits early after fewer steps than recorded does **not** match and fails with `step-mismatch`.

When replaying a run, Zygote checks both the effect sequence and world state snapshots. Any deviation is reported at the exact first step of divergence with one of the following canonical classifications:

| Divergence Class | Code | Meaning | Common Cause |
|---|---|---|---|
| `effect-mismatch` | `effect-mismatch` | Different `op` or `key` requested at position | Prompt template or tool parameters modified |
| `world-mismatch` | `world-mismatch` | Identical effects, but resulting world hash differs | Agent code or business logic modified |
| `step-mismatch` | `step-mismatch` | Next step name differs from recording, or replay ended before all recorded steps ran | Agent control flow, loop logic, or early exit changed |
| `exhausted` | `exhausted` | Agent requested more effects than recorded | Agent is performing additional work |
| `missing-object` | `missing-object` | Required blob or tree missing from bundle | Truncated, tampered, or over-redacted bundle |
| `uninstrumented` | `uninstrumented` | Divergence with no corresponding code change | Uninstrumented source of non-determinism |

### 6.2 CLI Exit Codes
`zyg replay` and `zyg verify` use the following exit codes (in corpus mode with mixed results, the highest exit code wins):

| Exit Code | Meaning |
|---|---|
| `0` | **Match:** Every recorded step matched (or, in `zyg verify --corpus`, every recording matched or matched an approval). |
| `1` | **Diverged:** An unapproved divergence was detected during replay. |
| `2` | **Invalid input or bundle:** Bundle is unreadable, corrupt, undecryptable, missing `trace.json`, fails Ed25519 signature verification, exceeds resource limits, or an empty corpus / invalid flag combination was provided. |
| `3` | **Harness or runtime error:** Missing required `--agent`, agent failed to start or exited non-zero, stdio harness protocol error, per-recording timeout, or unreadable corpus / invalid approvals file. |

### 6.3 Machine-Readable JSON Output (`--json`)
When `zyg replay --json` is enabled, **every** exit path emits a single JSON object on `stdout`:

- **Match (exit `0`):**
  ```json
  {
    "status": "match",
    "substitution": { "seq": 0, "bytes": 12 }
  }
  ```
  (`substitution` is omitted when `--substitute` is not used.)

- **Diverged (exit `1`):**
  ```json
  {
    "status": "diverged",
    "class": "world-mismatch",
    "step": 2,
    "message": "world hash mismatch at step 2 (\"patch\")",
    "diff": [
      { "kind": "modified", "path": "src/fetch.go" }
    ],
    "substitution": { "seq": 0, "bytes": 12 }
  }
  ```
  (`diff` and `substitution` are omitted when empty/unused.)

- **Error (exit `2` or `3`):**
  ```json
  {
    "status": "error",
    "message": "human-readable error description"
  }
  ```

---

## 7. Conformance Requirements

A conforming implementation of Zygote:
1. Must correctly decode and encode canonical trees per §2 and match the reference BLAKE3 hash vectors in `spec/conformance/trees/`.
2. Must validate bundles per §4, accepting valid bundles and rejecting corrupt, truncated, or traversal bundles matching fixtures in `spec/conformance/bundles/`.
3. Must reproduce the exact divergence classification verdicts on replaying recordings in `spec/conformance/recordings/`.
4. Must pass all test vectors in `spec/conformance/` without error.
5. Must validate Source adapters against the Adapter Conformance Suite (`source/conformance` or `spec/conformance/adapter`, FR-7.8).

---

## 8. Source Adapter Conformance (FR-7.8, §8.5, §11.5)

To guarantee universal runtime-agnostic recording across sandboxes and environments (localdir, agentOS, E2B, Daytona, OCI):
1. **Load and Apply Roundtrip:**
   - `Load(ctx, w)` must faithfully ingest environment state into `vfs.World`.
   - `Apply(ctx, w)` must apply mutations from `vfs.World` back to the target sandbox or directory.
2. **Path Traversal Protection (FR-7.5, NFR-4.1):**
   - Adapters must strictly reject directory traversals (`..`), absolute path escapes, and null-byte injection during `Apply` with `source.ErrPathEscape`.
3. **Boundaries and Exclusions (FR-7.2, FR-7.3):**
   - Files exceeding `MaxFileSize` must be skipped and recorded in `ExcludedPaths`.
   - Paths matching `ExcludeGlobs` patterns must be skipped.
4. **Honest Fidelity Declaration (FR-7.7):**
   - Must export a valid `Fidelity` declaration with tier `TierA`, `TierB`, or `TierC`.
   - `limitations` must document non-captured capabilities (e.g., file permissions, transient memory, MaxFileSize, exclude globs).
5. **Context Responsiveness:**
   - Both `Load` and `Apply` must immediately abort when context is canceled.
