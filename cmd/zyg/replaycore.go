package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"time"

	"github.com/mindfiredigital/zygote/harness"
	"github.com/mindfiredigital/zygote/journal"
	"github.com/mindfiredigital/zygote/trace"
	"github.com/mindfiredigital/zygote/vfs"
)

const (
	verdictMatch    = "match"
	verdictDiverged = "diverged"
	verdictInvalid  = "invalid"
	verdictError    = "error"

	agentExitGrace = 5 * time.Second
)

type replayStage int

const (
	stageNone replayStage = iota
	stageImport
	stageInit
	stagePipe
	stageStart
	stageHarness
	stageAgent
	stageTimeout
)

type replayOutcome struct {
	Verdict    string
	Stage      replayStage
	Err        error
	Divergence *journal.DivergenceError
	StepName   string
}

func recordedStepName(steps []trace.Step, n int) string {
	if n <= 0 {
		return ""
	}
	for _, s := range steps {
		if s.N == n {
			return s.Name
		}
		if name := recordedStepName(s.Children, n); name != "" {
			return name
		}
	}
	return ""
}

func startAgentProcess(ctx context.Context, agentCmd, dir string, stderr io.Writer) (*exec.Cmd, io.ReadCloser, io.WriteCloser, replayStage, error) {
	cmd := exec.CommandContext(ctx, "sh", "-c", agentCmd) //nolint:gosec // user-specified agent command is intentionally executed via shell
	configureAgentProcess(cmd)
	cmd.Env = agentEnv()
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Stderr = stderr

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, nil, stagePipe, fmt.Errorf("creating stdout pipe: %w", err)
	}
	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, nil, stagePipe, fmt.Errorf("creating stdin pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, nil, stageStart, err
	}
	return cmd, stdoutPipe, stdinPipe, stageNone, nil
}

func (o replayOutcome) errMessage() string {
	switch o.Stage {
	case stageStart:
		return "starting agent: " + o.Err.Error()
	case stageHarness:
		return "harness protocol error: " + o.Err.Error()
	case stageAgent:
		return "agent exited with error: " + o.Err.Error()
	}
	return o.Err.Error()
}

func failedReplay(verdict string, stage replayStage, err error) replayOutcome {
	return replayOutcome{Verdict: verdict, Stage: stage, Err: err}
}

func agentEndedNormally(waitErr error, killed bool) bool {
	if waitErr == nil {
		return true
	}
	if !killed {
		return false
	}
	var exitErr *exec.ExitError
	return errors.Is(waitErr, context.Canceled) || errors.Is(waitErr, exec.ErrWaitDelay) || errors.As(waitErr, &exitErr)
}

func (app *cliApp) replayBundle(ctx context.Context, path, agentCmd string, timeout time.Duration, extra ...trace.ImportOption) replayOutcome {
	return app.replayBundleWithSubstitution(ctx, path, agentCmd, timeout, nil, extra...)
}

func (app *cliApp) replayBundleWithSubstitution(ctx context.Context, path, agentCmd string, timeout time.Duration, subst *trace.Substitution, extra ...trace.ImportOption) replayOutcome {
	return app.replayWith(ctx, func(store vfs.Store) (trace.Bundle, error) { return app.loadBundle(path, store, extra...) }, agentCmd, timeout, subst)
}

// replayRun replays one run of an already opened archive, or the only run of a single-run bundle (named "").
func (app *cliApp) replayRun(ctx context.Context, a *trace.Archive, run, agentCmd string, timeout time.Duration) replayOutcome {
	return app.replayWith(ctx, func(store vfs.Store) (trace.Bundle, error) { return a.ImportRun(run, store) }, agentCmd, timeout, nil)
}

func (app *cliApp) replayWith(ctx context.Context, load func(vfs.Store) (trace.Bundle, error), agentCmd string, timeout time.Duration, subst *trace.Substitution) replayOutcome {
	store := vfs.NewMemStore()

	bundle, err := load(store)
	if err != nil {
		return failedReplay(verdictInvalid, stageImport, err)
	}

	r, err := trace.ReplayWithSubstitution(store, &bundle, subst)
	if err != nil {
		return failedReplay(verdictInvalid, stageInit, err)
	}

	base := ctx
	if timeout > 0 {
		var stop context.CancelFunc
		base, stop = context.WithTimeout(ctx, timeout)
		defer stop()
	}
	runCtx, cancel := context.WithCancel(base)
	defer cancel()

	cmd, stdoutPipe, stdinPipe, stage, err := startAgentProcess(runCtx, agentCmd, "", app.stderr)
	if err != nil {
		return failedReplay(verdictError, stage, err)
	}

	// ReplayHandler intentionally leaves materialiseRoot unset so materialise RPCs
	// fail closed during pure replay (PR-1, NFR-4.1).
	srv := harness.NewServer(stdoutPipe, stdinPipe, harness.NewReplayHandler(r))
	srv.SetRequireHandshake(true)
	serveDone := make(chan error, 1)
	go func() { serveDone <- srv.Serve() }()

	var srvErr error
	serveFinished := false
	select {
	case srvErr = <-serveDone:
		serveFinished = true
	case <-runCtx.Done():
	}

	// Always close stdin first so the agent observes EOF cleanly before waiting/killing.
	_ = stdinPipe.Close()

	var waitErr error
	killed := false
	if serveFinished && srvErr == nil && runCtx.Err() == nil {
		waitCh := make(chan error, 1)
		go func() { waitCh <- cmd.Wait() }()
		select {
		case waitErr = <-waitCh:
		case <-time.After(agentExitGrace):
			killed = true
			cancel()
			waitErr = <-waitCh
		}
	} else {
		killed = true
		cancel()
		waitErr = cmd.Wait()
	}

	if !serveFinished {
		_ = stdoutPipe.Close()
		<-serveDone
	}

	if err := base.Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			err = errors.New("timed out")
		}
		return failedReplay(verdictError, stageTimeout, err)
	}

	ended := agentEndedNormally(waitErr, killed)
	if srvErr == nil && ended {
		if srvErr = r.Finish(); srvErr == nil {
			srvErr = r.CheckComplete()
		}
	}

	if srvErr != nil {
		var divErr *journal.DivergenceError
		if errors.As(srvErr, &divErr) {
			return replayOutcome{Verdict: verdictDiverged, Divergence: divErr, StepName: recordedStepName(bundle.Recording.Steps, divErr.Step)}
		}
		return failedReplay(verdictError, stageHarness, srvErr)
	}
	if !ended {
		return failedReplay(verdictError, stageAgent, waitErr)
	}
	return replayOutcome{Verdict: verdictMatch}
}
