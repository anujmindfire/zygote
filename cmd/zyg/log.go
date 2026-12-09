package main

import (
	"log/slog"
	"os"
)

var verbose bool

// initLogger configures structured slog logging on stderr (SRS NFR-5.6).
// Library packages emit no logs by default; CLI diagnostics write only to stderr
// so machine-readable stdout (e.g. --json) is never polluted.
func initLogger(isVerbose bool) *slog.Logger {
	level := slog.LevelWarn
	if isVerbose {
		level = slog.LevelDebug
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
		Level: level,
	}))
	slog.SetDefault(logger)
	return logger
}
