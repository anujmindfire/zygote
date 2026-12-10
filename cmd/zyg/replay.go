// Package main provides the CLI for Zygote.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/mindfire/zygote/journal"
	"github.com/mindfire/zygote/trace"
)

var (
	replayAgent        string
	replayJSON         bool
	replayVerifyKey    string
	replaySubstitute   string
	replayUntil        int
	replayContinueLive bool
	replayOut          string
	replayPolicy       string
	replayEnc          encryptFlags
)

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

func printReplayOutcome(o replayOutcome, substOut *substitutionOutput, substFile string) int {
	switch o.Verdict {
	case verdictMatch:
		if replayJSON {
			if substOut == nil {
				fmt.Println(`{"status": "match"}`)
			} else {
				b, _ := json.Marshal(matchOutput{
					Status:       "match",
					Substitution: substOut,
				})
				fmt.Println(string(b))
			}
		} else {
			if substOut != nil {
				fmt.Printf("Substituted effect %d with %d bytes from %s\n", substOut.Seq, substOut.Bytes, substFile)
			}
			fmt.Println("Replay matched all steps perfectly.")
		}
		return 0
	case verdictDiverged:
		d := o.Divergence
		if replayJSON {
			b, _ := json.Marshal(divergenceOutput{
				Status:       "diverged",
				Class:        string(d.Class),
				Step:         d.Step,
				Message:      d.Message,
				Diff:         d.Diff,
				Substitution: substOut,
			})
			fmt.Println(string(b))
		} else {
			if substOut != nil {
				fmt.Printf("Substituted effect %d with %d bytes from %s\n", substOut.Seq, substOut.Bytes, substFile)
			}
			fmt.Fprintf(os.Stderr, "[!] DIVERGENCE DETECTED [%s] at step %d: %s\n", d.Class, d.Step, d.Message)
		}
		return 1
	}

	format, jsonOK := "Error: %v\n", false
	switch o.Stage {
	case stageImport:
		format, jsonOK = "Error importing bundle: %v\n", true
	case stageInit:
		format, jsonOK = "Error initializing replay: %v\n", true
	case stagePipe:
		format = "Error %v\n"
	case stageStart:
		format = "Error starting agent: %v\n"
	case stageHarness:
		format, jsonOK = "Harness protocol error: %v\n", true
	case stageAgent:
		format, jsonOK = "Agent exited with error: %v\n", true
	}
	if replayJSON && jsonOK {
		fmt.Printf(`{"status":"error","message":%q}`+"\n", o.Err.Error())
	} else {
		fmt.Fprintf(os.Stderr, format, o.Err)
	}
	if o.Verdict == verdictInvalid {
		return 2
	}
	return 3
}

var replayCmd = &cobra.Command{
	Use:   "replay [run.zip]",
	Short: "Replay an agent run from a bundle",
	Args:  cobra.ExactArgs(1),
	Run: func(_ *cobra.Command, args []string) {
		if replayAgent == "" {
			fmt.Fprintln(os.Stderr, "Error: --agent is required")
			os.Exit(3)
		}

		var extraOpts []trace.ImportOption
		if replayVerifyKey != "" {
			k, err := trace.LoadPublicKey(replayVerifyKey)
			if err != nil {
				if replayJSON {
					fmt.Printf(`{"status":"error","message":%q}`+"\n", err.Error())
				} else {
					fmt.Fprintf(os.Stderr, "Error loading public key: %v\n", err)
				}
				os.Exit(2)
			}
			extraOpts = append(extraOpts, trace.WithVerifyKey(k))
		}

		if replayContinueLive {
			if replaySubstitute != "" {
				msg := "--substitute cannot be combined with --continue-live"
				if replayJSON {
					fmt.Printf(`{"status":"error","message":%q}`+"\n", msg)
				} else {
					fmt.Fprintf(os.Stderr, "Error: %s\n", msg)
				}
				os.Exit(2)
			}
			os.Exit(runReplayContinueLive(args[0], extraOpts...))
		}
		if replayUntil >= 0 || replayOut != "" {
			msg := "--until and --out require --continue-live"
			if replayJSON {
				fmt.Printf(`{"status":"error","message":%q}`+"\n", msg)
			} else {
				fmt.Fprintf(os.Stderr, "Error: %s\n", msg)
			}
			os.Exit(2)
		}

		var subst *trace.Substitution
		var substOut *substitutionOutput
		var substFile string
		if replaySubstitute != "" {
			parts := strings.SplitN(replaySubstitute, "=", 2)
			if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
				err := errors.New("invalid --substitute format: expected <seq>=<file>")
				if replayJSON {
					fmt.Printf(`{"status":"error","message":%q}`+"\n", err.Error())
				} else {
					fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				}
				os.Exit(2)
			}

			seq, err := strconv.Atoi(parts[0])
			if err != nil || seq < 0 {
				err := fmt.Errorf("invalid effect sequence number: %s", parts[0])
				if replayJSON {
					fmt.Printf(`{"status":"error","message":%q}`+"\n", err.Error())
				} else {
					fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				}
				os.Exit(2)
			}

			substFile = parts[1]
			val, err := os.ReadFile(substFile) //nolint:gosec
			if err != nil {
				if replayJSON {
					fmt.Printf(`{"status":"error","message":%q}`+"\n", fmt.Sprintf("error reading substitution file: %v", err))
				} else {
					fmt.Fprintf(os.Stderr, "Error reading substitution file: %v\n", err)
				}
				os.Exit(2)
			}

			subst = &trace.Substitution{
				Seq:   seq,
				Value: val,
			}
			substOut = &substitutionOutput{
				Seq:   subst.Seq,
				Bytes: len(subst.Value),
			}
		}

		outcome := replayBundleWithSubstitution(context.Background(), args[0], replayAgent, 0, subst, extraOpts...)
		os.Exit(printReplayOutcome(outcome, substOut, substFile))
	},
}

func init() {
	replayCmd.Flags().StringVar(&replayAgent, "agent", "", "Agent command to run")
	replayCmd.Flags().BoolVar(&replayJSON, "json", false, "Output machine-readable JSON")
	replayCmd.Flags().StringVar(&replayVerifyKey, "verify-key", "", "Public key file to verify bundle signature")
	replayCmd.Flags().StringVar(&replaySubstitute, "substitute", "", "Substitute an effect value: <seq>=<file>")
	replayCmd.Flags().IntVar(&replayUntil, "until", -1, "Replay up to step K before continuing live (requires --continue-live)")
	replayCmd.Flags().BoolVar(&replayContinueLive, "continue-live", false, "After verifying step K, switch to live recording and write a new bundle")
	replayCmd.Flags().StringVarP(&replayOut, "out", "o", "", "Output bundle path for --continue-live")
	replayCmd.Flags().StringVar(&replayPolicy, "policy", ".zygote/redact.yaml", "Path to redaction policy for --continue-live")
	replayEnc.register(replayCmd)
	rootCmd.AddCommand(replayCmd)
}
