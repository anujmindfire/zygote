package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/mindfiredigital/zygote/journal"
	"github.com/mindfiredigital/zygote/trace"
)

type replayOptions struct {
	agent        string
	json         bool
	verifyKey    string
	substitute   string
	until        int
	continueLive bool
	out          string
	policy       string
	enc          encryptFlags
}

type substitutionOutput struct {
	Seq   int `json:"seq"`
	Bytes int `json:"bytes"`
}

type divergenceOutput struct {
	Status       string              `json:"status"`
	Class        string              `json:"class"`
	Step         int                 `json:"step"`
	Message      string              `json:"message"`
	Diff         []journal.FileDiff  `json:"diff,omitempty"`
	Substitution *substitutionOutput `json:"substitution,omitempty"`
}

type matchOutput struct {
	Status       string              `json:"status"`
	Substitution *substitutionOutput `json:"substitution,omitempty"`
}

func (app *cliApp) writeReplayError(asJSON bool, code int, textPrefix, msg string) int {
	if asJSON {
		b, _ := json.Marshal(struct {
			Status  string `json:"status"`
			Message string `json:"message"`
		}{Status: "error", Message: msg})
		app.println(string(b))
	} else {
		app.errorf("%s: %s\n", textPrefix, msg)
	}
	return code
}

func (app *cliApp) printReplayOutcome(asJSON bool, o replayOutcome, substOut *substitutionOutput, substFile string) int {
	switch o.Verdict {
	case verdictMatch:
		if asJSON {
			if substOut == nil {
				app.println(`{"status": "match"}`)
			} else {
				b, _ := json.Marshal(matchOutput{
					Status:       "match",
					Substitution: substOut,
				})
				app.println(string(b))
			}
		} else {
			if substOut != nil {
				app.printf("Substituted effect %d with %d bytes from %s\n", substOut.Seq, substOut.Bytes, substFile)
			}
			app.println("Replay matched all steps perfectly.")
		}
		return 0
	case verdictDiverged:
		d := o.Divergence
		if asJSON {
			b, _ := json.Marshal(divergenceOutput{
				Status:       "diverged",
				Class:        string(d.Class),
				Step:         d.Step,
				Message:      d.Message,
				Diff:         d.Diff,
				Substitution: substOut,
			})
			app.println(string(b))
		} else {
			if substOut != nil {
				app.printf("Substituted effect %d with %d bytes from %s\n", substOut.Seq, substOut.Bytes, substFile)
			}
			app.errorf("[!] DIVERGENCE DETECTED [%s] at step %d: %s\n", d.Class, d.Step, d.Message)
		}
		return 1
	}

	format := "Error: %v\n"
	switch o.Stage {
	case stageImport:
		format = "Error importing bundle: %v\n"
	case stageInit:
		format = "Error initializing replay: %v\n"
	case stagePipe:
		format = "Error %v\n"
	case stageStart:
		format = "Error starting agent: %v\n"
	case stageHarness:
		format = "Harness protocol error: %v\n"
	case stageAgent:
		format = "Agent exited with error: %v\n"
	case stageTimeout:
		format = "Replay timed out: %v\n"
	}
	if asJSON {
		b, _ := json.Marshal(struct {
			Status  string `json:"status"`
			Message string `json:"message"`
		}{Status: "error", Message: o.errMessage()})
		app.println(string(b))
	} else {
		app.errorf(format, o.Err)
	}
	if o.Verdict == verdictInvalid {
		return 2
	}
	return 3
}

func parseSubstitutionFlag(raw string) (*trace.Substitution, *substitutionOutput, string, error) {
	parts := strings.SplitN(raw, "=", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return nil, nil, "", errors.New("invalid --substitute format: expected <seq>=<file>")
	}

	seq, err := strconv.Atoi(parts[0])
	if err != nil || seq < 0 {
		return nil, nil, "", fmt.Errorf("invalid effect sequence number: %s", parts[0])
	}

	substFile := parts[1]
	val, err := os.ReadFile(substFile) //nolint:gosec // user-supplied substitution file path from --substitute flag
	if err != nil {
		return nil, nil, "", fmt.Errorf("error reading substitution file: %w", err)
	}

	subst := &trace.Substitution{
		Seq:   seq,
		Value: val,
	}
	substOut := &substitutionOutput{
		Seq:   subst.Seq,
		Bytes: len(subst.Value),
	}
	return subst, substOut, substFile, nil
}

func runReplay(app *cliApp, opts replayOptions, bundlePath string) int {
	if opts.agent == "" {
		return app.writeReplayError(opts.json, 3, "Error", "--agent is required")
	}

	var extraOpts []trace.ImportOption
	if opts.verifyKey != "" {
		k, err := trace.LoadPublicKey(opts.verifyKey)
		if err != nil {
			return app.writeReplayError(opts.json, 2, "Error loading public key", err.Error())
		}
		extraOpts = append(extraOpts, trace.WithVerifyKey(k))
	}

	if opts.continueLive {
		if opts.substitute != "" {
			return app.writeReplayError(opts.json, 3, "Error", "--substitute cannot be combined with --continue-live")
		}
		return runReplayContinueLive(app, opts, bundlePath, extraOpts...)
	}
	if opts.until >= 0 || opts.out != "" {
		return app.writeReplayError(opts.json, 3, "Error", "--until and --out require --continue-live")
	}

	var subst *trace.Substitution
	var substOut *substitutionOutput
	var substFile string
	if opts.substitute != "" {
		var err error
		subst, substOut, substFile, err = parseSubstitutionFlag(opts.substitute)
		if err != nil {
			return app.writeReplayError(opts.json, 3, "Error", err.Error())
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	outcome := app.replayBundleWithSubstitution(ctx, bundlePath, opts.agent, 0, subst, extraOpts...)
	return app.printReplayOutcome(opts.json, outcome, substOut, substFile)
}

func newReplayCmd(app *cliApp) *cobra.Command {
	var opts replayOptions
	cmd := &cobra.Command{
		Use:   "replay [run.zip]",
		Short: "Replay an agent run from a bundle",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return exitCodeErr(runReplay(app, opts, args[0]))
		},
	}
	cmd.Flags().StringVar(&opts.agent, "agent", "", "Trusted agent command to run via sh -c")
	cmd.Flags().BoolVar(&opts.json, "json", false, "Output machine-readable JSON")
	cmd.Flags().StringVar(&opts.verifyKey, "verify-key", "", "Public key file to verify bundle signature")
	cmd.Flags().StringVar(&opts.substitute, "substitute", "", "Substitute an effect value: <seq>=<file>")
	cmd.Flags().IntVar(&opts.until, "until", -1, "Replay up to step K before continuing live (requires --continue-live)")
	cmd.Flags().BoolVar(&opts.continueLive, "continue-live", false, "After verifying step K, switch to live recording and write a new bundle")
	cmd.Flags().StringVarP(&opts.out, "out", "o", "", "Output bundle path for --continue-live")
	cmd.Flags().StringVar(&opts.policy, "policy", ".zygote/redact.yaml", "Path to redaction policy for --continue-live")
	opts.enc.register(cmd)
	return cmd
}
