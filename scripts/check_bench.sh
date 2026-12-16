#!/usr/bin/env bash
set -euo pipefail

# Enforce SRS §7.1 / §11.2 benchmark regression thresholds (AC-v1.0-5).
# Reads `go test -bench` output from stdin (or file $1) and verifies every NFR-1.1..NFR-1.8 target.
python3 -c '
import math, re, sys

text = open(sys.argv[1]).read() if len(sys.argv) > 1 else sys.stdin.read()
sys.stdout.write(text)

# (metric_unit, limit, strict_lt, description)
rules = {
    "BenchmarkForkLargeWorld":       ("p99-µs/op", 1.0,             True,  "NFR-1.1 Fork p99 < 1 us"),
    "BenchmarkSnapshotLargeWorld":   ("p99-µs/op", 1.0,             True,  "NFR-1.2 Snapshot p99 < 1 us"),
    "BenchmarkWriteFileLargeWorld":  ("p99-µs/op", 100.0,           True,  "NFR-1.3 WriteFile @100k p99 < 100 us"),
    "BenchmarkDiffLargeWorld":       ("ns/op",     5_000_000.0,     True,  "NFR-1.4 Diff k=5 < 5 ms"),
    "BenchmarkRecordingOverhead":    ("ns/op",     2_000_000.0,     True,  "NFR-1.5 Record step < 2 ms"),
    "BenchmarkReplayThroughput":     ("ns/op",     2_000_000_000.0, False, "NFR-1.6 Replay 200 steps <= 2 s (>=100 steps/s)"),
    "BenchmarkImportBundle100k":     ("ns/op",     5_000_000_000.0, True,  "NFR-1.7 Import 100k < 5 s"),
    "BenchmarkHarnessRoundTrip":     ("p99-µs/op", 1_000.0,         True,  "NFR-1.8 Harness round-trip p99 < 1 ms"),
}

failures = []
found = {}
for line in text.splitlines():
    if re.match(r"^FAIL(\s|$)", line) or re.match(r"^--- FAIL:", line):
        failures.append(f"BENCHMARK COMMAND FAILED: {line}")
        continue
    m = re.match(r"^(Benchmark\w+)(?:-\d+)?\s+\d+\s+(.*)$", line)
    if not m:
        continue
    name, rest = m.group(1), m.group(2)
    metrics = {}
    tokens = rest.split()
    i = 0
    while i + 1 < len(tokens):
        raw_val, unit = tokens[i], tokens[i + 1]
        try:
            val = float(raw_val)
            if not math.isfinite(val) or val < 0:
                failures.append(f"MALFORMED metric {unit}={raw_val} for {name}")
            else:
                metrics[unit] = val
        except ValueError:
            if unit in ("ns/op", "p99-µs/op", "B/op", "allocs/op"):
                failures.append(f"MALFORMED metric {unit}={raw_val} for {name}")
        i += 2
    found[name] = metrics

for bench, (unit, limit, strict_lt, desc) in rules.items():
    if bench not in found:
        failures.append(f"MISSING benchmark {bench} ({desc})")
        continue
    if unit not in found[bench]:
        failures.append(f"MISSING metric {unit} for {bench} ({desc})")
        continue
    got = found[bench][unit]
    if (strict_lt and got >= limit) or (not strict_lt and got > limit):
        op = ">=" if strict_lt else ">"
        failures.append(f"REGRESSION {bench} ({desc}): got {got:.3f} {unit} {op} limit {limit:.3f} {unit}")

if failures:
    print("\n==> NFR Benchmark Threshold Failures:", file=sys.stderr)
    for f in failures:
        print("  FAIL:", f, file=sys.stderr)
    sys.exit(1)

print("\n==> All 8 NFR benchmark thresholds (NFR-1.1..NFR-1.8) PASSED.")
' "$@"
