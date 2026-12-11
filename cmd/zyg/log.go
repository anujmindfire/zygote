package main

import (
	"io"
	"log/slog"
	"os"
)

// initLogger configures structured slog logging on w (defaulting to stderr) (SRS NFR-5.6).
// Library packages emit no logs by default; CLI diagnostics write only to stderr
// so machine-readable stdout (e.g. --json) is never polluted.
func initLogger(isVerbose bool, w io.Writer) *slog.Logger {
	if w == nil {
		w = os.Stderr
	}
	level := slog.LevelWarn
	if isVerbose {
		level = slog.LevelDebug
	}
	logger := slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{
		Level: level,
	}))
	slog.SetDefault(logger)
	return logger
}
