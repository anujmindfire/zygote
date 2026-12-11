// Package main provides the CLI for Zygote.
package main

import (
	"fmt"
	"io"

	"github.com/mindfire/zygote/trace"
	"github.com/mindfire/zygote/vfs"
	"github.com/spf13/cobra"
)

func runSteps(app *cliApp, bundlePath string) int {
	store := vfs.NewMemStore()

	bundle, err := app.loadBundle(bundlePath, store)
	if err != nil {
		app.errorf("Error: %v\n", err)
		return 2 // bundle invalid
	}

	tree := trace.BuildStepTree(bundle.Recording.Steps)

	app.printf("%-5s %-30s %-12s %-8s %s\n", "STEP", "NAME", "HASH", "EFFECTS", "ACTOR")
	printStepTree(app.stdout, tree, "")
	return 0
}

func printStepTree(w io.Writer, steps []trace.Step, indent string) {
	for i, s := range steps {
		hashStr := s.Root
		if len(hashStr) > 8 {
			hashStr = hashStr[:8]
		}
		actorStr := s.Actor
		if actorStr != "" {
			actorStr = "[" + actorStr + "]"
		}

		var linePrefix string
		var nextIndent string
		if indent != "" {
			if i == len(steps)-1 {
				linePrefix = indent + "└── "
				nextIndent = indent + "    "
			} else {
				linePrefix = indent + "├── "
				nextIndent = indent + "│   "
			}
		} else if len(s.Children) > 0 {
			nextIndent = "  "
		}

		displayName := linePrefix + s.Name
		_, _ = fmt.Fprintf(w, "%-5d %-30s %-12s %-8d %s\n", s.N, displayName, hashStr, s.Effects, actorStr)
		if len(s.Children) > 0 {
			printStepTree(w, s.Children, nextIndent)
		}
	}
}

func newStepsCmd(app *cliApp) *cobra.Command {
	return &cobra.Command{
		Use:   "steps [run.zip]",
		Short: "List steps in a recording",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return exitCodeErr(runSteps(app, args[0]))
		},
	}
}
