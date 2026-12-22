---
id: index
title: Go Library
sidebar_label: Go Library
slug: /sdk/go
---

# Go Library

Zygote is written in Go (`1.26.10+`) with a small dependency footprint (7 direct root dependencies) and clean package boundaries so you can embed only what you need.

## Packages at a Glance

| Package | What it does | Key Exported Symbols |
|---|---|---|
| `vfs` | Copy-on-write virtual filesystem (`io/fs` compliant) | `NewMemStore`, `NewDiskStore`, `NewCompressedDiskStore`, `NewWorld`, `Fork`, `World.{WriteFile,WriteFileChunked,ReadFile,Remove,Snapshot,ApplyBatch,Store}`, `BuildSnapshot`, `Diff`, `Verify`, `VerifySnapshots`, `ParseHash`, `GC` |
| `journal` | Ordered effect log, streaming chunks, multi-actor scheduler | `NewRecorder`, `NewReplayer`, `Replay`, `ReplayChunks`, `ReplayChunksWithActor`, `DivergenceError`, `ValidateChunks` |
| `trace` | Runs, steps, bundles, signing, encryption, merge/split, live continuation | `Record`, `Replay`, `ReplayWithSubstitution`, `ContinueFromStep`, `ExportFile`, `ExportSignedFile`, `ImportFile`, `ImportBytes`, `ImportVerifiedFile`, `VerifyManifest`, `VerifyManifestBytes`, `RedactBundle`, `MergeFiles`, `SplitFile` |
| `harness` | Line-delimited JSON-RPC 2.0 stdio server & handlers | `NewServer`, `Server.SetRequireHandshake`, `NewRecordHandler`, `NewReplayHandler`, `NewContinueHandler`, `SetMaterialiseRoot`, `ExtendedHandler`, `ActorHandler`, `ChunkedHandler` |
| `mcp` | 10-tool confined Model Context Protocol server | `NewServer`, `Serve`, `Options`, `DefaultMaxRead` |

## End-to-End Go Example

Here is a complete Go program that records an agent run to `run.zip`, then replays it on a fresh store with a modified output to catch the `world-mismatch` divergence:

```go
package main

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/mindfiredigital/zygote/journal"
	"github.com/mindfiredigital/zygote/trace"
	"github.com/mindfiredigital/zygote/vfs"
)

func runAgent(
	world *vfs.World,
	model func(key string, fn func() ([]byte, error)) ([]byte, error),
	step func(name string) error,
	override string,
) error {
	ans, err := model("plan", func() ([]byte, error) {
		return []byte("draft v1"), nil
	})
	if err != nil {
		return err
	}
	content := ans
	if override != "" {
		content = []byte(override)
	}
	if err := world.WriteFile("PLAN.md", content, 0o644); err != nil {
		return err
	}
	return step("plan")
}

func main() {
	// 1. Record a run
	store := vfs.NewMemStore()
	rec := trace.Record(store)
	rec.Step("init")
	recordModel := func(key string, fn func() ([]byte, error)) ([]byte, error) {
		return rec.Recorder().Record("model", key, fn)
	}
	if err := runAgent(rec.World(), recordModel, func(n string) error { rec.Step(n); return nil }, ""); err != nil {
		log.Fatal(err)
	}
	if err := trace.ExportFile("run.zip", store, rec.Recording()); err != nil {
		log.Fatal(err)
	}

	// 2. Replay on a fresh store (recorded effects come from the bundle)
	replayStore := vfs.NewMemStore()
	bundle, err := trace.ImportFile("run.zip", replayStore)
	if err != nil {
		log.Fatal(err)
	}
	rep, err := trace.Replay(replayStore, &bundle)
	if err != nil {
		log.Fatal(err)
	}
	replayModel := func(key string, _ func() ([]byte, error)) ([]byte, error) {
		return rep.ReplayEffect("model", key)
	}
	err = runAgent(
		rep.World(),
		replayModel,
		func(n string) error { _, err := rep.Step(n); return err },
		"changed output",
	)
	var div *journal.DivergenceError
	if errors.As(err, &div) {
		fmt.Printf("Diverged at step %d [%s]: %s\n", div.Step, div.Class, div.Message)
	}
	_ = context.Background()
}
```

## Errors, Context & Concurrency

- **Checking errors:** Use `errors.Is` for sentinel errors (`vfs.ErrNotFound`, `vfs.ErrNotDir`, `vfs.ErrIsDir`, `vfs.ErrInvalidPath`, `source.ErrPathEscape`, `trace.ErrEncrypted`, `trace.ErrInvalidSignature`, `trace.ErrNoSignature`) and `errors.As` for `*journal.DivergenceError`.
- **Cancellation:** `vfs.Verify`, `vfs.VerifySnapshots`, `vfs.GC`, `source.Adapter.{Load,Apply}`, and `mcp.Serve` all accept `context.Context` and stop promptly when canceled.
- **Thread safety:** `vfs.MemStore`, `vfs.DiskStore`, `journal.Replayer`, `trace.RunRecorder`, `trace.RunReplayer`, and `trace.ContinuationRunner` are safe for concurrent use. An individual `vfs.World` is meant for one goroutine at a time — call `vfs.Fork` whenever you need a parallel branch.
