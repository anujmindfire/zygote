<div align="center">

# zygote

**The flight recorder for AI agents.**
Record any agent run, replay it exactly, fork it at the step where it went wrong.

[![Docs](https://img.shields.io/badge/docs-mindfiredigital.github.io-c20510.svg)](https://mindfiredigital.github.io/zygote/)
[![Go Reference](https://pkg.go.dev/badge/github.com/mindfiredigital/zygote.svg)](https://pkg.go.dev/github.com/mindfiredigital/zygote)
[![Go Report Card](https://goreportcard.com/badge/github.com/mindfiredigital/zygote)](https://goreportcard.com/report/github.com/mindfiredigital/zygote)
[![License](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
![Go 1.26.10+](https://img.shields.io/badge/go-1.26.10%2B-00ADD8.svg)

</div>

---

You changed your agent's code. Did anything break?

```
step 0  import     match
step 1  plan       match
step 2  patch      DIVERGED

  trace: replay diverged from recording at step 2 ("patch")
         recorded 615807ff, replayed 32bd0271

  what actually differs at that step:
    ~ src/fetch.go

  the model never changed — replay isolated the code change that did.
```

That is real output from `go run ./cmd/zygdemo`, not a mockup. The model was held
constant by replaying its recorded answers, so the only thing that could have
moved the world hash was the agent's own logic — and you get the step and the
file.

> **Status: v0.x (pre-1.0).** The core library (`vfs`, `journal`, `trace`), the `zyg` CLI,
> the stdio JSON-RPC harness (with Python and TypeScript clients), redaction,
> bundle signing/encryption, MCP server, source adapters, the `spec/v1`
> conformance suite, and the [documentation website](https://mindfiredigital.github.io/zygote/)
> are implemented and tested under `-race` — see [Project status](#project-status).
> **Note:** Prior to `v1.0.0`, the bundle and recording format may introduce breaking changes.

---

## The problem

An agent run is a one-way street. It mutates a directory, calls a
nondeterministic model, and leaves you with a result and no way back.

- You tweak a prompt. **Did behaviour change?** You cannot tell, because
  re-running calls a nondeterministic model against a repo that has moved on.
- A user reports a bad run. **You cannot reproduce it.**
- Your evals are flaky and you **cannot tell whether that is your agent or the
  model.**
- Step 40 goes wrong and your only options are start over or clean up by hand.

There is no `git bisect` for agents. That is the gap zygote fills.

## What it does

Records what an agent did — every step, the exact state of its world at each
step, and every nondeterministic answer it received — into a single portable `.zip`
bundle that replays deterministically by substituting recorded harness effects without
re-calling recorded model APIs.

```go
r := trace.Record(store)
r.Set("model", "claude-opus-5")

// Inputs: state the agent consumes but does not compute.
// Carried in the recording, so replay never needs the original repo.
r.Input("checkout", func(w *vfs.World) error {
    _, err := localdir.Import(w, "./repo", nil)
    return err
})

// Effects: nondeterministic answers. Recorded now, substituted on replay.
plan, _ := r.Recorder().Record("model", "plan the fix", callTheModel)
r.World().WriteFile("PLAN.md", plan, 0o644)
r.Step("plan")

trace.ExportFile("run.zip", store, r.Recording())
```

Later, on any machine:

```go
replayStore := vfs.NewMemStore()
bundle, _ := trace.ImportFile("run.zip", replayStore)
replay, _ := trace.Replay(replayStore, &bundle)

err := myAgent(replay)   // same code, zero model calls, no network
// err names the first step whose world differs, if any
```

## Install

```bash
go get github.com/mindfiredigital/zygote
```

Or run the end-to-end demonstration without installing anything:

```bash
git clone https://github.com/mindfiredigital/zygote && cd zygote
go test -race ./...
go run ./cmd/zygdemo
```

The demo records an agent against a real directory, forks a step three ways in
parallel, applies the winner back to disk, bundles the run to a 7 KB zip,
imports it into an empty store on a simulated other machine, replays every step
with zero model calls, then changes the agent's code and reports divergence at
the exact step with a file-level diff.

## What you get

|  |  |
|---|---|
| **Reproduce any run** | On any machine, offline, from a file you can attach to an issue. |
| **Bisect behaviour changes** | Hold the model constant, change your code, learn which step first differs. |
| **Fork any step** | Independent worlds exploring different continuations in parallel — 8 ns per fork, no containers. |
| **Rewind** | Restore any step exactly after a bad tool call, instead of starting over. |
| **Deterministic evals** | The nondeterminism is on disk, so the eval measures your agent. |
| **`io/fs` native** | `*vfs.World` implements `fs.FS`, `fs.ReadFileFS`, `fs.ReadDirFS`, `fs.StatFS`. Passes `fstest.TestFS`. |

## GitHub Action

`zyg verify` runs as a GitHub Action: it replays a committed corpus of recordings on every pull request,
comments the first diverging step of each recording, and fails the job on any unapproved divergence.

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
      - uses: actions/setup-node@v5        # whatever runtime your agent needs
      - uses: mindfiredigital/zygote@<ref>
        with:
          corpus: recordings
          agent: node agent.js
          passphrase: ${{ secrets.ZYG_PASSPHRASE }}   # only for encrypted bundles
```

A complete example is in [examples/github-action/zyg-verify.yml](examples/github-action/zyg-verify.yml).

| Input | Default | |
|---|---|---|
| `corpus` | required | Directory of committed `*.zip` recordings |
| `agent` | required | **Trusted input only:** shell command (executed via `sh -c`) that starts your agent |
| `zyg-version` | `source` | `source` builds zyg from the action's checkout; or a release tag such as `v0.3.0` (downloaded and checked against `checksums.txt`) |
| `passphrase`, `identity` | | Secrets for encrypted bundles; masked, written to a mode 600 file and passed as `ZYG_PASSPHRASE_FILE` / `ZYG_IDENTITY_FILE` |
| `approvals` | `<corpus>/.zygote/approvals.yaml` | Approvals file |
| `timeout` | `5m` | Per-recording time limit |
| `comment` | `true` | Post or update the pull request comment |
| `github-token` | `${{ github.token }}` | Token used for the comment |

Outputs: `exit-code` (the `zyg verify` exit code), `report` (path to the JSON report), `markdown` (path to the Markdown report).

The report is always added to the job summary. On `pull_request` events it is also posted as one comment per corpus,
which later pushes update instead of duplicating. Posting needs `pull-requests: write`. Pull requests from forks get a
read-only token, so no comment is posted there (and a 403 never fails the job); the result is in the job summary.
The job fails with `zyg verify`'s exit code; approved divergences do not fail it. Linux and macOS runners only.

**Warning:** `--agent` executes via `sh -c` and is **trusted input only** — never pass untrusted user input or PR-controlled strings to `--agent`, and do not trigger this action with `pull_request_target` on untrusted PR code (use `pull_request` only).

## How it works

### Worlds are content-addressed

Every write produces a new immutable Merkle tree that structurally shares every
unchanged subtree with its parent — the trick git uses to make branching free,
pointed at agent runtime state.

- A snapshot is **one 32-byte hash**, so comparing two steps is a hash comparison.
- A fork is a **struct copy**. No bytes move, ever.
- A diff **skips any subtree whose hash matches**, so its cost tracks what
  changed rather than the size of the repo.
- **Identical content always hashes identically**, regardless of write order.
  That last property is what lets a replay *prove* it matched rather than merely
  claim it.

### Determinism lives at the boundary

An agent is not nondeterministic. An agent is a deterministic program that
*calls* nondeterministic things — model, clock, RNG, network, tools. The code in
between reproduces perfectly. Record every crossing in order, and the run
replays by substitution.

A recording therefore carries two distinct things, and conflating them is the
classic record/replay bug:

| | **Effect** | **Input** |
|---|---|---|
| What | An answer the agent received | State it consumed but did not compute |
| Examples | Model completion, clock, HTTP response, tool result | The starting repository, a fixture |
| Replayed by | Substituting the recorded value | Restoring the recorded world |
| If you get it wrong | Replay calls a live API | Replay reads a repo the replaying machine does not have |

We found this the hard way: the first end-to-end run failed because replay tried
to re-read the original repository. `Run.Input` exists because of it.

## It runs nothing

zygote does **not** execute your agent, sandbox it, or replace its runtime.

Your agent keeps whatever it already has — a working directory, a container, a
hosted sandbox, a V8 isolate — and an adapter moves state in and out. That is a
deliberate boundary, not a gap: it is exactly why a run recorded against one
backend replays against another.

```
        your agent, unmodified
                  │
   ┌──────────────▼───────────────┐
   │           zygote             │  record · replay · fork · diff
   ├──────────────────────────────┤
   │           adapters           │
   └──┬────────┬────────┬─────────┘
      │        │        │
  local dir  agentOS  E2B / Daytona / container
   (runtimes zygote does not replace)
```

`source/localdir` ships today and covers any agent that edits a working
directory. An adapter is ~150 lines — contributions very welcome.

## What it does not do

Every competitor overclaims here, so these limits are published rather than
buried.

- **It cannot make a nondeterministic program deterministic.** Nondeterminism
  that never crosses the boundary — map iteration order, goroutine scheduling,
  a clock read through an uninstrumented path — is not captured. zygote
  *detects* it as divergence with no corresponding code change, which is itself
  a useful bug report.
- **Concurrency & Multi-Actor Runs.** Multi-agent runs and parallel tools are
  supported via per-actor journal streams and recorded interleaving schedules.
  Concurrent actors submit effects tagged with actor identifiers;
  the deterministic replay scheduler coordinates effect substitution according to
  the recorded interleaving sequence.
- **Adapters have honest fidelity tiers.** Tier A captures every file at any
  point (`localdir`). Tier B captures state at step boundaries only. Tier C
  captures only what the runtime chooses to expose.
- **Bundles contain your source and your prompts.** Use `zyg redact` with a
  `.zygote/redact.yaml` policy to strip secrets or exclude sensitive paths, and
  `--encrypt` (age X25519 recipients or passphrase) when sharing bundles. Treat
  unredacted bundles as sensitive and do not attach them to public issues.
- **No semantic diffing.** zygote reports file-level change. Symbol-level
  analysis belongs to a layer above.

## Measured

On a 4 vCPU reference node, `go test -race ./...` green.

| | |
|---|---|
| Fork a 10,000-file world | **8 ns** |
| Two 200-file forks, each rewriting one file | **6 new objects**, not 400 |
| A four-step recorded run, bundled | **~7 KB**, self-contained |
| `fstest.TestFS` conformance | passes |
| Direct dependencies (root module) | **7** (budget: 15) |

## Project status

| Package | What | Status |
|---|---|---|
| `vfs` | Content-addressed CoW worlds; snapshot, fork, diff, reachability, integrity, GC | ✅ implemented |
| `journal` | Ordered effect log; record, replay, divergence detection, streaming chunks | ✅ implemented |
| `trace` | Runs, steps, inputs, effects, per-step verification, portable bundles, signing, encryption, multi-run archives | ✅ implemented |
| `harness` | Stdio JSON-RPC 2.0 server with per-actor queues so agents in **any language** can be recorded (`clients/python`, `clients/typescript`) | ✅ implemented |
| `internal/redact` | Secret scanning, path exclusion, policy-driven redaction | ✅ implemented |
| `cmd/zyg` | CLI: `record`, `replay`, `steps`, `diff`, `fork`, `verify`, `redact`, `inspect`, `gc`, `merge`, `split`, `mcp` | ✅ implemented |
| `source/localdir` | Adapter for agents that edit a working directory | ✅ implemented |
| `source/*` | Adapters for agentOS, E2B, Daytona, OCI | ✅ implemented |
| `mcp` | MCP server (`zyg mcp`) | ✅ implemented |
| `ci` | `zyg verify --corpus` runner + GitHub Action | ✅ implemented |
| `spec/v1` | Format specification, JSON schema, and conformance suite | ✅ implemented |

## CLI reference

Build the CLI with `make build` (`bin/zyg`) or `go install github.com/mindfiredigital/zygote/cmd/zyg@latest`.

Global flags available on all commands: `--identity-file <path>` (or `ZYG_IDENTITY_FILE`), `-v`/`--verbose` (structured `log/slog` debug logs on `stderr`), and `--version`.

> **Security note:** `--agent` executes via `sh -c` and is **trusted input only**.

### Record & replay

> **Working directory note:** `zyg record` executes `--agent` with its working directory set to `--dir`.
> If your agent script or binary lives outside `--dir`, pass an absolute path (for example, `python3 "$(pwd)/agents/agent.py"`).
> `zyg replay` executes `--agent` in your current working directory.

```bash
# Record an agent located outside --dir (use an absolute path for the agent)
zyg record --dir ./repo --agent "python3 $(pwd)/agents/agent.py" -o run.zip \
  [--auto-step] [--compress] [--sign --key signing.key] \
  [--encrypt --recipient <age-pubkey> | --recipients-file <file> | --passphrase]

# Replay a bundle deterministically (exact match, JSON output, signature verification, what-if substitution)
zyg replay run.zip --agent "python3 $(pwd)/agents/agent.py" \
  [--json] [--verify-key signing.pub] [--substitute <seq>=<file>]

# Replay up to step K, then switch to live recording into a new bundle
zyg replay run.zip --agent "python3 $(pwd)/agents/agent.py" --until 2 --continue-live -o continued.zip \
  [--policy .zygote/redact.yaml]
```

### Verify a bundle or corpus

```bash
# Verify a single bundle's cryptographic integrity and detached Ed25519 signature
zyg verify run.zip [--verify-key signing.pub]

# Replay a corpus directory, single bundle, or merged multi-run archive
zyg verify --corpus ./recordings --agent ./my-agent \
  [--verify-key signing.pub] [--approvals <file>] [--approve <rec> --reason "<text>"] \
  [--json] [--markdown report.md] [--timeout 5m] [-j 8]
```

> **Approvals matching scope:** `version: 1` approvals in `.zygote/approvals.yaml` match on `(recording, step, class)`. They do not pin a specific expected/actual world hash, so a subsequent different world-hash divergence at the same `(recording, step, class)` will also be marked approved until the recording is re-baselined or the approval entry is removed.

### Inspect, diff, fork & redact

```bash
# List steps in a recording
zyg steps run.zip

# Show file-level changes between two steps
zyg diff run.zip <stepA> <stepB>

# Materialize a step's world into a local directory
zyg fork run.zip <step> --into ./branch

# Inspect bundle metadata and/or recorded effect log
zyg inspect run.zip [--meta] [--effects] [--verify-key signing.pub]

# Post-process and redact an existing bundle
zyg redact run.zip -o clean.zip [--policy .zygote/redact.yaml] \
  [--compress] [--sign --key signing.key] [--encrypt ...]
```

### Garbage collection, multi-run archives & MCP

```bash
# Garbage-collect unreferenced objects from an on-disk store
zyg gc --store .zygote/store --keep <root-hash-1>,<root-hash-2> \
  [--grace-period 5m] [--dry-run]

# Combine bundles into a single deduplicated multi-run corpus archive (and split back)
zyg merge -o corpus.zip run1.zip run2.zip [--force] [--encrypt ...]
zyg split corpus.zip -o ./out-dir [--run <name>] [--force] [--encrypt ...]

# Serve agent-facing zygote tools over MCP on stdio
zyg mcp --root .
```

Run `zyg <command> --help` for full flag details and exit codes.

## Documentation

| | |
|---|---|
| [Documentation Website](https://mindfiredigital.github.io/zygote/) | Guides, CLI reference, SDKs (Go, Python, TypeScript), MCP integration, security, and examples |
| [spec/v1/SPEC.md](spec/v1/SPEC.md) | Format specification (v1): canonical trees, `trace.json` schema, bundle layout, harness protocol, divergence taxonomy, exit codes |
| [SECURITY.md](SECURITY.md) | Vulnerability reporting policy |
| [CONTRIBUTING.md](CONTRIBUTING.md) | Local setup, hooks, Makefile targets, and contribution guidelines |
| [pkg.go.dev](https://pkg.go.dev/github.com/mindfiredigital/zygote) | Go API reference |

## Contributing

Contributions are welcome, especially **adapters** — including for runtimes that
compete with each other. A recorder that only works with one vendor is a
feature; one that replays across all of them is a category.

- Sign off commits with [DCO](https://developercertificate.org/)
  (`git commit -s`) and use [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/). There is no CLA.
- `go test -race ./...` must stay the whole story. A test that needs a bespoke
  harness is a design smell.
- New dependencies in the core module need written justification in the PR. The
  budget is 15 direct modules; we are at 7.

## License

[MIT](LICENSE) for code. The format specification is CC-BY-4.0.
