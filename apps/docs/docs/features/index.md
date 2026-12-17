---
id: index
title: Features
sidebar_label: Features
slug: /features
---

# Features

Zygote provides end-to-end capabilities for recording, replaying, inspecting, branching, and verifying AI agent runs.

## Recording and Inspecting

`zyg record` loads `--dir` as step `0` (`init`), launches your agent over the JSON-RPC 2.0 stdio harness, records every effect and world-state step, applies fail-closed secret redaction (`<dir>/.zygote/redact.yaml`), and writes a self-contained `.zip` bundle.

```bash
mkdir -p recordings
# Record with zstd compression and automatic step derivation from tool effects
zyg record --dir ./workspace --agent "python3 $(pwd)/agents/agent.py" \
  --compress --auto-step -o recordings/run.zip

# List steps, inspect metadata/effects, diff steps, and materialize a snapshot
zyg steps recordings/run.zip
zyg inspect recordings/run.zip --meta --effects
zyg diff recordings/run.zip 0 1
zyg fork recordings/run.zip 1 --into ./restored-step-1
```

## Deterministic Replay and Divergence

`zyg replay` re-executes your agent by substituting recorded harness effects in order from the bundle and verifying each step's 32-byte BLAKE3 Merkle root (use external process/container isolation if strict network blocking is required):

```bash
zyg replay recordings/run.zip --agent "python3 $(pwd)/agents/agent.py" --json
```

- **Match (exit `0`):** `{"status":"match"}`
- **Divergence (exit `1`):** `{"status":"diverged","class":"world-mismatch","step":1,"message":"..."}`
- **Invalid bundle (exit `2`)** or **Harness/usage error (exit `3`):** `{"status":"error","message":"..."}`

## Live Continuation

Replay and verify recorded steps `0..K`, then seamlessly switch to live recording from step `K` onwards into a new bundle while keeping the original bundle untouched (`FR-5.10`):

```mermaid
sequenceDiagram
    participant Agent
    participant Harness as ContinueHandler
    participant Replay as RunReplayer (0..K)
    participant Live as RunRecorder (K+1..N)

    Agent->>Harness: handshake(v1)
    Harness-->>Agent: version=1, mode="replay"
    Agent->>Harness: effect / fs.write / step(<=K)
    Harness->>Replay: Verify prefix & world hashes
    Replay-->>Harness: Step K matched -> Fork world at snap(K)
    Harness-->>Agent: StepResult(match=true, mode="live")
    Agent->>Harness: fs.read / fs.write / effect / step(>K)
    Harness->>Live: Record live mutations & effects
    Live-->>Harness: Export continued.zip (original untouched)
```

```bash
# Replay prefix step 0..1 from recordings/run.zip, then switch to live recording for step 2
# (using an agent that reads REPORT_OVERRIDE when writing a post-checkpoint file)
REPORT_OVERRIDE="Updated report from live continuation" \
zyg replay recordings/run.zip \
  --agent "python3 $(pwd)/agents/agent.py" \
  --until 1 --continue-live \
  -o recordings/continued.zip --json
```

- Supports the full extended harness (`fs.read`, `fs.write`, `fs.list`, `input`, `done`, streamed chunks, actor/nested steps).
- Preserves the exact checkpoint filesystem at step `K`; writes provenance metadata (`continued_from_bundle`, `continued_from_step`).
- Fails closed on divergence before step `K` (exit `1`, no output written) and rejects `materialise` RPCs (`NFR-4.1`).

## What-If Replay

Test counterfactual responses without modifying the recorded bundle by substituting a single effect's bytes in memory (`FR-5.7`):

```bash
printf 'Alternative model answer' > /tmp/alt.txt
zyg replay recordings/run.zip \
  --agent "python3 $(pwd)/agents/agent.py" \
  --substitute 0=/tmp/alt.txt --json
```

## Multi-Run Archives (`merge` & `split`)

Combine two or more bundles into a single deduplicated corpus archive where shared content-addressed objects are stored once:

```bash
zyg merge -o corpus.zip recordings/run-a.zip recordings/run-b.zip
zyg split corpus.zip -o ./extracted-runs
```

## Corpus Verification and Approvals

Replay an entire corpus directory or merged multi-run archive in parallel (`-j`) with Markdown PR reports and expected-divergence approvals:

```bash
zyg verify --corpus ./recordings \
  --agent "python3 $(pwd)/agents/agent.py" \
  -j 4 --markdown report.md --json

# Approve an intentional divergence into <corpus>/.zygote/approvals.yaml
zyg verify --corpus ./recordings \
  --agent "python3 $(pwd)/agents/agent.py" \
  --approve run-a.zip --reason "Updated output format in PR #42"
```

## Cross-Language SDKs & MCP

- **SDKs:** Embed the [Go Library](/docs/sdk/go), or connect [Python](/docs/sdk/python) and [TypeScript](/docs/sdk/typescript) agents over stdio JSON-RPC 2.0 (recordings are interoperable across languages).
- **MCP:** Serve ten root-confined agent tools (`run.*`, `world.*`, `replay.verify`) via `zyg mcp --root <dir>` — see [MCP Integration](/docs/mcp).
