// Package main provides the CLI for Zygote.
package main

import (
	"log/slog"

	"github.com/spf13/cobra"
)

var rootCmd = &cobra.Command{
	Use:   "zyg",
	Short: "zygote — a flight recorder for AI agent runs",
	PersistentPreRun: func(cmd *cobra.Command, _ []string) {
		initLogger(verbose)
		slog.Debug("starting command", "command", cmd.Name())
	},
}

func init() {
	rootCmd.PersistentFlags().BoolVarP(&verbose, "verbose", "v", false, "Enable structured debug logs on stderr (log/slog)")
}
