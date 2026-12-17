---
id: corpus-approvals-and-ci
title: Corpus Verification, Approvals & CI/CD
sidebar_label: Corpus, Approvals & CI/CD
---

# Corpus Verification, Approvals & CI/CD

Zygote turns recorded runs into an offline regression gate for pull requests using `zyg merge`, `zyg split`, `zyg verify --corpus`, expected-divergence approvals, and the Zygote GitHub Action.

## Multi-Run Archives (`merge` & `split`)

Combine two or more single-run bundles (or existing multi-run archives) into a single deduplicated archive:

```bash
zyg merge -o corpus.zip recordings/run-a.zip recordings/run-b.zip
```

Example output:

```text
merged 2 runs into corpus.zip (18 objects, 6 shared)
```

- Identical content-addressed objects across runs are stored **once** under `objects/<blake3-hex>`.
- `runs.json` indexes each run (`runs/<name>/trace.json`).
- Extract runs back into standalone single-run bundles:

```bash
zyg split corpus.zip -o ./extracted-runs
# Or extract specific runs:
zyg split corpus.zip -o ./extracted-runs --run run-a
```

- **Equivalence & signatures:** `merge` and `split` preserve **content and replay equivalence** (identical `trace.json` step roots, effects, and content-addressed objects), not guaranteed byte-for-byte ZIP archive identity (ZIP timestamps, compression flags, or archive framing may differ). In addition, detached Ed25519 signatures on signed input bundles are not preserved across `merge`/`split`, so extracted bundles cannot be verified with the original signature without re-signing.

## Corpus Verification (`zyg verify --corpus`)

Replay every `*.zip` in a directory, a single bundle, or a merged multi-run archive in parallel (`-j`):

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

## Expected-Divergence Approvals (`.zygote/approvals.yaml`)

When an intentional code change causes expected divergences, record them in `<corpus>/.zygote/approvals.yaml` (override with `--approvals`):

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

If an approval entry no longer applies — the recording is missing from the corpus, now matches cleanly, or diverges at a different step/class — `zyg verify` emits a stale approval warning on `stderr` (and in JSON `warnings` / Markdown `### Stale approvals`) without changing the exit code.

## GitHub Actions CI Integration

The workflow below assumes your repository contains recorded bundles under `./recordings` and an agent script at `agents/agent.py` (see [Examples](/docs/examples) for a complete runnable setup):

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

Because the JSON-RPC 2.0 harness protocol and BLAKE3 tree serialization are language-independent, a bundle recorded with a Python agent can be replayed by an equivalent TypeScript (or Go) agent — and vice versa — as long as both issue identical `(op, key)` effects and write identical VFS state at each step. See [TypeScript SDK](/docs/sdk/typescript) for a working cross-language example.
