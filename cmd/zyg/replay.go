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

func parseSubstitution(spec string) (*trace.Substitution, string, error) {
	parts := strings.SplitN(spec, "=", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return nil, "", errors.New("invalid --substitute format: expected <seq>=<file>")
	}
	seq, err := strconv.Atoi(parts[0])
	if err != nil || seq < 0 {
		return nil, "", fmt.Errorf("invalid effect sequence number: %s", parts[0])
	}
	file := parts[1]
	val, err := os.ReadFile(file) //nolint:gosec
	if err != nil {
		return nil, "", fmt.Errorf("reading substitution file: %w", err)
	}
	return &trace.Substitution{Seq: seq, Value: val}, file, nil
}

func printReplayOutcome(o replayOutcome, substOut *substitutionOutput) int {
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
			os.Exit(runReplayContinueLive(args[0]))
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
		if replaySubstitute != "" {
			var substFile string
			var err error
			subst, substFile, err = parseSubstitution(replaySubstitute)
			if err != nil {
				if replayJSON {
					fmt.Printf(`{"status":"error","message":%q}`+"\n", err.Error())
				} else {
					fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				}
				os.Exit(2)
			}
			substOut = &substitutionOutput{Seq: subst.Seq, Bytes: len(subst.Value)}
			if !replayJSON {
				fmt.Printf("Substituted effect %d with %d bytes from %s\n", subst.Seq, len(subst.Value), substFile)
			}
		}

		os.Exit(printReplayOutcome(replayBundleWithSubstitution(context.Background(), args[0], replayAgent, 0, subst), substOut))
	},
}

func init() {
	replayCmd.Flags().StringVar(&replayAgent, "agent", "", "Agent command to run")
	replayCmd.Flags().BoolVar(&replayJSON, "json", false, "Output machine-readable JSON")
	replayCmd.Flags().StringVar(&replaySubstitute, "substitute", "", "Substitute an effect value in memory: <seq>=<file>")
	replayCmd.Flags().IntVar(&replayUntil, "until", -1, "Replay up to step K before continuing live (requires --continue-live)")
	replayCmd.Flags().BoolVar(&replayContinueLive, "continue-live", false, "After verifying step K, switch to live recording and write a new bundle")
	replayCmd.Flags().StringVarP(&replayOut, "out", "o", "", "Output bundle path for --continue-live")
	replayCmd.Flags().StringVar(&replayPolicy, "policy", ".zygote/redact.yaml", "Path to redaction policy for --continue-live")
	replayEnc.register(replayCmd)
	rootCmd.AddCommand(replayCmd)
}
