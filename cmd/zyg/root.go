package main

import (
	"errors"
	"fmt"
	"io"
	"log/slog"

	"github.com/spf13/cobra"
)

type cliApp struct {
	stdout       io.Writer
	stderr       io.Writer
	verbose      bool
	identityFile string
}

func (app *cliApp) printf(format string, args ...any) {
	_, _ = fmt.Fprintf(app.stdout, format, args...)
}

func (app *cliApp) println(args ...any) {
	_, _ = fmt.Fprintln(app.stdout, args...)
}

func (app *cliApp) errorf(format string, args ...any) {
	_, _ = fmt.Fprintf(app.stderr, format, args...)
}

func (app *cliApp) errorln(args ...any) {
	_, _ = fmt.Fprintln(app.stderr, args...)
}

type exitError struct {
	code int
}

func (e *exitError) Error() string {
	return fmt.Sprintf("exit status %d", e.code)
}

func exitCodeErr(code int) error {
	if code == 0 {
		return nil
	}
	return &exitError{code: code}
}

// Build metadata injected via GoReleaser ldflags.
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func formatVersion() string {
	return fmt.Sprintf("%s (commit %s, built %s)", version, commit, date)
}

func newRootCmd(app *cliApp) *cobra.Command {
	cmd := &cobra.Command{
		Use:           "zyg",
		Short:         "zygote — a flight recorder for AI agent runs",
		Version:       formatVersion(),
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRun: func(cmd *cobra.Command, _ []string) {
			initLogger(app.verbose, app.stderr)
			slog.Debug("starting command", "command", cmd.Name())
		},
	}

	cmd.PersistentFlags().BoolVarP(&app.verbose, "verbose", "v", false, "Enable structured debug logs on stderr (log/slog)")
	cmd.PersistentFlags().StringVar(&app.identityFile, "identity-file", "", "age identity file for decrypting bundles (env "+envIdentityFile+")")

	cmd.AddCommand(
		newDiffCmd(app),
		newForkCmd(app),
		newGCCmd(app),
		newInspectCmd(app),
		newMCPCmd(app),
		newMergeCmd(app),
		newRecordCmd(app),
		newRedactCmd(app),
		newReplayCmd(app),
		newSplitCmd(app),
		newStepsCmd(app),
		newVerifyCmd(app),
	)
	return cmd
}

func execute(args []string, stdout, stderr io.Writer) int {
	app := &cliApp{stdout: stdout, stderr: stderr}
	cmd := newRootCmd(app)
	cmd.SetArgs(args)
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	if err := cmd.Execute(); err != nil {
		var exitErr *exitError
		if errors.As(err, &exitErr) {
			return exitErr.code
		}
		app.errorf("Error: %v\n", err)
		return 3
	}
	return 0
}
