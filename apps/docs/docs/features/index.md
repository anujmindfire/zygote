---
id: index
title: Features
sidebar_label: Features
slug: /features
---

# Features

Here is a quick tour of everything Zygote can do — from recording your first run to gating pull requests in CI.

## Recording and Inspecting

`zyg record` snapshots your `--dir` folder as step `0` (`init`), runs your agent over stdio JSON-RPC 2.0, records every effect and checkpoint, scans for secrets (`.zygote/redact.yaml`), and saves a portable `.zip` bundle.

```bash
mkdir -p recordings
# Record with zstd compression and automatic steps derived from tool effects
zyg record --dir ./workspace --agent "python3 $(pwd)/agents/agent.py" \
  --compress --auto-step -o recordings/run.zip

# Inspect steps, metadata, effects, diffs, or restore a step to disk
zyg steps recordings/run.zip
zyg inspect recordings/run.zip --meta --effects
zyg diff recordings/run.zip 0 1
zyg fork recordings/run.zip 1 --into ./restored-step-1
```

## Deterministic Replay and Divergence

`zyg replay` runs your agent again while feeding it the recorded harness effects from the bundle and checking each step's BLAKE3 root hash. *(If you need strict network blocking, run replay in an isolated container or network namespace.)*

```bash
zyg replay recordings/run.zip --agent "python3 $(pwd)/agents/agent.py" --json
```

- **Match (exit `0`):** `{"status":"match"}`
- **Divergence (exit `1`):** `{"status":"diverged","class":"world-mismatch","step":1,"message":"..."}`
- **Invalid bundle (exit `2`)** or **Harness/usage error (exit `3`):** `{"status":"error","message":"..."}`

## Live Continuation

Need to debug step 20 without re-running steps 1 through 19 live? Live continuation replays and verifies steps `0..K`, then smoothly switches to live recording into a **new** bundle while leaving your original bundle untouched:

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
# Replay prefix steps 0..1 from recordings/run.zip, then switch to live recording for step 2
# (using an agent that reads REPORT_OVERRIDE when writing a post-checkpoint file)
REPORT_OVERRIDE="Updated report from live continuation" \
zyg replay recordings/run.zip \
  --agent "python3 $(pwd)/agents/agent.py" \
  --until 1 --continue-live \
  -o recordings/continued.zip --json
```

- Supports `fs.read`, `fs.write`, `fs.list`, `input`, `done`, streamed chunks, and multi-actor/nested steps across both phases.
- Keeps the exact workspace state at step `K` and records provenance metadata (`continued_from_bundle`, `continued_from_step`).
- Stops safely if anything diverges before step `K` (exit `1`, no output file written) and blocks `materialise` RPCs.

## What-If Replay

Curious how your agent would behave if a model or tool had returned a different answer? Swap out a single recorded effect in memory with `--substitute` — the original `.zip` is never touched:

```bash
printf 'Alternative model answer' > /tmp/alt.txt
zyg replay recordings/run.zip \
  --agent "python3 $(pwd)/agents/agent.py" \
  --substitute 0=/tmp/alt.txt --json
```

## Multi-Run Archives (`merge` & `split`)

Bundle multiple recordings into one deduplicated archive so shared files are only stored once:

```bash
zyg merge -o corpus.zip recordings/run-a.zip recordings/run-b.zip
zyg split corpus.zip -o ./extracted-runs
```

## Corpus Verification and Approvals

Turn your saved recordings into a parallel CI regression suite with Markdown PR summaries and expected-divergence approvals:

```bash
zyg verify --corpus ./recordings \
  --agent "python3 $(pwd)/agents/agent.py" \
  -j 4 --markdown report.md --json

# Approve an intentional behavior change in <corpus>/.zygote/approvals.yaml
zyg verify --corpus ./recordings \
  --agent "python3 $(pwd)/agents/agent.py" \
  --approve run-a.zip --reason "Updated output format in PR #42"
```

## Cross-Language SDKs & MCP

- **SDKs:** Use the [Go Library](/docs/sdk/go) directly, or connect [Python](/docs/sdk/python) and [TypeScript](/docs/sdk/typescript) agents over stdio JSON-RPC 2.0 (bundles work across languages).
- **MCP:** Expose ten root-confined agent tools (`run.*`, `world.*`, `replay.verify`) via `zyg mcp --root <dir>` — see [MCP Integration](/docs/mcp).
