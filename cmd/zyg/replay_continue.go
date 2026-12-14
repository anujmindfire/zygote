package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/mindfire/zygote/harness"
	"github.com/mindfire/zygote/journal"
	"github.com/mindfire/zygote/pkg/redact"
	"github.com/mindfire/zygote/trace"
	"github.com/mindfire/zygote/vfs"
)

type continueOutput struct {
	Status            string `json:"status"`
	ContinuedFromStep int    `json:"continued_from_step"`
	Output            string `json:"output"`
	Steps             int    `json:"steps"`
}

func runReplayContinueLive(bundlePath string, extraOpts ...trace.ImportOption) int {
	fail := func(code int, msg string) int {
		if replayJSON {
			fmt.Printf(`{"status":"error","message":%q}`+"\n", msg)
		} else {
			fmt.Fprintf(os.Stderr, "Error: %s\n", msg)
		}
		return code
	}

	if replayUntil < 0 {
		return fail(2, "--continue-live requires --until <step> (non-negative)")
	}
	if replayOut == "" {
		return fail(2, "--continue-live requires -o/--out <new.zip>")
	}
	if filepath.Clean(replayOut) == filepath.Clean(bundlePath) {
		return fail(2, "output bundle path must differ from input bundle path (original bundle is never modified)")
	}

	exportOpts, err := replayEnc.exportOptions()
	if err != nil {
		return fail(2, err.Error())
	}

	store := vfs.NewMemStore()
	bundle, err := loadBundle(bundlePath, store, extraOpts...)
	if err != nil {
		return fail(2, fmt.Sprintf("importing bundle: %v", err))
	}

	cont, err := trace.ContinueFromStep(store, &bundle, replayUntil, filepath.Base(bundlePath))
	if err != nil {
		return fail(2, err.Error())
	}

	runCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cmd := exec.CommandContext(runCtx, "sh", "-c", replayAgent) //nolint:gosec
	cmd.Env = agentEnv()

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return fail(3, fmt.Sprintf("creating stdout pipe: %v", err))
	}
	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		return fail(3, fmt.Sprintf("creating stdin pipe: %v", err))
	}
	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		return fail(3, fmt.Sprintf("starting agent: %v", err))
	}

	srv := harness.NewServer(stdoutPipe, stdinPipe, harness.NewContinueHandler(cont))
	srvErr := srv.Serve()
	if srvErr != nil {
		cancel()
	}
	cmdErr := cmd.Wait()
	cancel()

	if srvErr != nil {
		var divErr *journal.DivergenceError
		if errors.As(srvErr, &divErr) {
			return printReplayOutcome(replayOutcome{
				Verdict:    verdictDiverged,
				Divergence: divErr,
				StepName:   recordedStepName(bundle.Recording.AllSteps(), divErr.Step),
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
			return printReplayOutcome(replayOutcome{
				Verdict:    verdictDiverged,
				Divergence: divErr,
				StepName:   recordedStepName(bundle.Recording.AllSteps(), divErr.Step),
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

	policy, err := redact.LoadPolicy(replayPolicy)
	if err != nil {
		return fail(3, fmt.Sprintf("loading redact policy: %v", err))
	}
	cleanBundle, err := trace.RedactBundle(outBundle, policy)
	if err != nil {
		return fail(3, fmt.Sprintf("redaction failed (fail-closed): %v", err))
	}

	if err := trace.ExportFile(replayOut, cleanBundle.Store, cleanBundle.Recording, exportOpts...); err != nil {
		return fail(3, fmt.Sprintf("exporting continued bundle: %v", err))
	}

	if replayJSON {
		b, _ := json.Marshal(continueOutput{
			Status:            "continued",
			ContinuedFromStep: replayUntil,
			Output:            replayOut,
			Steps:             len(cleanBundle.Recording.Steps),
		})
		fmt.Println(string(b))
	} else {
		fmt.Printf("Continued live from step %d and wrote %d steps to %s\n", replayUntil, len(cleanBundle.Recording.Steps), replayOut)
	}
	return 0
}
