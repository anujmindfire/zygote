package main

import (
	"context"
	"encoding/hex"
	"strconv"

	"github.com/mindfire-test/zygote/source/localdir"
	"github.com/mindfire-test/zygote/vfs"
	"github.com/spf13/cobra"
)

type forkOptions struct {
	into string
}

func runFork(app *cliApp, opts forkOptions, bundlePath, stepStr string) int {
	stepNum, err := strconv.Atoi(stepStr)
	if err != nil {
		app.errorf("Invalid step number: %v\n", err)
		return 3
	}

	if opts.into == "" {
		app.errorf("Error: --into is required\n")
		return 3
	}

	store := vfs.NewMemStore()
	bundle, err := app.loadBundle(bundlePath, store)
	if err != nil {
		app.errorf("Error loading bundle: %v\n", err)
		return 2
	}

	if stepNum < 0 || stepNum >= len(bundle.Recording.Steps) {
		app.errorf("Step out of range (max %d)\n", len(bundle.Recording.Steps)-1)
		return 3
	}

	step := bundle.Recording.Steps[stepNum]
	rootHex := step.Root

	hBytes, err := hex.DecodeString(rootHex)
	if err != nil {
		app.errorf("Invalid root hash in bundle: %v\n", err)
		return 2
	}

	var h vfs.Hash
	copy(h[:], hBytes)

	world := vfs.Fork(store, vfs.Snapshot{Root: h})

	adapter := localdir.New(opts.into)
	if err := adapter.Apply(context.Background(), world); err != nil {
		app.errorf("Error exporting world to %s: %v\n", opts.into, err)
		return 3
	}

	app.printf("Successfully materialised step %d (%s) into %s\n", stepNum, step.Name, opts.into)
	return 0
}

func newForkCmd(app *cliApp) *cobra.Command {
	var opts forkOptions
	cmd := &cobra.Command{
		Use:   "fork [run.zip] [step]",
		Short: "Materialize a step into a local directory",
		Args:  cobra.ExactArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			return exitCodeErr(runFork(app, opts, args[0], args[1]))
		},
	}
	cmd.Flags().StringVar(&opts.into, "into", "", "Directory to materialise the world into")
	return cmd
}
