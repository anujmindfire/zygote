---
id: index
title: Storage and Performance
sidebar_label: Storage & Performance
slug: /storage
---

# Storage and Performance

Zygote is built to handle large workspaces quickly without duplicating unchanged files.

## Content-Addressed Storage & Deduplication

Both `vfs.MemStore` (in-memory) and `vfs.DiskStore` (on-disk) store every file blob, directory tree, chunk manifest, and spilled effect (`> 32 KiB` by default, configurable via `trace.WithSpillThreshold`) under its 32-byte **BLAKE3-256** hash:

- **Automatic deduplication:** Identical files and folders across steps — or across runs in a merged archive — are stored only once.
- **Corruption detection:** `DiskStore` checks BLAKE3 hashes on read (including after decompression), catching disk corruption right away.
- **Crash-safe writes:** `DiskStore.Put` writes to a temp file, calls `Sync()`, and atomically renames into `objects/<hex[0:2]>/<hex[2:]>`.

## Zstandard Compression (`--compress`)

Pass `--compress` to `zyg record` or `zyg redact` (or use `vfs.NewCompressedDiskStore`) to shrink stored objects with Zstandard (`zstd`):

- `zyg verify` and `zyg replay` decompress objects automatically and verify their uncompressed BLAKE3 hashes.
- Decompression size is bounded to protect against expansion bombs.

## Garbage Collection (`zyg gc`)

Clean up unreferenced objects in an on-disk `DiskStore` while keeping everything reachable from your `--keep` root hashes (and protecting freshly written objects within `--grace-period`, default `5m`):

```bash
# Preview what would be deleted first
zyg gc --store .zygote/store \
  --keep <64-hex-root-hash-1>,<64-hex-root-hash-2> \
  --grace-period 5m \
  --dry-run

# Run actual cleanup
zyg gc --store .zygote/store \
  --keep <64-hex-root-hash-1>,<64-hex-root-hash-2> \
  --grace-period 5m
```

## Performance Benchmarks (`make bench`)

Zygote checks all eight performance budgets (`NFR-1.1`–`NFR-1.8`) in CI using `make bench` and `scripts/check_bench.sh`.

### Reference Measurements

Measured locally on an **11th Gen Intel Core i5-1135G7 @ 2.40 GHz (Linux amd64, Go 1.26)** (exact numbers vary by hardware):

| Requirement | Benchmark | Enforced Gate Threshold (`scripts/check_bench.sh`) | Reference Measurement |
|---|---|---|---|
| `NFR-1.1` | `BenchmarkForkLargeWorld` (10k files) | p99 `< 1 µs` | `0.048 µs` p99 (`0 B/op`, `0 allocs/op`) |
| `NFR-1.2` | `BenchmarkSnapshotLargeWorld` (10k files) | p99 `< 1 µs` | `0.034 µs` p99 (`0 B/op`, `0 allocs/op`) |
| `NFR-1.3` | `BenchmarkWriteFileLargeWorld` (100k files) | p99 `< 100 µs` | `41.99 µs` p99 (`12.4 KB/op`, `4 allocs/op`) |
| `NFR-1.4` | `BenchmarkDiffLargeWorld` (10k files, k=5) | `< 5 ms` | `119.6 µs` |
| `NFR-1.5` | `BenchmarkRecordingOverhead` | `< 2 ms` per step | `8.56 µs` (`5.6 KB/op`, `5 allocs/op`) |
| `NFR-1.6` | `BenchmarkReplayThroughput` (200 steps) | `<= 2 s` (`>= 100 steps/s`) | `0.98 ms / 200 steps` (`~204,600 steps/s`) |
| `NFR-1.7` | `BenchmarkImportBundle100k` | `< 5 s` | `0.50 s` |
| `NFR-1.8` | `BenchmarkHarnessRoundTrip` | p99 `< 1 ms` | `18.99 µs` p99 |

### Scale Tests

- **1,000,000 files (`NFR-2.1`):** `TestScale_OneMillionFiles_NFR2_1` builds, snapshots, forks, reads, edits, and diffs a 1M-file workspace via `World.ApplyBatch` (`~1.2s`).
- **10,000 steps / 100,000 effects (`NFR-2.2`):** `TestScale_10kSteps100kEffects_NFR2_2` records, replays end-to-end, and verifies divergence detection (`~0.24s`).
