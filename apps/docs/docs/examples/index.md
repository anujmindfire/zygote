---
id: index
title: Examples
sidebar_label: Examples
slug: /examples
---

# Practical Examples

Every example below is executable against `zyg` and uses synthetic values only.

## Prerequisites: Create Sample Workspace & Agent

Run these commands in an empty working directory to create the sample `workspace/`, `recordings/`, and `agents/agent.py` used by all examples below:

```bash
mkdir -p workspace recordings agents
printf 'seed\n' > workspace/input.txt

cat <<'EOF' > agents/agent.py
import base64
import json
import os
import sys


def rpc(method, params, req_id):
    sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": req_id, "method": method, "params": params}) + "\n")
    sys.stdout.flush()
    resp = json.loads(sys.stdin.readline())
    if "error" in resp:
        raise RuntimeError(resp["error"])
    return resp["result"]


rpc("handshake", {"version": 1}, 1)
ans = rpc("effect", {"op": "model", "key": "summary", "value": base64.b64encode(b"v1 summary").decode()}, 2)
report = os.environ.get("REPORT_OVERRIDE", base64.b64decode(ans["value"]).decode())
rpc("fs.write", {"path": "report.txt", "data": base64.b64encode(report.encode()).decode(), "mode": 0o644}, 3)
rpc("step", {"name": "write-report"}, 4)
rpc("done", {}, 5)
EOF
```

## 1. Basic Recording, Replay & Divergence

```bash
# Record (agent uses absolute path because cwd is --dir)
zyg record --dir ./workspace --agent "python3 $(pwd)/agents/agent.py" -o recordings/run1.zip

# Deterministic replay (recorded harness effects substituted, exit 0)
zyg replay recordings/run1.zip --agent "python3 $(pwd)/agents/agent.py"

# Trigger divergence (exit 1)
REPORT_OVERRIDE="changed" zyg replay recordings/run1.zip --agent "python3 $(pwd)/agents/agent.py" --json
```

## 2. Inspect, Diff & Fork Snapshot Restoration

```bash
zyg steps recordings/run1.zip
zyg inspect recordings/run1.zip --meta --effects
zyg diff recordings/run1.zip 0 1
zyg fork recordings/run1.zip 1 --into ./restored-step-1
```

## 3. Live Continuation (`--until` + `--continue-live`)

```bash
# Continue live from step 0 (init) for a 1-step recording, or --until 1 for a 2+-step recording
REPORT_OVERRIDE="continued output" \
  zyg replay recordings/run1.zip \
  --agent "python3 $(pwd)/agents/agent.py" \
  --until 0 --continue-live \
  -o recordings/continued.zip --json

zyg verify recordings/continued.zip
REPORT_OVERRIDE="continued output" \
  zyg replay recordings/continued.zip --agent "python3 $(pwd)/agents/agent.py"
```

## 4. What-If Replay (`--substitute`)

```bash
printf 'Alternative model output' > /tmp/alt.txt
zyg replay recordings/run1.zip \
  --agent "python3 $(pwd)/agents/agent.py" \
  --substitute 0=/tmp/alt.txt --json
```

## 5. Multi-Run Corpus, Approvals & CI Regression Gate

```bash
zyg merge -o corpus.zip recordings/run1.zip recordings/continued.zip
zyg verify --corpus corpus.zip --agent "python3 $(pwd)/agents/agent.py" --markdown report.md

# Approve an intentional divergence
REPORT_OVERRIDE="v2" zyg verify --corpus ./recordings \
  --agent "python3 $(pwd)/agents/agent.py" \
  --approve run1.zip --reason "Intentional v2 report update"
```

## 6. Secret Redaction Policy

Create `workspace/.zygote/redact.yaml`:

```yaml
rules:
  - id: aws-access-token
    action: redact
  - path: "*.csv"
    action: digest-only
```

```bash
zyg redact recordings/run1.zip --policy workspace/.zygote/redact.yaml -o recordings/clean.zip
```

## 7. Encrypted & Signed Recording Bundles

```bash
# Passphrase encryption
printf 'demo-passphrase\n' > /tmp/pass.txt && chmod 600 /tmp/pass.txt
ZYG_PASSPHRASE_FILE=/tmp/pass.txt \
  zyg record --dir ./workspace --agent "python3 $(pwd)/agents/agent.py" \
  --encrypt --passphrase -o recordings/enc.zip
ZYG_PASSPHRASE_FILE=/tmp/pass.txt zyg verify recordings/enc.zip

# Ed25519 signing (raw 32-byte seed / 64-byte private key and raw 32-byte public key)
openssl genpkey -algorithm ED25519 -outform DER 2>/dev/null | tail -c 32 > /tmp/sign.key && chmod 600 /tmp/sign.key
openssl pkey -in <(printf '\x30\x2e\x02\x01\x00\x30\x05\x06\x03\x2b\x65\x70\x04\x22\x04\x20'; cat /tmp/sign.key) -inform DER -pubout -outform DER 2>/dev/null | tail -c 32 > /tmp/sign.pub
zyg record --dir ./workspace --agent "python3 $(pwd)/agents/agent.py" \
  --sign --key /tmp/sign.key -o recordings/signed.zip
zyg verify recordings/signed.zip --verify-key /tmp/sign.pub
```

## 8. Python SDK, TypeScript SDK, Cross-Language Replay & MCP

- **Python SDK:** See the complete runnable agent in [Python SDK](/docs/sdk/python).
- **TypeScript SDK & Cross-Language Replay:** See the JS, strict TS, and Python↔TS replay commands in [TypeScript SDK](/docs/sdk/typescript).
- **MCP Integration:** See the 10-tool Python MCP client walkthrough in [MCP Integration](/docs/mcp).
- **GitHub Actions:** See the PR verification workflow in [Features — Corpus Verification and Approvals](/docs/features#corpus-verification-and-approvals) and [examples/github-action/zyg-verify.yml](https://github.com/mindfire-test/zygote/blob/main/examples/github-action/zyg-verify.yml).
