# Concurrency Model Design Note (SRS OD-4 / M3-P7)

**Status:** Implemented in M4-P6 (`#61`) — originally authored as M3-P7 Spike Design Note
**Issue:** [#70](https://github.com/mindfire-test/zygote/issues/70), [#61](https://github.com/mindfire-test/zygote/issues/61)
**Scope:** Historical M3 design note; per-actor journals, recorded interleaving, and per-actor harness queues are now implemented in `journal/` and `harness/`.

---

## 1. Problem Statement

Today, Zygote records effects into a single, strictly ordered sequence (`Recording.Effects []journal.Entry`, SRS §8.6). When an agent runs parallel tool calls or spawns concurrent sub-agents, two goroutines/tasks can submit effects in a nondeterministic order across runs. Under a single global queue, replaying the same logical agent can spuriously fail with `effect-mismatch` purely due to thread scheduling.

SRS OD-4 specifies the target model: **per-actor journals plus a recorded interleaving schedule, replayed by a deterministic scheduler**.

---

## 2. Actor Identification (Harness Protocol & MCP)

### 2.1 Stdio JSON-RPC 2.0 Harness Protocol
Add an optional `actor` string field (with `thread_id` accepted as a backwards-compatible alias if present) to `EffectParams` and `StepParams`:

```json
{
  "jsonrpc": "2.0",
  "id": 7,
  "method": "effect",
  "params": {
    "actor": "subagent-search",
    "op": "tool:search",
    "key": "query=zygote",
    "value": "cmVzdWx0"
  }
}
```

- **Defaulting rule:** When `actor` is omitted or empty (`""`), it normalizes to the implicit default actor (`"default"`), preserving 100% compatibility with existing single-actor Go, Python, and TypeScript clients.
- **Naming constraints:** Actor IDs are opaque UTF-8 strings (e.g., `"main"`, `"worker-1"`, `"tool-call-3"`). They must be deterministic across replays of the same agent code (e.g., derived from logical task/sub-agent role, never from random UUIDs or OS thread IDs).

### 2.2 MCP Server (`zyg mcp`)
Add an optional `actor` string parameter to `run.effect` and `run.step` tool input schemas:
- Omitting `actor` defaults to `"default"`.
- Multi-agent MCP orchestrators pass a stable `actor` identifier per delegated sub-agent or parallel tool worker.
- `run.export` and `replay.verify` require no new parameters; actor metadata flows transparently through `Recording`.

---

## 3. Journal, Interleaving, and Bundle Format (SRS §9 Compatibility)

Under SRS §9, all v1 format changes must be **strictly additive** so existing single-actor bundles remain valid and unchanged.

### 3.1 Additive Fields in `trace.json`
1. **`journal.Entry`** gains two optional fields (`omitempty`):
   - `actor` (`string`): canonical actor ID that produced the effect (omitted for single-actor legacy entries, which normalize to `"default"`).
   - `actor_seq` (`int`): 0-based monotonic sequence number within that actor's own stream (`0, 1, 2, ...`).
2. **`trace.Step`** gains one optional field (`omitempty`):
   - `actor` (`string`): actor that closed the step boundary (omitted when default).
3. **Global `Recording.Effects` ordering IS the recorded interleaving:**
   - Each entry keeps its global `seq` (`0, 1, 2, ...`), which defines the exact recorded interleaving order `[e_0.actor, e_1.actor, ...]`.
   - Per-actor streams are projected directly from `Recording.Effects` by grouping entries by normalized `actor` in `actor_seq` order—avoiding duplicate storage while keeping RFC 8785 canonical JSON deterministic.

```json
{
  "effects": [
    { "seq": 0, "actor": "agent-a", "actor_seq": 0, "op": "model", "key": "p1", "value": "YT0x" },
    { "seq": 1, "actor": "agent-b", "actor_seq": 0, "op": "tool:fetch", "key": "u1", "value": "Yj0x" },
    { "seq": 2, "actor": "agent-a", "actor_seq": 1, "op": "tool:write", "key": "f1", "value": "YT0y" }
  ]
}
```

### 3.2 Backwards Compatibility (§9)
- Single-actor bundles omit `actor` and `actor_seq` (or set `actor: ""`), so existing bundles parse with zero migration and hash identically.
- Older readers ignore unknown fields if they follow additive JSON decoding; `spec/v1/schema.json` (M4-P1 `#56`) will declare `actor` and `actor_seq` as optional properties.

---

## 4. Deterministic Replay Scheduling & Per-Actor Divergence

### 4.1 Two Scheduler Modes
1. **Strict Scheduler (`SchedulerStrict`, default for multi-actor runs):**
   - Replays effects in the exact recorded global interleaving `[schedule[0], schedule[1], ...]`.
   - When actor `B` requests its next effect while `schedule[cursor]` is actor `A`, actor `B` blocks on a broadcast condition/channel until actor `A` completes and advances `cursor`.
   - A bounded wait timeout (fail-closed, PR-2) prevents indefinite hangs if actor `A` never arrives (reporting `effect-mismatch` / scheduling timeout naming both the expected actor `A` and waiting actor `B`).
2. **Relaxed Scheduler (`SchedulerRelaxed`, opt-in):**
   - Serves each actor independently from its own `actorStreams[actor][actorPos[actor]]` queue without cross-actor blocking.
   - Useful when actors touch disjoint state and global interleaving does not affect world hashes.

### 4.2 Harness Transport Requirement (Critical!)
A **single-goroutine serial `Server.Serve()` loop cannot run `SchedulerStrict` over stdio**:
- If actor `B`'s JSON-RPC request arrives on `stdin` before actor `A`'s, a synchronous `handleRequest` blocks inside `ReplayWithActor("B", ...)` waiting for `A`, which prevents `Serve()` from reading `A`'s line off `stdin`—causing a guaranteed deadlock until timeout.
- **Required M4-P6 design:** `harness.Server` must decouple `stdin` reading from request execution using **per-actor request queues** (one worker goroutine per actor, synchronized writes to `stdout` via a mutex). Each actor's requests stay strictly FIFO while blocked actors never stall `stdin` reading for other actors.

### 4.3 Per-Actor Divergence Reporting (FR-5.5)
Extend `journal.DivergenceError` with an optional `Actor string` field (`json:"actor,omitempty"`):
- `effect-mismatch`: includes `actor`, `actor_seq`, expected `(op, key)`, and actual `(op, key)`.
- `exhausted`: specifies whether the global schedule or a specific actor's stream was exhausted.
- `world-mismatch` / `step-mismatch`: attributes the diverging step to the reporting `actor` (if non-default).

---

## 5. Interaction with Existing Features

| Feature | Interaction & Design Rule |
| :--- | :--- |
| **Single-Actor Recordings** | `actor == ""` normalizes to `"default"`. Single-actor streams have a trivial schedule `["default", ...]` and behave identically to M1/M2/M3 replay with zero overhead. |
| **Auto-Step (FR-3.9)** | When `auto_step` is enabled, a `tool:*` effect closes an auto-step attributed to that effect's `actor`. `RunRecorder` must guard `steps`, `stepBase`, and `meta` with a `sync.Mutex` so concurrent actors closing steps cannot race. |
| **Streaming Chunks (FR-2.8)** | `chunks []int` remains attached to the individual `journal.Entry` (per actor, per effect). Chunk boundaries are preserved independently per actor stream. |
| **CAS Effect Values (FR-2.9)** | `value_ref` and `value_size` remain per-entry; `effectValue(store, entry)` resolves CAS blobs transparently regardless of `actor`. |
| **Nested Steps (M4-P7 `#62`)** | Combines naturally: a parent step on `"main"` can own child steps attributed to `"subagent-1"` and `"subagent-2"`. |

---

## 6. Open Risks & Recommendations for M4-P6 (`#61`)

1. **Deadlock in Strict Mode over Stdio (High Risk):**
   - *Mitigation:* Implement per-actor worker queues in `harness/server.go` before enabling `SchedulerStrict` over stdio; add a `-race` test where Actor B sends its JSON-RPC request before Actor A over an `io.Pipe` and assert clean deterministic completion without timeout.
2. **Data Races on `RunRecorder` / `vfs.World` (High Risk):**
   - *Mitigation:* Add a `sync.Mutex` to `trace.RunRecorder` (and audit `vfs.World` concurrent mutation semantics, or serialize world writes per step) so concurrent actors pass `go test -race ./...`.
3. **Nondeterministic Actor IDs in User Agents (Medium Risk):**
   - *Mitigation:* Document clearly in client SDKs (Go/Python/TS) that actor IDs must be logical and deterministic (not random UUIDs or OS PIDs/TIDs).
4. **Recommendation:** Ship M4-P6 with `SchedulerStrict` as the default for multi-actor bundles (backed by per-actor harness queues), `SchedulerRelaxed` as an explicit option, full `-race` test coverage across stdio and Go APIs, and additive `spec/v1` schema updates.
