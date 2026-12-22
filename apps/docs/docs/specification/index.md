---
id: index
title: Bundle Specification
sidebar_label: Bundle Specification
slug: /specification
---

# Bundle & Protocol Specification (`spec/v1`)

Zygote's file formats and protocol are openly specified so other tools can read, verify, or produce compatible bundles. You can find the full specification and test vectors in the repository:

- **Normative Specification:** [spec/v1/SPEC.md](https://github.com/mindfiredigital/zygote/blob/main/spec/v1/SPEC.md) (CC-BY-4.0)
- **JSON Schema:** [spec/v1/schema.json](https://github.com/mindfiredigital/zygote/blob/main/spec/v1/schema.json)
- **Conformance Suite:** [spec/conformance/](https://github.com/mindfiredigital/zygote/tree/main/spec/conformance) (`make conformance`)

## Single-Run Bundle Layout

```text
run.zip
├── trace.json                 # Run metadata, step checkpoints, effect journal, fidelity
├── signature                  # Optional detached Ed25519 signature over RFC 8785 canonical manifest
└── objects/
    └── <64-hex blake3 hash>   # File blobs, Merkle trees, CDC manifests, spilled effects (> 32 KiB default)
```

- **Effect spilling:** Effect values larger than `32 KiB` (`trace.DefaultSpillThreshold`, configurable via `trace.WithSpillThreshold`) are stored in `objects/` and referenced by `value_ref` and `value_size`. Smaller values (`<= 32 KiB`) stay inline in `trace.json`.
- **Encryption:** When `--encrypt` is used, the entire `.zip` stream is wrapped in an `age` envelope (`age-encryption.org/v1`).
- **Compression:** When `--compress` is used, individual objects under `objects/` are zstd-compressed and verified against their uncompressed BLAKE3 hashes on import.

## Multi-Run Archive Layout (`zyg merge`)

```text
corpus.zip
├── runs.json                  # {"version":1,"format":"zygote-multi-run","runs":[...]}
├── runs/
│   ├── <run-a>/trace.json     # Original trace.json for each run
│   └── <run-b>/trace.json
└── objects/
    └── <64-hex blake3 hash>   # Deduplicated objects shared across all runs
```

Multi-run archives intentionally omit a top-level `trace.json` so single-run commands fail safely instead of misreading the archive.

## Running the Conformance Suite

```bash
make conformance
```

This checks canonical tree encoding, valid and corrupt bundle handling, divergence verdicts, harness transcripts, standalone bundle reading, and `localdir` adapter behavior.
