# Zygote Threat Model (SRS NFR-4.7)

**Scope:** Zygote flight recorder library (`vfs`, `journal`, `trace`, `harness`, `mcp`, `internal/redact`), CLI (`zyg`), and runtime adapters (`source/*`).  
**Review Cadence:** Reviewed on every minor release (`0.x`, `1.x`).

---

## 1. Security Objectives & Invariants

1. **PR-1 — Pure Replay:** Replaying a bundle performs zero model calls, zero outbound network connections (verified by air-gap CI test, NFR-4.5), and writes nothing outside the active store.
2. **PR-2 — Fail Closed:** Any hash mismatch, missing object, invalid path, malformed manifest, harness protocol violation, invalid approvals file, or unconfigured secret match aborts immediately rather than continuing silently.
3. **Zero Telemetry (NFR-4.6):** No phone-home, license checks, or analytics exist in any code path.

---

## 2. Adversaries & Threat Scenarios

### 2.1 Primary Adversary: Accidental Disclosure by the Bundle Author

Because `run.zip` bundles are designed to be attached to bug reports and CI artifacts, they carry workspace files and model prompts by default (NFR-4.2). The primary risk is a developer accidentally publishing API keys, credentials, or proprietary source code.

**Defenses:**

- **Record-Time Secret Scanning (FR-9.1):** Embedded `gitleaks` ruleset (`internal/redact/rules.toml`) scans every file and effect value prior to export.
- **Fail-Closed Export (FR-9.5):** A secret match without an explicit `.zygote/redact.yaml` policy blocks export rather than emitting the credential.
- **Repository Redaction Policy & Digest-Only Retention (FR-9.2, FR-9.3):** Excludes sensitive paths/effect categories or replaces effect payloads with cryptographic digests.
- **Post-Processing (`zyg redact`, FR-9.4):** Strips sensitive content from an existing bundle and cryptographically re-derives all tree/step hashes.
- **Manifest Disclosure (FR-9.7):** `trace.json` explicitly declares `has_raw_prompts` and `redaction_applied`.
- **Encryption at Rest (FR-9.6):** Optional `age` (X25519 recipient or scrypt passphrase) encryption protects bundles shared over untrusted storage; decryption keys are stripped from child agent environments (`agentEnv()`).

### 2.2 Secondary Adversary: Hostile / Tampered Bundle Sent to a Victim

An attacker crafts a malicious `run.zip` to compromise a developer's machine or CI runner during `zyg inspect`, `zyg replay`, `zyg fork`, `zyg merge`, or `zyg verify`.

**Defenses:**

- **No Code Execution from Bundles (NFR-4.4):** A bundle is inert data (`trace.json` + content-addressed objects). Replay only executes the user-supplied `--agent` binary.
- **Strict Path Validation & Zip-Slip Protection (FR-1.7, FR-7.5, NFR-4.1, NFR-4.3):** Absolute paths, `..`, `.`, and doubled separators are rejected in VFS, adapters, and zip extraction. Symlinks and non-regular files are never followed (FR-1.10).
- **Cryptographic Integrity on Import (FR-4.3, FR-4.4, NFR-3.2, NFR-3.3):** Every object in `objects/` is hashed with BLAKE3 and verified against its filename; every step root and CAS effect reference (`value_ref`) is verified reachable before import succeeds.
- **Optional Detached Ed25519 Signatures (FR-4.8):** Verifies bundle provenance and tamper-resistance against a trusted public key.
- **Atomic Writes (NFR-3.1):** On-disk CAS objects and rewritten approval/bundle files use write-temp-and-rename so interrupted writes never corrupt existing data.

### 2.3 Tertiary Threats: CI & Adapter Boundaries

- **PR Comment Injection (M3-P3):** `zyg verify --markdown` escapes Markdown table cells, truncates messages, and caps output size; fork PRs without `pull-requests: write` fall back to the job summary.
- **Adapter Credential Leakage:** Remote sandbox adapters (`agentos`, `e2b`, `daytona`, `oci`) scrub authentication tokens from error messages and live in isolated Go modules so third-party SDKs never enter the core dependency graph.

---

## 3. Explicitly Out of Scope for v1

- **Compromised `--agent` binary:** Zygote treats the user's agent process as trusted to execute locally (sandboxing the agent process itself is the responsibility of the OS/container/sandbox runtime).
- **Confidentiality of unencrypted bundles:** Anyone holding an unencrypted `run.zip` can read its non-redacted contents via `unzip`. Use `--encrypt` (FR-9.6) or `zyg redact` (FR-9.4) before sharing sensitive runs.

---

## 4. Minor Release Review Checklist

- [ ] Verify embedded `gitleaks` ruleset is current and fail-closed redaction tests pass.
- [ ] Verify `govulncheck ./...` reports zero known vulnerabilities in core and adapter modules.
- [ ] Verify air-gap replay test (`TestReplayAirGapZeroNetwork`, NFR-4.5) passes in CI.
- [ ] Verify path-traversal and corrupt-bundle tests pass in `vfs`, `trace`, and `source/*`.
- [ ] Verify decryption key environment variables remain stripped from spawned agent processes.
