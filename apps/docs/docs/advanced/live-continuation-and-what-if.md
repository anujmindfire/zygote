---
id: live-continuation-and-what-if
title: Live Continuation & What-If Replay
sidebar_label: Live Continuation & What-If
---

# Live Continuation & What-If Replay

Zygote supports two advanced replay workflows: **partial replay with live continuation** (FR-5.10) and **in-memory what-if effect substitution** (FR-5.7).

## Partial Replay with Live Continuation

Live continuation replays and verifies recorded steps `0..K`, then seamlessly transitions to live recording from step `K` onwards into a **new** bundle without modifying the original bundle.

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
    Live-->>Harness: Export continued-run.zip (original untouched)
```

### Command

```bash
TEST_OUTPUT="New report from live continuation" \
zyg replay recordings/first-run.zip \
  --agent "python3 $(pwd)/agents/agent.py" \
  --until 1 \
  --continue-live \
  -o recordings/continued-run.zip \
  --json
```

### Behavior & Guarantees

- **Prefix verification:** Every step and effect up to `--until K` is replayed and verified. If divergence occurs before step `K`, Zygote exits with code `1` and writes **no** output bundle.
- **Checkpoint preservation:** At step `K`, the live `vfs.World` is forked from the verified snapshot at step `K`. Subsequent `fs.read` and `fs.list` calls observe the exact checkpoint filesystem state, and new `fs.write` / `input` / `effect` / `step` calls are recorded into the output bundle.
- **Full extended harness support:** `fs.read`, `fs.write`, `fs.list`, `input`, `done`, streamed chunk effects, and actor/nested steps work across both phases.
- **Fail-closed materialisation:** During CLI `--continue-live`, `materialise` RPCs fail closed because no host materialisation root is configured (`NFR-4.1`).
- **Original bundle immutability:** `-o` must resolve to a distinct output file (relative/absolute aliases, normalized paths, symlinks, symlinked parent directories, and hard links pointing to the input bundle are rejected with exit `3` before opening or modifying the file).
- **Provenance metadata:** The new bundle records `continued_from_bundle` and `continued_from_step` in `trace.json` metadata.
- **Redaction & encryption:** Applies `--policy` (default `.zygote/redact.yaml`, fail-closed) and optional `--encrypt` flags before writing `-o`.

### JSON Output (`--json`)

```json
{
  "status": "continued",
  "continued_from_step": 1,
  "output": "recordings/continued-run.zip",
  "steps": 3
}
```

Verify and replay the continued bundle deterministically:

```bash
zyg verify recordings/continued-run.zip
TEST_OUTPUT="New report from live continuation" \
  zyg replay recordings/continued-run.zip --agent "python3 $(pwd)/agents/agent.py"
```

## What-If Replay (`--substitute`)

Test how your agent reacts to an alternative recorded effect without editing the bundle on disk:

```bash
printf 'Counterfactual model answer' > /tmp/alt-answer.txt

zyg replay recordings/first-run.zip \
  --agent "python3 $(pwd)/agents/agent.py" \
  --substitute 0=/tmp/alt-answer.txt \
  --json
```

- `--substitute <seq>=<file>` replaces the recorded bytes of effect sequence `<seq>` **strictly in memory**; the original bundle is never modified.
- Because the agent receives different bytes, downstream filesystem state typically changes and surfaces as a `world-mismatch` divergence (exit `1`), showing the exact step impacted by the counterfactual answer.
- Invalid syntax (missing `=`, negative `<seq>`, unreadable `<file>`) fails closed with exit code `3`.
