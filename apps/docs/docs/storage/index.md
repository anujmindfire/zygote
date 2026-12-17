---
id: index
title: Storage and Performance
sidebar_label: Storage & Performance
slug: /storage
---

# Storage and Performance

## Content-Addressed Storage & Deduplication

Both `vfs.MemStore` and `vfs.DiskStore` store every blob, Merkle tree, CDC chunk manifest, and spilled effect (`> 32 KiB` by default, configurable via `trace.WithSpillThreshold`) keyed by its 32-byte **BLAKE3-256** digest:

- **Deduplication:** Identical files, directories, and subtrees across steps or merged multi-run archives are stored once.
- **Verification on read:** `DiskStore` verifies BLAKE3 digests on read (including after zstd decompression), detecting on-disk bit rot immediately.
- **Atomic writes:** `DiskStore.Put` writes to a unique random temp file, calls `Sync()`, and atomically renames into `objects/<hex[0:2]>/<hex[2:]>` under a shared `RLock` (concurrent with `Get`/`Stat`, mutually exclusive with `Delete`/GC).

## Zstandard Compression (`--compress`)

Enabling `--compress` on `zyg record` or `zyg redact` (or using `vfs.NewCompressedDiskStore`) compresses objects with Zstandard (`zstd`):

- Lossless round-trip: `zyg verify` and `zyg replay` transparently decompress compressed objects and verify their uncompressed BLAKE3 digests.
- Bounded decompression protects against zstd expansion bombs (`NFR-4.3`).

## Garbage Collection (`zyg gc`)

Mark-and-sweep GC retains every object transitively reachable from the `--keep` snapshot root hashes, while protecting recently written objects within `--grace-period` (default `5m`):

```bash
# Always preview with --dry-run first
zyg gc --store .zygote/store \
  --keep <64-hex-root-hash-1>,<64-hex-root-hash-2> \
  --grace-period 5m \
  --dry-run

# Execute deletion
zyg gc --store .zygote/store \
  --keep <64-hex-root-hash-1>,<64-hex-root-hash-2> \
  --grace-period 5m
```

## Performance Benchmarks (`make bench`)

Zygote enforces all **eight** SRS performance thresholds (`NFR-1.1`–`NFR-1.8`) via `make bench` and `scripts/check_bench.sh` (which verifies exact percentile metrics and fails closed on missing or malformed output).

### Verified Reference Measurements

Measured locally on an **11th Gen Intel Core i5-1135G7 @ 2.40 GHz (Linux amd64, Go 1.26)** across three independent `make bench` runs (results vary by hardware and CPU governor):

| Requirement | Benchmark | Enforced Gate Threshold (`scripts/check_bench.sh`) | Reference Measurement |
|---|---|---|---|
| `NFR-1.1` | `BenchmarkForkLargeWorld` (10k files) | p99 `< 1 µs` | `0.021 µs` p99 (`0 B/op`, `0 allocs/op`) |
| `NFR-1.2` | `BenchmarkSnapshotLargeWorld` (10k files) | p99 `< 1 µs` | `0.038 µs` p99 (`0 B/op`, `0 allocs/op`) |
| `NFR-1.3` | `BenchmarkWriteFileLargeWorld` (100k files) | p99 `< 100 µs` | `39.98 – 49.72 µs` p99 (`12.4 KB/op`, `4 allocs/op`) |
| `NFR-1.4` | `BenchmarkDiffLargeWorld` (10k files, k=5) | `< 5 ms` | `127.8 µs` |
| `NFR-1.5` | `BenchmarkRecordingOverhead` | `< 2 ms` per step | `8.91 µs` (`5.6 KB/op`, `5 allocs/op`) |
| `NFR-1.6` | `BenchmarkReplayThroughput` (200 steps) | `<= 2 s` (`>= 100 steps/s`) | `1.07 ms / 200 steps` (`~187,600 steps/s`) |
| `NFR-1.7` | `BenchmarkImportBundle100k` | `< 5 s` | `0.50 s` |
| `NFR-1.8` | `BenchmarkHarnessRoundTrip` | p99 `< 1 ms` | `20.51 µs` p99 |

### Scalability Verification

- **`NFR-2.1` (1,000,000 files):** `TestScale_OneMillionFiles_NFR2_1` builds, snapshots, forks, reads, mutates, and diffs a 1,000,000-file world via `World.ApplyBatch` (`~1.2s`).
- **`NFR-2.2` (10,000 steps / 100,000 effects):** `TestScale_10kSteps100kEffects_NFR2_2` records, replays completely, and verifies divergence detection (`~0.24s`).
