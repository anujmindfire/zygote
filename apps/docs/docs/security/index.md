---
id: index
title: Security
sidebar_label: Security
slug: /security
---

# Security

Zygote takes security, isolation, and data integrity seriously. This page outlines how to report security issues and describes the defensive security practices engineered into the CLI, libraries, and MCP server.

## Reporting Security Vulnerabilities

The Zygote team takes the security of our software seriously. If you discover a security vulnerability, please report it responsibly through private channels.

**Do NOT report security vulnerabilities through public GitHub issues, discussions, or pull requests.**

### How to Report Privately

Please follow the private disclosure process described in [SECURITY.md](https://github.com/mindfire-test/zygote/blob/main/SECURITY.md) rather than opening a public issue.

### Information to Include

When reporting, please include:

- A description of the vulnerability and its potential impact
- Reproduction steps or minimal reproduction code
- Affected versions or commits
- Suggested mitigation or fix (if available)

Reports are reviewed and addressed promptly by maintainers. For non-security bugs, please use the standard public [issue tracker](https://github.com/mindfire-test/zygote/issues).

## Security Practices

- **Credential Isolation:** Environment variables containing bundle decryption credentials (`ZYG_IDENTITY_FILE`, `ZYG_PASSPHRASE_FILE`, and `ZYG_PASSPHRASE`) are stripped before launching child agent processes.
- **Filesystem Confinement:** `materialise` RPCs are confined to `--dir` during `zyg record` and disabled during CLI `zyg replay` and `--continue-live`. All MCP tool paths are confined to `--root`, rejecting `..` traversal, NUL bytes, and symlinks at every path component.
- **Bounded Archive Imports:** Bundle and multi-run archive readers enforce read-time byte limits, reject special files and zip-slip entries, and cap Zstandard decompression expansion to prevent zip and decompression bombs.
- **Fail-Closed Redaction:** Bundle export scans files and effects against embedded secret rules and aborts if an unpermitted secret is detected.
- **Harness Effect Substitution vs. Process Isolation:** During `zyg replay` and `zyg verify --corpus`, recorded harness effect RPCs are served from the bundle's journal rather than calling recorded upstream APIs. During `--continue-live`, steps `0..K` replay from the journal and steps `> K` record live. Zygote does **not** sandbox the child agent process from the host network or filesystem — direct network calls or host writes outside the harness still execute unless isolated externally (for example, via a container or network namespace).

## Integrity, Authenticity & Confidentiality

| Property | Mechanism in Zygote | What It Proves / Protects |
|---|---|---|
| **Integrity (unsigned)** | BLAKE3 content-addressed object hashes + Merkle tree verification (`zyg verify`) | Detects corruption of any stored file blob, Merkle tree, spilled effect (`> 32 KiB`), or step root hash. Note: unsigned inline effect values (`<= 32 KiB` stored inline in `trace.json`) are not independently content-addressed; use `--sign` / `--verify-key` to detect manifest tampering. |
| **Authenticity & full manifest integrity** | Detached Ed25519 signature (`signature` entry) over RFC 8785 canonical `trace.json` (`--sign`, `--verify-key`) | Cryptographically proves the entire manifest (including inline effect values, step hashes, and metadata) was produced by the signing key holder and has not been modified |
| **Confidentiality** | `age` X25519 recipient or scrypt passphrase encryption (`--encrypt`) | Prevents unauthorized parties from reading prompts, code, or effects |

## Secret Detection & Redaction

Before exporting a bundle, Zygote scans all files (including CDC-chunked files) and effects using 7 embedded rules (`internal/redact/rules.toml`):

1. `aws-access-token`
2. `stripe-secret-key`
3. `rsa-private-key` (full PEM block: RSA, EC, DSA, OPENSSH, ENCRYPTED)
4. `pgp-private-key` (full PGP private key block)
5. `github-pat`
6. `anthropic-api-key`
7. `openai-api-key`

Action precedence is always `block > digest-only > redact`, regardless of match offset.

### Policy Configuration (`.zygote/redact.yaml`)

Default policy path: `<dir>/.zygote/redact.yaml` (override with `--policy`). Invalid actions or invalid glob patterns fail closed at load time.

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
- `block` (default): Abort export immediately.
- `redact`: Replace matched secret spans (including overlapping findings) with `***`.
- `digest-only`: Strip raw file content while keeping digest and metadata integrity.
- `ignore`: Allow the matched finding without modification.

Post-process an existing bundle:

```bash
zyg redact raw.zip --policy .zygote/redact.yaml -o clean.zip
```

## Encryption (`age`)

### Passphrase Encryption

Store passphrases in a `0600` file referenced by `ZYG_PASSPHRASE_FILE` rather than shell history:

```bash
printf 'example-test-passphrase\n' > /tmp/pass.txt
chmod 600 /tmp/pass.txt

ZYG_PASSPHRASE_FILE=/tmp/pass.txt \
  zyg record --dir ./workspace --agent "python3 $(pwd)/agents/agent.py" \
  --encrypt --passphrase -o encrypted.zip

ZYG_PASSPHRASE_FILE=/tmp/pass.txt zyg verify encrypted.zip
```

### X25519 Recipient Encryption

```bash
age-keygen -o identity.key
chmod 600 identity.key

PUBKEY=$(grep '^# public key:' identity.key | awk '{print $4}')
zyg record --dir ./workspace --agent "python3 $(pwd)/agents/agent.py" \
  --encrypt --recipient "$PUBKEY" -o encrypted.zip

zyg verify encrypted.zip --identity-file identity.key
```

## Ed25519 Signing & Verification

`zyg` loads raw Ed25519 key files:
- Private key (`--key`): raw 64-byte Ed25519 private key or 32-byte seed.
- Public key (`--verify-key`): raw 32-byte Ed25519 public key.

```bash
openssl genpkey -algorithm ED25519 -outform DER 2>/dev/null | tail -c 32 > signing.key
chmod 600 signing.key
openssl pkey -in <(printf '\x30\x2e\x02\x01\x00\x30\x05\x06\x03\x2b\x65\x70\x04\x22\x04\x20'; cat signing.key) \
  -inform DER -pubout -outform DER 2>/dev/null | tail -c 32 > signing.pub

zyg record --dir ./workspace --agent "python3 $(pwd)/agents/agent.py" \
  --compress --sign --key signing.key --encrypt --recipient "$PUBKEY" -o secured.zip

zyg verify secured.zip --identity-file identity.key --verify-key signing.pub
```
