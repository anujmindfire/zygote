package main

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/mindfiredigital/zygote/harness"
	"github.com/mindfiredigital/zygote/internal/redact"
	"github.com/mindfiredigital/zygote/source/localdir"
	"github.com/mindfiredigital/zygote/trace"
	"github.com/mindfiredigital/zygote/vfs"
	"github.com/spf13/cobra"
)

type recordOptions struct {
	agent    string
	dir      string
	out      string
	sign     bool
	key      string
	compress bool
	autoStep bool
	enc      encryptFlags
}

func runRecord(app *cliApp, opts recordOptions) int {
	if opts.agent == "" {
		app.errorln("Error: --agent is required")
		return 3
	}

	exportOpts, err := opts.enc.exportOptions()
	if err != nil {
		app.errorf("Error: %v\n", err)
		return 3
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Setup signal handling for SIGINT and SIGTERM
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	go func() {
		select {
		case <-sigCh:
			app.errorln("\nReceived interrupt, finalizing recording...")
			cancel()
		case <-ctx.Done():
		}
	}()

	store := vfs.NewMemStore()
	var traceOpts []trace.Option
	if opts.autoStep {
		traceOpts = append(traceOpts, trace.WithAutoStep())
	}
	r := trace.Record(store, traceOpts...)

	adapter := localdir.New(opts.dir)
	if err := adapter.Load(ctx, r.World()); err != nil {
		app.errorf("Error loading directory: %v\n", err)
		return 3
	}
	r.Step("init")

	cmd, stdoutPipe, stdinPipe, stage, err := startAgentProcess(ctx, opts.agent, opts.dir, app.stderr)
	if err != nil {
		if stage == stageStart {
			app.errorf("Error starting agent: %v\n", err)
		} else {
			app.errorf("Error %v\n", err)
		}
		return 3
	}

	recHandler := harness.NewRecordHandler(r)
	recHandler.SetMaterialiseRoot(opts.dir)
	srv := harness.NewServer(stdoutPipe, stdinPipe, recHandler)
	srv.SetRequireHandshake(true)

	srvErr := srv.Serve()
	_ = stdinPipe.Close()
	if srvErr != nil {
		cancel()
	}

	cmdErr := cmd.Wait()

	exitCode := 0
	if srvErr != nil {
		app.errorf("Harness protocol error (or agent stopped): %v\n", srvErr)
		exitCode = 3
	} else if cmdErr != nil {
		app.errorf("Agent exited with error: %v\n", cmdErr)
		exitCode = 3
	}

	r.Finish()

	// Always save the bundle (NFR-3.6)
	rec := r.Recording()
	fid := adapter.Fidelity()
	rec.Fidelity = &trace.Fidelity{
		Tier:        string(fid.Tier),
		Limitations: fid.Limitations,
	}
	bundle := &trace.Bundle{
		Recording: rec,
		Store:     store,
	}

	policyPath := filepath.Join(opts.dir, ".zygote", "redact.yaml")
	policy, err := redact.LoadPolicy(policyPath)
	if err != nil {
		app.errorf("Error loading redact policy: %v\n", err)
		return 3
	}

	cleanBundle, err := trace.RedactBundle(bundle, policy)
	if err != nil {
		app.errorf("Redaction failed (fail-closed): %v\n", err)
		return 3
	}

	if opts.sign || opts.key != "" {
		if opts.key == "" {
			app.errorln("Error: --key <private-key-file> is required when --sign is specified")
			return 3
		}
		pk, err := trace.LoadPrivateKey(opts.key)
		if err != nil {
			app.errorf("Error loading private key: %v\n", err)
			return 3
		}
		exportOpts = append(exportOpts, trace.WithSigningKey(pk))
	}

	if opts.compress {
		exportOpts = append(exportOpts, trace.WithCompression(true))
	}

	if err := trace.ExportFile(opts.out, cleanBundle.Store, cleanBundle.Recording, exportOpts...); err != nil {
		app.errorf("Error exporting bundle: %v\n", err)
		return 3
	}

	if exitCode == 0 {
		app.printf("Successfully recorded run to %s\n", opts.out)
	} else {
		app.errorf("Saved partial recording to %s (exit code %d)\n", opts.out, exitCode)
	}
	return exitCode
}

func newRecordCmd(app *cliApp) *cobra.Command {
	var opts recordOptions
	cmd := &cobra.Command{
		Use:   "record",
		Short: "Record an agent run",
		Long: `Record an agent run into a portable, content-addressed bundle.

The --agent command executes via "sh -c" with its working directory set to --dir.
If your agent script or binary lives outside --dir, invoke it using an absolute path
(for example: --agent "python3 $(pwd)/agents/agent.py").`,
		Example: `  # Record an agent located inside the workspace directory
  zyg record --dir ./workspace --agent "python3 agent.py" -o run.zip

  # Record an agent located outside --dir using an absolute path
  zyg record --dir ./workspace --agent "python3 $(pwd)/agents/agent.py" -o run.zip`,
		RunE: func(_ *cobra.Command, _ []string) error {
			return exitCodeErr(runRecord(app, opts))
		},
	}
	cmd.Flags().StringVar(&opts.agent, "agent", "", "Trusted agent command to run via sh -c (working directory is --dir; use an absolute path for agents outside --dir)")
	cmd.Flags().StringVar(&opts.dir, "dir", ".", "Directory to record (also used as the agent's working directory)")
	opts.enc.register(cmd)
	cmd.Flags().StringVarP(&opts.out, "out", "o", "run.zip", "Output bundle file")
	cmd.Flags().BoolVar(&opts.sign, "sign", false, "Cryptographically sign bundle with an Ed25519 private key")
	cmd.Flags().StringVar(&opts.key, "key", "", "Path to Ed25519 private key file")
	cmd.Flags().BoolVar(&opts.compress, "compress", false, "Enable Zstandard (zstd) compression for bundle objects (FR-4.10)")
	cmd.Flags().BoolVar(&opts.autoStep, "auto-step", false, "Derive steps automatically from tool effects")
	return cmd
}
