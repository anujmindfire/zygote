// Package main provides the CLI for Zygote.
package main

import (
	"context"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/mindfire/zygote/vfs"
	"github.com/spf13/cobra"
)

type gcOptions struct {
	storePath   string
	keep        []string
	dryRun      bool
	gracePeriod time.Duration
}

func formatBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.2f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}

func runGC(ctx context.Context, app *cliApp, opts gcOptions) int {
	var keepSnaps []vfs.Snapshot

	for _, item := range opts.keep {
		for _, part := range strings.Split(item, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			hb, err := hex.DecodeString(part)
			if err != nil || len(hb) != 32 {
				app.errorf("Error: invalid snapshot hash %q: expected 64-character hex BLAKE3 hash\n", part)
				return 3
			}
			var h vfs.Hash
			copy(h[:], hb)
			keepSnaps = append(keepSnaps, vfs.Snapshot{Root: h})
		}
	}

	if len(keepSnaps) == 0 && !opts.dryRun {
		app.errorln("Warning: no --keep snapshots specified; all objects older than grace period will be pruned.")
	}

	store, err := vfs.NewDiskStore(opts.storePath)
	if err != nil {
		app.errorf("Error opening store at %q: %v\n", opts.storePath, err)
		return 2
	}

	gcOpts := vfs.GCOptions{
		DryRun:      opts.dryRun,
		GracePeriod: opts.gracePeriod,
	}

	res, err := vfs.GC(ctx, store, keepSnaps, gcOpts)
	if err != nil {
		app.errorf("Garbage collection failed: %v\n", err)
		return 2
	}

	if opts.dryRun {
		app.println("[dry-run] Garbage collection summary:")
		app.printf("  Store: %s\n", opts.storePath)
		app.printf("  Reachable objects: %d\n", res.ReachableObjects)
		app.printf("  Candidates for deletion: %d\n", res.CandidateObjects)
		app.printf("  Reclaimable space: %s (%d bytes)\n", formatBytes(res.ReclaimedBytes), res.ReclaimedBytes)
		if len(res.Candidates) > 0 {
			app.println("Candidates:")
			for _, c := range res.Candidates {
				app.printf("  - %x (%s)\n", c.Hash, formatBytes(c.Size))
			}
		}
	} else {
		app.println("Garbage collection complete:")
		app.printf("  Store: %s\n", opts.storePath)
		app.printf("  Reachable objects: %d\n", res.ReachableObjects)
		app.printf("  Deleted objects: %d\n", res.DeletedObjects)
		app.printf("  Reclaimed space: %s (%d bytes)\n", formatBytes(res.ReclaimedBytes), res.ReclaimedBytes)
	}
	return 0
}

func newGCCmd(app *cliApp) *cobra.Command {
	var opts gcOptions
	cmd := &cobra.Command{
		Use:   "gc",
		Short: "Garbage-collect unreferenced objects from the store",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return exitCodeErr(runGC(cmd.Context(), app, opts))
		},
	}
	cmd.Flags().StringVar(&opts.storePath, "store", ".zygote/store", "Path to on-disk object store directory")
	cmd.Flags().StringSliceVar(&opts.keep, "keep", nil, "Comma-separated list of snapshot root hashes to keep")
	cmd.Flags().BoolVar(&opts.dryRun, "dry-run", false, "Show candidates for deletion and reclaimed bytes without mutating disk")
	cmd.Flags().DurationVar(&opts.gracePeriod, "grace-period", vfs.DefaultGCGracePeriod, "Grace period window protecting recently written objects from deletion")
	return cmd
}
