---
id: index
title: Runtime Adapters
sidebar_label: Runtime Adapters
slug: /adapters
---

# Runtime Adapters (`source/*`)

Zygote does not replace your execution runtime. Instead, `source.Adapter` implementations move filesystem state between a runtime and `vfs.World` (`Load(ctx, w)` and `Apply(ctx, w)`), declaring an honest **fidelity tier** (`TierA`, `TierB`, `TierC`).

## Adapter Matrix

| Adapter | Go Module | Fidelity | Prerequisites / Credentials | Test Status |
|---|---|---|---|---|
| **Localdir** | Root (`source/localdir`) | **Tier A** (full file capture, permissions, exclusions) | Local directory | Unit + conformance passing |
| **AgentOS** | `source/agentos` | **Tier B** (step-boundary capture via VM API) | `AGENTOS_VM_TOKEN`, `AGENTOS_ENDPOINT`, VM ID | Unit + conformance passing; 1 live integration test skipped without credentials |
| **E2B** | `source/e2b` | **Tier B** (step-boundary capture via E2B sandbox API) | `E2B_API_KEY`, Sandbox ID | Unit + conformance passing; 1 live integration test skipped without credentials |
| **Daytona** | `source/daytona` | **Tier B** (step-boundary capture via Daytona SDK) | `DAYTONA_API_KEY`, Sandbox ID/Name | Unit + conformance passing; 1 live integration test skipped without credentials |
| **OCI** | `source/oci` | **Tier B** (container archive API via Docker/Podman socket) | `DOCKER_HOST` / container engine + `OCI_CONTAINER_ID` | Unit + conformance passing; 1 live integration test skipped without live container |

## Localdir (`source/localdir`)

Built into the root module and used by `zyg record`, `zyg fork`, and `zyg mcp`.

- Uses `World.ApplyBatch` (`vfs.BuildSnapshot`) for scalable directory loading.
- Honors exclusion patterns (`.git`, `node_modules`, etc.) and `MaxFileSize`.
- Rejects path traversal (`..`, absolute escapes) and symlink escapes (`source.ErrPathEscape`).

```go
adapter := localdir.New("./workspace")
if err := adapter.Load(ctx, world); err != nil {
    return err
}
// Later materialize a forked snapshot back to disk:
if err := localdir.New("./restored").Apply(ctx, forkedWorld); err != nil {
    return err
}
```

## AgentOS (`source/agentos`)

- **Constructor:** `agentos.New(ctx, vmID, root, opts...)` (`WithEndpoint`, `WithHTTPClient`)
- **Credentials & Configuration:** `AGENTOS_VM_TOKEN` (required; scrubbed from all error messages) and `AGENTOS_ENDPOINT` (or `WithEndpoint`).
- **Security:** Enforces strict path validation and response size caps.

## E2B (`source/e2b`)

- **Constructor:** `e2b.New(ctx, sandboxID, root, opts...)` (`WithAPIURL`, `WithSandboxURL`, `WithHTTPClient`)
- **Credentials:** `E2B_API_KEY` (scrubbed from all error messages).
- **Security:** Rejects traversal entry names (`..`, `/`, NUL) and bounds HTTP response bodies.

## Daytona (`source/daytona`)

- **Constructor:** `daytona.New(ctx, sandboxIDOrName, root)` (or `daytona.NewWithFileSystem(fsys, root)` for testing)
- **Credentials:** `DAYTONA_API_KEY` (scrubbed from all errors).
- **Security:** Enforces default timeouts, path traversal rejection, and bounded reads.

## OCI (`source/oci`)

- **Constructor:** `oci.New(ctx, containerID, root, opts...)` (`WithBaseURL`, `WithHTTPClient`)
- **Host resolution:** Uses `DOCKER_HOST` (`unix://` or `tcp://`, rejecting unsupported schemes) with bounded default HTTP timeouts.
- **Security:** Validates tar archive paths against traversal before loading into `vfs.World`.
