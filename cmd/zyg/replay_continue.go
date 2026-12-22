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

	"github.com/mindfiredigital/zygote/harness"
	"github.com/mindfiredigital/zygote/internal/redact"
	"github.com/mindfiredigital/zygote/journal"
	"github.com/mindfiredigital/zygote/trace"
	"github.com/mindfiredigital/zygote/vfs"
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
	same, err := sameBundleTarget(bundlePath, opts.out)
	if err != nil {
		return fail(3, fmt.Sprintf("validating output bundle path: %v", err))
	}
	if same {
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

	if err := exportContinueBundleSafely(bundlePath, opts.out, cleanBundle.Store, cleanBundle.Recording, exportOpts...); err != nil {
		return fail(3, err.Error())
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

// exportContinueBundleSafely exports to a unique temporary file in the target directory,
// re-checks that outputPath does not alias inputPath, and atomically renames it into place.
// Using temp-file + rename prevents in-place truncation of the input inode even if a
// symlink or hard link to inputPath appears at outputPath concurrently.
func exportContinueBundleSafely(inputPath, outputPath string, store vfs.Store, rec trace.Recording, exportOpts ...trace.ExportOption) error {
	outDir := filepath.Dir(outputPath)
	tmpFile, err := os.CreateTemp(outDir, ".zyg-continue-*.zip")
	if err != nil {
		return fmt.Errorf("creating temporary output bundle: %w", err)
	}
	tmpPath := tmpFile.Name()
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("preparing temporary output bundle: %w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := trace.ExportFile(tmpPath, store, rec, exportOpts...); err != nil {
		return fmt.Errorf("exporting continued bundle: %w", err)
	}

	same, err := sameBundleTarget(inputPath, outputPath)
	if err != nil {
		return fmt.Errorf("validating output bundle path: %w", err)
	}
	if same {
		return fmt.Errorf("output bundle path must differ from input bundle path (original bundle is never modified)")
	}

	if err := os.Rename(tmpPath, outputPath); err != nil {
		return fmt.Errorf("moving continued bundle into place: %w", err)
	}
	cleanup = false
	return nil
}

// sameBundleTarget reports whether outputPath aliases inputPath via relative/absolute
// representations, path normalization, symlinks, symlinked parent directories, or hard links.
func sameBundleTarget(inputPath, outputPath string) (bool, error) {
	if filepath.Clean(outputPath) == filepath.Clean(inputPath) {
		return true, nil
	}
	absIn, err := filepath.Abs(inputPath)
	if err != nil {
		return false, err
	}
	absOut, err := filepath.Abs(outputPath)
	if err != nil {
		return false, err
	}
	if absIn == absOut {
		return true, nil
	}

	inInfo, inStatErr := os.Stat(absIn)
	outInfo, outStatErr := os.Stat(absOut)
	if inStatErr == nil && outStatErr == nil && os.SameFile(inInfo, outInfo) {
		return true, nil
	}

	if resolvePathBestEffort(absIn) == resolvePathBestEffort(absOut) {
		return true, nil
	}
	return false, nil
}

func resolvePathBestEffort(absPath string) string {
	if resolved, err := filepath.EvalSymlinks(absPath); err == nil {
		return filepath.Clean(resolved)
	}
	dir := filepath.Dir(absPath)
	if resolvedDir, err := filepath.EvalSymlinks(dir); err == nil {
		return filepath.Join(resolvedDir, filepath.Base(absPath))
	}
	return filepath.Clean(absPath)
}
