# Security Policy

## Supported Versions

`zygote` maintains security support for the current release series.

| Version | Supported          |
| ------- | ------------------ |
| v0.x    | :white_check_mark: |
| main    | :white_check_mark: |

## Reporting a Vulnerability

The `zygote` team takes the security of our software seriously. If you discover a security vulnerability, please report it responsibly through the repository issue tracker at [https://github.com/mindfiredigital/zygote/issues](https://github.com/mindfiredigital/zygote/issues) without including live credentials, private keys, or sensitive customer data.

### Information to Include

To help us triage and resolve the issue quickly, please include as much of the following information as possible:

- **Type of issue**: (e.g. credential leakage, path traversal, symlink escape, zip/zstd decompression bomb, signature verification bypass, redaction bypass, race condition).
- **Reproduction steps**: A minimal reproducible example, test case, or step-by-step instructions.
- **Affected versions**: The version, release tag, or commit hash where the vulnerability was observed.
- **Potential impact**: What an attacker could achieve by exploiting the vulnerability.
- **Suggested mitigation**: Proposed patch or temporary workaround (if available).

### Response & Handling Process

- **Acknowledgement**: We will acknowledge receipt of your vulnerability report within 48 hours.
- **Assessment**: We will assess the severity and impact within 5 business days.
- **Fix & Disclosure**: Once a fix is verified, we will publish a patch release with release notes crediting reporters unless anonymity is requested.

### Non-Security Inquiries and General Bugs

For normal bugs, documentation questions, and feature requests, please open a standard issue at [https://github.com/mindfiredigital/zygote/issues](https://github.com/mindfiredigital/zygote/issues).
