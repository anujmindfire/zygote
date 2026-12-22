---
id: corpus-approvals-and-ci
title: Corpus Verification, Approvals & CI/CD
sidebar_label: Corpus, Approvals & CI/CD
---

# Corpus Verification, Approvals & CI/CD

Zygote turns your saved recordings into a fast, repeatable CI regression check using `zyg merge`, `zyg split`, `zyg verify --corpus`, and expected-divergence approvals.

## Multi-Run Archives (`merge` & `split`)

Combine multiple single-run bundles into one deduplicated archive so shared files are only stored once:

```bash
zyg merge -o corpus.zip recordings/run-a.zip recordings/run-b.zip
```

```text
merged 2 runs into corpus.zip (18 objects, 6 shared)
```

- Shared objects are deduplicated under `objects/<blake3-hex>`, while `runs.json` indexes each run (`runs/<name>/trace.json`).
- Extract runs back into standalone single-run bundles whenever you need them:

```bash
zyg split corpus.zip -o ./extracted-runs
# Or extract just one run:
zyg split corpus.zip -o ./extracted-runs --run run-a
```

- **Good to know:** `merge` and `split` preserve **content and replay equivalence** (the same step roots, effects, and files), not necessarily byte-for-byte identical `.zip` bytes (timestamps or archive framing can differ). Also, detached Ed25519 signatures from signed input bundles are not preserved across `merge`/`split` — re-sign extracted bundles if you need signatures.

## Replaying a Whole Corpus (`zyg verify --corpus`)

Replay every `*.zip` in a directory or merged multi-run archive in parallel (`-j`):

```bash
zyg verify \
  --corpus ./recordings \
  --agent "python3 $(pwd)/agents/agent.py" \
  --timeout 5m \
  -j 4 \
  --markdown verify-report.md \
  --json
```

Exit code precedence (highest wins):

- `3` — harness/agent error, timeout, unreadable corpus, or invalid approvals file
- `2` — invalid/corrupt/undecryptable bundle or empty corpus
- `1` — one or more unapproved divergences
- `0` — every recording matched or was approved

## Approving Intentional Changes (`.zygote/approvals.yaml`)

When a PR intentionally changes agent output, record an approval in `<corpus>/.zygote/approvals.yaml` (override with `--approvals`):

```bash
zyg verify \
  --corpus ./recordings \
  --agent "python3 $(pwd)/agents/agent.py" \
  --approve run-a.zip \
  --reason "Updated report formatting in PR #42"
```

Generated `.zygote/approvals.yaml`:

```yaml
version: 1
approvals:
  - recording: run-a.zip
    step: 1
    class: world-mismatch
    reason: Updated report formatting in PR #42
```

### Stale Approvals

If an approval is no longer needed (the recording was removed, now matches cleanly, or diverges differently), `zyg verify` prints a stale-approval warning on `stderr` (and includes it in JSON `warnings` and Markdown `### Stale approvals`) without failing the run.

## GitHub Actions CI Integration

This workflow assumes your repo has recorded bundles in `./recordings` and an agent script at `agents/agent.py` (see [Examples](/docs/examples) for a runnable setup):

```yaml
name: zyg verify
on: pull_request
permissions:
  contents: read
  pull-requests: write
jobs:
  verify:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v6
      - uses: actions/setup-python@v6
        with:
          python-version: '3.12'
      - name: Install zyg CLI
        env:
          RELEASE_OWNER: anujmindfire # update to mindfiredigital after official release
          ZYG_VERSION: v0.1.0-rc.2
        run: |
          BASE="https://github.com/${RELEASE_OWNER}/zygote/releases/download/${ZYG_VERSION}"
          curl -fsSLO "${BASE}/zygote_Linux_x86_64.tar.gz"
          curl -fsSLO "${BASE}/checksums.txt"
          grep "zygote_Linux_x86_64.tar.gz" checksums.txt | sha256sum -c -
          tar -xzf zygote_Linux_x86_64.tar.gz zyg
          sudo install -m 0755 zyg /usr/local/bin/zyg
          zyg --version
      - name: Replay corpus
        run: |
          zyg verify \
            --corpus ./recordings \
            --agent "python3 $(pwd)/agents/agent.py" \
            --markdown report.md
```

## Cross-Language Replay

Because Zygote's JSON-RPC protocol and BLAKE3 hashes don't depend on any single programming language, you can record a run with a Python agent and replay it with a TypeScript or Go agent (and vice versa) as long as they send matching `(op, key)` effects and write the same files at each step. See [TypeScript SDK](/docs/sdk/typescript) for a working example.
