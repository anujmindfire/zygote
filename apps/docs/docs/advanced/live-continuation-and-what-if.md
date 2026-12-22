---
id: live-continuation-and-what-if
title: Live Continuation & What-If Replay
sidebar_label: Live Continuation & What-If
---

# Live Continuation & What-If Replay

Once you have a recording, you don't just have to replay it passively — you can **branch a live run** from any checkpoint or **test a counterfactual answer** in memory.

## Live Continuation (`--until` + `--continue-live`)

Live continuation replays and verifies steps `0..K`, then seamlessly switches your agent into live recording mode from step `K` onward, saving the result into a **new** bundle while leaving the original untouched.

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

### Example Command

```bash
TEST_OUTPUT="New report from live continuation" \
zyg replay recordings/first-run.zip \
  --agent "python3 $(pwd)/agents/agent.py" \
  --until 1 \
  --continue-live \
  -o recordings/continued-run.zip \
  --json
```

### How It Works

- **Verified prefix:** Every step and effect up to `--until K` is replayed and checked. If anything diverges before step `K`, Zygote exits `1` and writes no output file.
- **Exact checkpoint handoff:** At step `K`, Zygote forks the workspace snapshot at step `K` and switches to live recording. Any `fs.read` or `fs.list` sees the exact checkpoint state, and new writes, effects, and steps are recorded into the new bundle.
- **Full harness support:** `fs.read`, `fs.write`, `fs.list`, `input`, `done`, streamed chunks, and multi-actor/nested steps all work across both phases.
- **Safe by default:** `materialise` RPCs are disabled during CLI live continuation, and `-o` must resolve to a different file than the input bundle (relative/absolute aliases, normalized paths, symlinks, symlinked parent directories, and hard links pointing to the input bundle are rejected with exit `3`).
- **Provenance & security:** The new bundle records `continued_from_bundle` and `continued_from_step` in `trace.json` metadata, and applies `.zygote/redact.yaml` and optional `--encrypt` flags before saving.

### JSON Output (`--json`)

```json
{
  "status": "continued",
  "continued_from_step": 1,
  "output": "recordings/continued-run.zip",
  "steps": 3
}
```

You can verify and replay the continued bundle just like any other recording:

```bash
zyg verify recordings/continued-run.zip
TEST_OUTPUT="New report from live continuation" \
  zyg replay recordings/continued-run.zip --agent "python3 $(pwd)/agents/agent.py"
```

## What-If Replay (`--substitute`)

Want to see how your agent reacts if one model or tool call had returned something else? Use `--substitute <seq>=<file>` to replace that effect's bytes **strictly in memory**:

```bash
printf 'Counterfactual model answer' > /tmp/alt-answer.txt

zyg replay recordings/first-run.zip \
  --agent "python3 $(pwd)/agents/agent.py" \
  --substitute 0=/tmp/alt-answer.txt \
  --json
```

- Your original bundle is never modified on disk.
- Because the agent receives different bytes, downstream file writes usually change and show up as a `world-mismatch` (exit `1`), pinpointing the exact step affected by the counterfactual answer.
- Invalid arguments (missing `=`, negative sequence number, or unreadable file) exit with code `3`.
