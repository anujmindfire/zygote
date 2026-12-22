---
id: index
title: Security
sidebar_label: Security
slug: /security
---

# Security

Zygote is built to fail closed whenever something looks unsafe — from accidental secret leaks to malformed archives and path traversal.

## Reporting Security Issues

If you discover a security vulnerability, please report it privately rather than opening a public GitHub issue, discussion, or pull request.

### How to Report Privately

Follow the private disclosure process in [SECURITY.md](https://github.com/mindfiredigital/zygote/blob/main/SECURITY.md).

### What to Include

- A brief description of the issue and its potential impact
- Steps or a minimal script to reproduce it
- Affected versions or commits
- A suggested fix, if you have one

For regular bugs, please open a standard [GitHub issue](https://github.com/mindfiredigital/zygote/issues).

## Built-In Security Safeguards

- **Credential Isolation:** Before launching your agent, Zygote strips `ZYG_IDENTITY_FILE`, `ZYG_PASSPHRASE_FILE`, and `ZYG_PASSPHRASE` from the child process environment so agent code cannot read your decryption keys.
- **Filesystem Confinement:** `materialise` RPCs are confined to `--dir` during `zyg record` and turned off during CLI `zyg replay` and `--continue-live`. All MCP tool paths stay strictly inside `--root`, blocking `..` traversal, NUL bytes, and symlinks at every path segment.
- **Bounded Archive Imports:** Bundle and multi-run readers enforce read-time byte limits, reject special files and zip-slip paths, and cap zstd decompression expansion to stop zip and decompression bombs.
- **Fail-Closed Secret Redaction:** Before writing a bundle, Zygote scans files and effects against embedded secret rules and aborts export if an unpermitted secret is found.
- **Harness Effect Substitution vs. Process Isolation:** During `zyg replay` and `zyg verify --corpus`, recorded harness effect RPCs are served from the bundle's journal instead of calling recorded upstream APIs. During `--continue-live`, steps `0..K` replay from the journal and steps `> K` record live. Zygote does **not** sandbox the child agent process from the host network or filesystem — direct network calls or host writes outside the harness still execute unless you isolate the process externally (for example, in a container or network namespace).

## Integrity, Authenticity & Confidentiality

| Property | How Zygote handles it | What it protects |
|---|---|---|
| **Integrity (unsigned)** | BLAKE3 object hashes + Merkle tree verification (`zyg verify`) | Catches corruption of any stored file blob, Merkle tree, spilled effect (`> 32 KiB`), or step root hash. Note: unsigned inline effect values (`<= 32 KiB` inside `trace.json`) are not independently content-addressed — use `--sign` / `--verify-key` to detect manifest tampering. |
| **Authenticity & full manifest integrity** | Detached Ed25519 signature (`signature` entry) over RFC 8785 canonical `trace.json` (`--sign`, `--verify-key`) | Cryptographically proves the entire manifest (including inline effect values, step hashes, and metadata) came from the signing key holder and wasn't modified |
| **Confidentiality** | `age` X25519 recipient or scrypt passphrase encryption (`--encrypt`) | Keeps prompts, source code, and effects private |

## Secret Detection & Redaction

Before exporting a bundle, Zygote scans all files (including chunked files) and effects against 7 built-in rules (`internal/redact/rules.toml`):

1. `aws-access-token`
2. `stripe-secret-key`
3. `rsa-private-key` (PEM private key blocks: RSA, EC, DSA, OPENSSH, ENCRYPTED)
4. `pgp-private-key` (full PGP private key blocks)
5. `github-pat`
6. `anthropic-api-key`
7. `openai-api-key`

When multiple rules match, the strictest action always wins: `block > digest-only > redact > ignore`.

### Configuring a Policy (`.zygote/redact.yaml`)

By default, Zygote reads `<dir>/.zygote/redact.yaml` (override with `--policy`). Invalid actions or glob patterns fail closed when loading the policy.

```yaml
rules:
  - id: aws-access-token
    action: redact
  - id: stripe-secret-key
    action: digest-only
  - path: "*.csv"
    action: digest-only
```

Supported actions:
- `block` *(default)*: Stop export right away.
- `redact`: Replace matched secret spans (including overlapping matches) with `***`.
- `digest-only`: Strip raw file contents while preserving digest and metadata integrity.
- `ignore`: Allow the match without changing it.

You can also redact an existing bundle after the fact:

```bash
zyg redact raw.zip --policy .zygote/redact.yaml -o clean.zip
```

## Encryption (`age`)

### Passphrase Encryption

Keep passphrases in a `0600` file via `ZYG_PASSPHRASE_FILE` instead of typing them into shell history:

```bash
printf 'example-test-passphrase\n' > /tmp/pass.txt
chmod 600 /tmp/pass.txt

ZYG_PASSPHRASE_FILE=/tmp/pass.txt \
  zyg record --dir ./workspace --agent "python3 $(pwd)/agents/agent.py" \
  --encrypt --passphrase -o encrypted.zip

ZYG_PASSPHRASE_FILE=/tmp/pass.txt zyg verify encrypted.zip
```

### X25519 Public-Key Encryption

```bash
age-keygen -o identity.key
chmod 600 identity.key

PUBKEY=$(grep '^# public key:' identity.key | awk '{print $4}')
zyg record --dir ./workspace --agent "python3 $(pwd)/agents/agent.py" \
  --encrypt --recipient "$PUBKEY" -o encrypted.zip

zyg verify encrypted.zip --identity-file identity.key
```

## Ed25519 Signing & Verification

`zyg` uses raw Ed25519 key files:
- Private key (`--key`): raw 32-byte seed or 64-byte private key.
- Public key (`--verify-key`): raw 32-byte public key.

```bash
openssl genpkey -algorithm ED25519 -outform DER 2>/dev/null | tail -c 32 > signing.key
chmod 600 signing.key
openssl pkey -in <(printf '\x30\x2e\x02\x01\x00\x30\x05\x06\x03\x2b\x65\x70\x04\x22\x04\x20'; cat signing.key) \
  -inform DER -pubout -outform DER 2>/dev/null | tail -c 32 > signing.pub

zyg record --dir ./workspace --agent "python3 $(pwd)/agents/agent.py" \
  --compress --sign --key signing.key --encrypt --recipient "$PUBKEY" -o secured.zip

zyg verify secured.zip --identity-file identity.key --verify-key signing.pub
```
