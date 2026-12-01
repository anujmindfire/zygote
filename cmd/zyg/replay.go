// Package main provides the CLI for Zygote.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/mindfire/zygote/harness"
	"github.com/mindfire/zygote/journal"
	"github.com/mindfire/zygote/trace"
	"github.com/mindfire/zygote/vfs"
)

var (
	replayAgent      string
	replayJSON       bool
	replayVerifyKey  string
	replaySubstitute string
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
	Substitution *substitutionOutput `json:"substitution,omitempty"`
}

type matchOutput struct {
	Status       string              `json:"status"`
	Substitution *substitutionOutput `json:"substitution,omitempty"`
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

		var subst *trace.Substitution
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
		}

		bundlePath := args[0]
		store := vfs.NewMemStore()

		var pubKey []byte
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
			pubKey = k
		}

		bundle, err := trace.ImportVerifiedFile(bundlePath, store, pubKey)
		if err != nil {
			if replayJSON {
				fmt.Printf(`{"status":"error","message":%q}`+"\n", err.Error())
			} else {
				fmt.Fprintf(os.Stderr, "Error importing bundle: %v\n", err)
			}
			os.Exit(2) // bundle invalid
		}

		r, err := trace.ReplayWithSubstitution(store, &bundle, subst)
		if err != nil {
			if replayJSON {
				fmt.Printf(`{"status":"error","message":%q}`+"\n", err.Error())
			} else {
				fmt.Fprintf(os.Stderr, "Error initializing replay: %v\n", err)
			}
			os.Exit(2)
		}

		var substOut *substitutionOutput
		if subst != nil {
			substOut = &substitutionOutput{
				Seq:   subst.Seq,
				Bytes: len(subst.Value),
			}
			if !replayJSON {
				fmt.Printf("Substituted effect %d with %d bytes from %s\n", subst.Seq, len(subst.Value), substFile)
			}
		}

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		cmd := exec.CommandContext(ctx, "sh", "-c", replayAgent) //nolint:gosec

		stdoutPipe, err := cmd.StdoutPipe()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error creating stdout pipe: %v\n", err)
			os.Exit(3)
		}

		stdinPipe, err := cmd.StdinPipe()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error creating stdin pipe: %v\n", err)
			os.Exit(3)
		}

		cmd.Stderr = os.Stderr

		if err := cmd.Start(); err != nil {
			fmt.Fprintf(os.Stderr, "Error starting agent: %v\n", err)
			os.Exit(3)
		}

		srv := harness.NewServer(stdoutPipe, stdinPipe, harness.NewReplayHandler(r))

		srvErr := srv.Serve()
		cancel()
		cmdErr := cmd.Wait()

		if srvErr != nil {
			var divErr *journal.DivergenceError
			if errors.As(srvErr, &divErr) {
				if replayJSON {
					out := divergenceOutput{
						Status:       "diverged",
						Class:        string(divErr.Class),
						Step:         divErr.Step,
						Message:      divErr.Message,
						Substitution: substOut,
					}
					b, _ := json.Marshal(out)
					fmt.Println(string(b))
				} else {
					fmt.Fprintf(os.Stderr, "[!] DIVERGENCE DETECTED [%s] at step %d: %s\n", divErr.Class, divErr.Step, divErr.Message)
				}
				os.Exit(1) // Divergence
			}
			if replayJSON {
				fmt.Printf(`{"status":"error","message":%q}`+"\n", srvErr.Error())
			} else {
				fmt.Fprintf(os.Stderr, "Harness protocol error: %v\n", srvErr)
			}
			os.Exit(3)
		}

		if cmdErr != nil && cmdErr.Error() != "signal: killed" {
			if replayJSON {
				fmt.Printf(`{"status":"error","message":%q}`+"\n", cmdErr.Error())
			} else {
				fmt.Fprintf(os.Stderr, "Agent exited with error: %v\n", cmdErr)
			}
			os.Exit(3)
		}

		if replayJSON {
			out := matchOutput{
				Status:       "match",
				Substitution: substOut,
			}
			b, _ := json.Marshal(out)
			fmt.Println(string(b))
		} else {
			fmt.Println("Replay matched all steps perfectly.")
		}
	},
}

func init() {
	replayCmd.Flags().StringVar(&replayAgent, "agent", "", "Agent command to run")
	replayCmd.Flags().BoolVar(&replayJSON, "json", false, "Output machine-readable JSON")
	replayCmd.Flags().StringVar(&replayVerifyKey, "verify-key", "", "Public key file to verify bundle signature")
	replayCmd.Flags().StringVar(&replaySubstitute, "substitute", "", "Substitute an effect value: <seq>=<file>")
	rootCmd.AddCommand(replayCmd)
}
