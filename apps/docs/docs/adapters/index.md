---
id: index
title: Runtime Adapters
sidebar_label: Runtime Adapters
slug: /adapters
---

# Runtime Adapters (`source/*`)

Zygote works alongside the runtime you already use. Runtime adapters move files between your environment (local folder, VM, cloud sandbox, or container) and `vfs.World` via two simple methods: `Load(ctx, w)` and `Apply(ctx, w)`. Each adapter also reports its capture fidelity (`TierA`, `TierB`, or `TierC`).

## Supported Adapters

| Adapter | Go Module | Fidelity | Required Env / Config | Test Coverage |
|---|---|---|---|---|
| **Localdir** | Root (`source/localdir`) | **Tier A** (full file capture, permissions, exclusions) | Local folder path | Unit + conformance passing |
| **AgentOS** | `source/agentos` | **Tier B** (step-boundary capture via VM API) | `AGENTOS_VM_TOKEN`, `AGENTOS_ENDPOINT`, VM ID | Unit + conformance passing (1 live test skipped without creds) |
| **E2B** | `source/e2b` | **Tier B** (step-boundary capture via E2B API) | `E2B_API_KEY`, Sandbox ID | Unit + conformance passing (1 live test skipped without creds) |
| **Daytona** | `source/daytona` | **Tier B** (step-boundary capture via Daytona SDK) | `DAYTONA_API_KEY`, Sandbox ID/Name | Unit + conformance passing (1 live test skipped without creds) |
| **OCI** | `source/oci` | **Tier B** (container archive API via Docker/Podman) | `DOCKER_HOST` + `OCI_CONTAINER_ID` | Unit + conformance passing (1 live test skipped without container) |

## Localdir (`source/localdir`)

Built into the root Go module and used by `zyg record`, `zyg fork`, and `zyg mcp`.

- Loads directories quickly with `World.ApplyBatch` (`vfs.BuildSnapshot`).
- Supports exclusion patterns (`.git`, `node_modules`, etc.) and `MaxFileSize`.
- Rejects `..` path traversal and symlink escapes (`source.ErrPathEscape`).

```go
adapter := localdir.New("./workspace")
if err := adapter.Load(ctx, world); err != nil {
    return err
}
// Restore a forked snapshot into a new directory:
if err := localdir.New("./restored").Apply(ctx, forkedWorld); err != nil {
    return err
}
```

## AgentOS (`source/agentos`)

- **Constructor:** `agentos.New(ctx, vmID, root, opts...)` (`WithEndpoint`, `WithHTTPClient`)
- **Credentials & Config:** `AGENTOS_VM_TOKEN` (required; scrubbed from all errors) and `AGENTOS_ENDPOINT` (or `WithEndpoint`).
- **Safety:** Strict path validation and response size caps.

## E2B (`source/e2b`)

- **Constructor:** `e2b.New(ctx, sandboxID, root, opts...)` (`WithAPIURL`, `WithSandboxURL`, `WithHTTPClient`)
- **Credentials:** `E2B_API_KEY` (scrubbed from all errors).
- **Safety:** Rejects traversal paths (`..`, `/`, NUL) and caps HTTP response sizes.

## Daytona (`source/daytona`)

- **Constructor:** `daytona.New(ctx, sandboxIDOrName, root)` (or `daytona.NewWithFileSystem(fsys, root)` for tests)
- **Credentials:** `DAYTONA_API_KEY` (scrubbed from all errors).
- **Safety:** Default timeouts, path traversal checks, and bounded reads.

## OCI (`source/oci`)

- **Constructor:** `oci.New(ctx, containerID, root, opts...)` (`WithBaseURL`, `WithHTTPClient`)
- **Connection:** Reads `DOCKER_HOST` (`unix://` or `tcp://`) with bounded default HTTP timeouts.
- **Safety:** Validates every tar archive path against traversal before loading into `vfs.World`.
