---
id: index
title: Bundle Specification
sidebar_label: Bundle Specification
slug: /specification
---

# Bundle & Protocol Specification (`spec/v1`)

The canonical, normative specification for Zygote's binary tree encoding, `trace.json` manifest schema, bundle layout, harness JSON-RPC protocol, divergence taxonomy, and CLI exit codes lives in the repository under `spec/v1/`:

- **Normative Specification:** [spec/v1/SPEC.md](https://github.com/mindfire-test/zygote/blob/main/spec/v1/SPEC.md) (CC-BY-4.0)
- **JSON Schema:** [spec/v1/schema.json](https://github.com/mindfire-test/zygote/blob/main/spec/v1/schema.json)
- **Conformance Suite:** [spec/conformance/](https://github.com/mindfire-test/zygote/tree/main/spec/conformance) (`make conformance`)

## Single-Run Bundle Layout

```text
run.zip
├── trace.json                 # Recording manifest (version, meta, steps, effects, fidelity)
├── signature                  # Optional detached Ed25519 signature over RFC 8785 canonical manifest
└── objects/
    └── <64-hex blake3 hash>   # Blobs, canonical Merkle trees, CDC manifests, spilled effects (> 32 KiB default)
```

- Effect values strictly larger than `trace.DefaultSpillThreshold` (`32 KiB`, configurable via `trace.WithSpillThreshold`; values `<= 32 KiB` remain inline in `trace.json`, negative disables spilling) are stored in `objects/` and referenced via `value_ref` / `value_size`.

- When encrypted with `age`, the entire `.zip` stream is wrapped in an `age` envelope (header `age-encryption.org/v1`).
- When compressed with `--compress`, individual objects under `objects/` are zstd-compressed and transparently verified against their uncompressed BLAKE3 hash on import.

## Multi-Run Archive Layout (`zyg merge`)

```text
corpus.zip
├── runs.json                  # {"version":1,"format":"zygote-multi-run","runs":[...]}
├── runs/
│   ├── <run-a>/trace.json     # Exact original trace.json bytes
│   └── <run-b>/trace.json
└── objects/
    └── <64-hex blake3 hash>   # Deduplicated object store shared across all runs
```

There is intentionally no top-level `trace.json` in a multi-run archive so single-run readers fail closed rather than misreading the archive.

## Conformance Verification

Run the standalone format and adapter conformance suite locally:

```bash
make conformance
```

This validates canonical tree vectors, valid/corrupt/missing/traversal bundles, recording verdicts, harness transcripts, standalone bundle reader compatibility, and `localdir` adapter conformance.
