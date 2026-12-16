# Security Policy

## Reporting a Vulnerability

Please do **not** open a public GitHub issue for security vulnerabilities.

Instead, report vulnerabilities using one of the following private channels:

1. **GitHub Security Advisories (preferred):** [Open a private security advisory](https://github.com/mindfire-test/zygote/security/advisories/new) on `mindfire-test/zygote`.
2. **Email:** Send an encrypted or plain-text report to **security@mindfiresolutions.com** with the subject `[zygote security] <short summary>`.

Include as much of the following as possible:

- Affected version / commit SHA and component (`vfs`, `trace`, `harness`, `cmd/zyg`, `source/*`, etc.).
- Minimal reproduction steps or proof-of-concept bundle/input.
- Expected vs. actual security impact.

## Response Timeline

- **Acknowledgment:** within 2 business days.
- **Initial triage & severity assessment:** within 5 business days.
- **Fix & coordinated disclosure:** we aim to publish a patched release and advisory within 30 days for High/Critical issues, crediting reporters unless anonymity is requested.

## Supported Versions

Security fixes are applied to the latest release on `main` / `development`.

## Trust Boundaries

- **Bundles (`*.zip`) are untrusted input:** `zyg` validates archive paths, entry counts, uncompressed sizes, BLAKE3 hashes, and optional Ed25519 signatures before trusting bundle contents.
- **`--agent` is trusted input only:** `zyg record`, `zyg replay`, and `zyg verify` execute the `--agent` string through `sh -c`. Never pass untrusted user input or untrusted PR-controlled values to `--agent`.

See [docs/threat-model.md](docs/threat-model.md) for the full threat model.
