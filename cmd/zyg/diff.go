package main

import (
	"strconv"

	"github.com/mindfiredigital/zygote/vfs"
	"github.com/spf13/cobra"
)

func runDiff(app *cliApp, bundlePath, stepAStr, stepBStr string) int {
	stepA, err := strconv.Atoi(stepAStr)
	if err != nil {
		app.errorf("Invalid step A: %v\n", err)
		return 3
	}

	stepB, err := strconv.Atoi(stepBStr)
	if err != nil {
		app.errorf("Invalid step B: %v\n", err)
		return 3
	}

	store := vfs.NewMemStore()
	bundle, err := app.loadBundle(bundlePath, store)
	if err != nil {
		app.errorf("Error loading bundle: %v\n", err)
		return 2
	}

	if stepA < 0 || stepA >= len(bundle.Recording.Steps) || stepB < 0 || stepB >= len(bundle.Recording.Steps) {
		app.errorf("Step out of range (max %d)\n", len(bundle.Recording.Steps)-1)
		return 3
	}

	sa := bundle.Recording.Steps[stepA]
	sb := bundle.Recording.Steps[stepB]

	rootA, err := vfs.ParseHash(sa.Root)
	if err != nil {
		app.errorf("Invalid root hash at step %d: %v\n", stepA, err)
		return 2
	}
	rootB, err := vfs.ParseHash(sb.Root)
	if err != nil {
		app.errorf("Invalid root hash at step %d: %v\n", stepB, err)
		return 2
	}

	changes, err := vfs.Diff(store, vfs.Snapshot{Root: rootA}, vfs.Snapshot{Root: rootB})
	if err != nil {
		app.errorf("Error computing diff: %v\n", err)
		return 3
	}

	app.printf("Comparing step %d (%s) -> step %d (%s):\n", stepA, sa.Name, stepB, sb.Name)

	if len(changes) == 0 {
		app.println("No files changed.")
		return 0
	}

	for _, c := range changes {
		var k string
		switch c.Kind {
		case vfs.Added:
			k = "[ADDED]   "
		case vfs.Deleted:
			k = "[DELETED] "
		case vfs.Modified:
			k = "[MODIFIED]"
		}
		app.printf("%s %s\n", k, c.Path)
	}
	return 0
}

func newDiffCmd(app *cliApp) *cobra.Command {
	return &cobra.Command{
		Use:   "diff [run.zip] [stepA] [stepB]",
		Short: "Show what changed between two steps",
		Args:  cobra.ExactArgs(3),
		RunE: func(_ *cobra.Command, args []string) error {
			return exitCodeErr(runDiff(app, args[0], args[1], args[2]))
		},
	}
}
