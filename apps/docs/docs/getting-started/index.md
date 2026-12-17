---
id: index
title: Installation
sidebar_label: Installation
slug: /installation
---

# Installation

Install the `zyg` CLI from GitHub Releases or build from source, then run your first recording and offline replay.

## Prerequisites

- **Prebuilt binaries:** Linux, macOS, or Windows (`x86_64` / `amd64` or `arm64`), `curl`, and `sha256sum` (or `shasum -a 256` on macOS).
- **Building from source:** Go `1.26.10+` and `git`.
- **Sample agent below:** Python 3 (`python3`).

## Install from GitHub Releases

Prebuilt static binaries are currently published as a **personal-fork prerelease** (`v0.1.0-rc.2`) on [`anujmindfire/zygote`](https://github.com/anujmindfire/zygote/releases/tag/v0.1.0-rc.2). When migrating to the official `mindfiredigital/zygote` repository, update `RELEASE_OWNER` and `VERSION` accordingly.

| OS | Architecture | Archive |
|---|---|---|
| Linux | `x86_64` (AMD64) | `zygote_Linux_x86_64.tar.gz` |
| Linux | `arm64` | `zygote_Linux_arm64.tar.gz` |
| macOS | `x86_64` (Intel) | `zygote_Darwin_x86_64.tar.gz` |
| macOS | `arm64` (Apple Silicon) | `zygote_Darwin_arm64.tar.gz` |
| Windows | `x86_64` (AMD64) | `zygote_Windows_x86_64.zip` |
| Windows | `arm64` | `zygote_Windows_arm64.zip` |
| All | Checksums | `checksums.txt` |

### Linux

```bash
RELEASE_OWNER="anujmindfire" # update to mindfiredigital after official release
VERSION="v0.1.0-rc.2"
ARCH="x86_64" # or arm64
BASE="https://github.com/${RELEASE_OWNER}/zygote/releases/download/${VERSION}"

curl -fsSLO "${BASE}/zygote_Linux_${ARCH}.tar.gz"
curl -fsSLO "${BASE}/checksums.txt"

grep "zygote_Linux_${ARCH}.tar.gz" checksums.txt | sha256sum -c -

tar -xzf "zygote_Linux_${ARCH}.tar.gz" zyg
mkdir -p "$HOME/.local/bin"
mv zyg "$HOME/.local/bin/zyg"
export PATH="$HOME/.local/bin:$PATH"
```

### macOS

```bash
RELEASE_OWNER="anujmindfire" # update to mindfiredigital after official release
VERSION="v0.1.0-rc.2"
ARCH="arm64" # or x86_64 for Intel Macs
BASE="https://github.com/${RELEASE_OWNER}/zygote/releases/download/${VERSION}"

curl -fsSLO "${BASE}/zygote_Darwin_${ARCH}.tar.gz"
curl -fsSLO "${BASE}/checksums.txt"

grep "zygote_Darwin_${ARCH}.tar.gz" checksums.txt | shasum -a 256 -c -

tar -xzf "zygote_Darwin_${ARCH}.tar.gz" zyg
sudo mv zyg /usr/local/bin/zyg
```

### Windows (PowerShell)

```powershell
$ReleaseOwner = "anujmindfire" # update to mindfiredigital after official release
$Version = "v0.1.0-rc.2"
$Arch = "x86_64" # or arm64
$Base = "https://github.com/$ReleaseOwner/zygote/releases/download/$Version"

Invoke-WebRequest "$Base/zygote_Windows_$Arch.zip" -OutFile "zygote_Windows_$Arch.zip"
Invoke-WebRequest "$Base/checksums.txt" -OutFile "checksums.txt"

$Expected = (Select-String "zygote_Windows_$Arch.zip" checksums.txt).Line.Split()[0].ToLower()
$Actual = (Get-FileHash "zygote_Windows_$Arch.zip" -Algorithm SHA256).Hash.ToLower()
if ($Actual -ne $Expected) { throw "Checksum mismatch: $Actual != $Expected" }

Expand-Archive "zygote_Windows_$Arch.zip" -DestinationPath "$HOME\bin" -Force
$env:PATH = "$HOME\bin;$env:PATH"
& "$HOME\bin\zyg.exe" --version
```

## Build from Source

```bash
git clone https://github.com/mindfire-test/zygote.git
cd zygote
go build -o bin/zyg ./cmd/zyg
export PATH="$(pwd)/bin:$PATH"
```

## Verify Installation

```bash
zyg --version
zyg --help
```

## Quickstart: Record, Replay & Catch Divergence

Create an independent workspace:

```bash
mkdir -p ~/zygote-quickstart/workspace ~/zygote-quickstart/agents
cd ~/zygote-quickstart
printf 'initial data\n' > workspace/input.txt
```

Save `agents/agent.py`:

```python
import base64
import json
import os
import sys


def rpc(method, params, req_id):
    sys.stdout.write(json.dumps({
        "jsonrpc": "2.0",
        "id": req_id,
        "method": method,
        "params": params,
    }) + "\n")
    sys.stdout.flush()
    resp = json.loads(sys.stdin.readline())
    if resp.get("error"):
        raise RuntimeError(resp["error"])
    return resp["result"]


rpc("handshake", {"version": 1}, 1)
ans = rpc("effect", {
    "op": "model",
    "key": "summarize",
    "value": base64.b64encode(b"Summary v1").decode("ascii"),
}, 2)

report = os.environ.get("REPORT_OVERRIDE", base64.b64decode(ans["value"]).decode("utf-8"))
rpc("fs.write", {
    "path": "report.txt",
    "data": base64.b64encode(report.encode("utf-8")).decode("ascii"),
    "mode": 0o644,
}, 3)
rpc("step", {"name": "write-report"}, 4)
rpc("done", {}, 5)
```

```bash
# 1. Record
zyg record --dir ./workspace --agent "python3 $(pwd)/agents/agent.py" -o run.zip

# 2. Inspect & diff
zyg steps run.zip
zyg inspect run.zip --meta --effects
zyg diff run.zip 0 1

# 3. Replay offline (exit 0)
zyg replay run.zip --agent "python3 $(pwd)/agents/agent.py"

# 4. Trigger intentional divergence (exit 1)
REPORT_OVERRIDE="Modified report" \
  zyg replay run.zip --agent "python3 $(pwd)/agents/agent.py" --json
```
