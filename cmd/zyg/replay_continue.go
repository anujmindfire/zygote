package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/mindfire-test/zygote/harness"
	"github.com/mindfire-test/zygote/internal/redact"
	"github.com/mindfire-test/zygote/journal"
	"github.com/mindfire-test/zygote/trace"
	"github.com/mindfire-test/zygote/vfs"
)

type continueOutput struct {
	Status            string `json:"status"`
	ContinuedFromStep int    `json:"continued_from_step"`
	Output            string `json:"output"`
	Steps             int    `json:"steps"`
}

func runReplayContinueLive(app *cliApp, opts replayOptions, bundlePath string, extraOpts ...trace.ImportOption) int {
	fail := func(code int, msg string) int {
		return app.writeReplayError(opts.json, code, "Error", msg)
	}

	if opts.until < 0 {
		return fail(3, "--continue-live requires --until <step> (non-negative)")
	}
	if opts.out == "" {
		return fail(3, "--continue-live requires -o/--out <new.zip>")
	}
	if filepath.Clean(opts.out) == filepath.Clean(bundlePath) {
		return fail(3, "output bundle path must differ from input bundle path (original bundle is never modified)")
	}

	exportOpts, err := opts.enc.exportOptions()
	if err != nil {
		return fail(3, err.Error())
	}

	store := vfs.NewMemStore()
	bundle, err := app.loadBundle(bundlePath, store, extraOpts...)
	if err != nil {
		return fail(2, fmt.Sprintf("importing bundle: %v", err))
	}

	cont, err := trace.ContinueFromStep(store, &bundle, opts.until, filepath.Base(bundlePath))
	if err != nil {
		return fail(2, err.Error())
	}

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	runCtx, cancel := context.WithCancel(sigCtx)
	defer cancel()

	cmd, stdoutPipe, stdinPipe, stage, err := startAgentProcess(runCtx, opts.agent, "", app.stderr)
	if err != nil {
		if stage == stageStart {
			return fail(3, fmt.Sprintf("starting agent: %v", err))
		}
		return fail(3, err.Error())
	}

	// ContinueHandler intentionally leaves materialiseRoot unset so materialise RPCs
	// fail closed during CLI live continuation (NFR-4.1).
	srv := harness.NewServer(stdoutPipe, stdinPipe, harness.NewContinueHandler(cont))
	srv.SetRequireHandshake(true)
	srvErr := srv.Serve()
	_ = stdinPipe.Close()
	if srvErr != nil || runCtx.Err() != nil {
		cancel()
	}
	cmdErr := cmd.Wait()
	cancel()

	if srvErr != nil {
		var divErr *journal.DivergenceError
		if errors.As(srvErr, &divErr) {
			return app.printReplayOutcome(opts.json, replayOutcome{
				Verdict:    verdictDiverged,
				Divergence: divErr,
				StepName:   recordedStepName(bundle.Recording.Steps, divErr.Step),
			}, nil, "")
		}
		return fail(3, fmt.Sprintf("harness protocol error: %v", srvErr))
	}

	if !agentEndedNormally(cmdErr, false) {
		return fail(3, fmt.Sprintf("agent exited with error: %v", cmdErr))
	}

	if err := cont.CheckReached(); err != nil {
		var divErr *journal.DivergenceError
		if errors.As(err, &divErr) {
			return app.printReplayOutcome(opts.json, replayOutcome{
				Verdict:    verdictDiverged,
				Divergence: divErr,
				StepName:   recordedStepName(bundle.Recording.Steps, divErr.Step),
			}, nil, "")
		}
		return fail(3, err.Error())
	}

	cont.Finish()
	rec := cont.Recording()
	outBundle := &trace.Bundle{
		Recording: rec,
		Store:     store,
	}

	policy, err := redact.LoadPolicy(opts.policy)
	if err != nil {
		return fail(3, fmt.Sprintf("loading redact policy: %v", err))
	}
	cleanBundle, err := trace.RedactBundle(outBundle, policy)
	if err != nil {
		return fail(3, fmt.Sprintf("redaction failed (fail-closed): %v", err))
	}

	if err := trace.ExportFile(opts.out, cleanBundle.Store, cleanBundle.Recording, exportOpts...); err != nil {
		return fail(3, fmt.Sprintf("exporting continued bundle: %v", err))
	}

	if opts.json {
		b, _ := json.Marshal(continueOutput{
			Status:            "continued",
			ContinuedFromStep: opts.until,
			Output:            opts.out,
			Steps:             len(cleanBundle.Recording.Steps),
		})
		app.println(string(b))
	} else {
		app.printf("Continued live from step %d and wrote %d steps to %s\n", opts.until, len(cleanBundle.Recording.Steps), opts.out)
	}
	return 0
}
